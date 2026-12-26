package fleet

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
)

const (
	DefaultFleetDir        = "/srv/mek/fleet"
	DefaultManifestPath    = "/srv/mek/MANIFEST.md"
	DefaultContextJSONPath = "/srv/mek/fleet-context.json"
	DefaultDataDir         = "/srv/mek/data/fleet"
	DefaultAuditLogPath    = "/srv/mek/logs/mek-audit.jsonl"
	DefaultMekNetBin       = "/opt/mek-net/bin/mek-net"
	DefaultMekNetNoProxy   = "/opt/mek-net/config/no-proxy.sh"
	DefaultPollInterval    = 60 * time.Second
	DefaultSSHTimeout      = 6 * time.Second
)

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,48}$`)
	objectSegRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+,=-]*$`)
)

// Config configures the fleet store/service.
type Config struct {
	FleetDir          string
	ManifestPath      string
	ContextJSONPath   string
	DataDir           string
	AuditLogPath      string
	PollInterval      time.Duration
	SSHTimeout        time.Duration
	MekNetBin         string
	MekNetNoProxyPath string
	DisableBackground bool
}

// DefaultConfig returns the production defaults.
func DefaultConfig() Config {
	return Config{
		FleetDir:          DefaultFleetDir,
		ManifestPath:      DefaultManifestPath,
		ContextJSONPath:   DefaultContextJSONPath,
		DataDir:           DefaultDataDir,
		AuditLogPath:      DefaultAuditLogPath,
		PollInterval:      DefaultPollInterval,
		SSHTimeout:        DefaultSSHTimeout,
		MekNetBin:         DefaultMekNetBin,
		MekNetNoProxyPath: DefaultMekNetNoProxy,
	}
}

// Normalize fills empty fields with defaults and clamps intervals.
func (c Config) Normalize() Config {
	if strings.TrimSpace(c.FleetDir) == "" {
		c.FleetDir = DefaultFleetDir
	}
	if strings.TrimSpace(c.ManifestPath) == "" {
		c.ManifestPath = DefaultManifestPath
	}
	if strings.TrimSpace(c.ContextJSONPath) == "" {
		c.ContextJSONPath = DefaultContextJSONPath
	}
	if strings.TrimSpace(c.DataDir) == "" {
		c.DataDir = DefaultDataDir
	}
	if strings.TrimSpace(c.AuditLogPath) == "" {
		c.AuditLogPath = DefaultAuditLogPath
	}
	if c.PollInterval <= 0 {
		c.PollInterval = DefaultPollInterval
	}
	if c.PollInterval < 5*time.Second {
		c.PollInterval = 5 * time.Second
	}
	if c.SSHTimeout <= 0 {
		c.SSHTimeout = DefaultSSHTimeout
	}
	if strings.TrimSpace(c.MekNetBin) == "" {
		c.MekNetBin = DefaultMekNetBin
	}
	if strings.TrimSpace(c.MekNetNoProxyPath) == "" {
		c.MekNetNoProxyPath = DefaultMekNetNoProxy
	}
	return c
}

// CmdRunner abstracts external command execution so tests can inject fakes.
type CmdRunner interface {
	Run(ctx context.Context, name string, stdin []byte, args ...string) (stdout, stderr string, err error)
}

// ExecRunner runs commands via os/exec bounded by the caller's context.
type ExecRunner struct{}

// Run executes name with args, returning stdout/stderr as strings.
func (ExecRunner) Run(ctx context.Context, name string, stdin []byte, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%w: %v", ctx.Err(), err)
		}
	}
	return outBuf.String(), errBuf.String(), err
}

type fileCacheEntry struct {
	modNano int64
	size    int64
	exists  bool
	value   any
}

type nodeCacheEntry struct {
	sig   string
	value []NodeSpec
}

// Store owns atomic TOML persistence, mtime-backed read caching, guardrails and audit logging for the
// fleet configuration directory.
type Store struct {
	cfg Config

	mu        sync.Mutex
	runner    CmdRunner
	auditMu   sync.Mutex
	cacheMu   sync.RWMutex
	fileCache map[string]fileCacheEntry
	nodeCache nodeCacheEntry
}

// NewStore creates a Store with normalized config.
func NewStore(cfg Config) *Store {
	return &Store{
		cfg:       cfg.Normalize(),
		runner:    ExecRunner{},
		fileCache: make(map[string]fileCacheEntry),
	}
}

func (s *Store) invalidateCache(path string) {
	s.cacheMu.Lock()
	if path == "" {
		s.fileCache = make(map[string]fileCacheEntry)
		s.nodeCache = nodeCacheEntry{}
	} else {
		delete(s.fileCache, path)
	}
	s.cacheMu.Unlock()
}

func (s *Store) invalidateNodesCache() {
	s.cacheMu.Lock()
	s.nodeCache = nodeCacheEntry{}
	s.cacheMu.Unlock()
}

func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	return append([]T(nil), in...)
}

func loadCachedTOML[T any](s *Store, path string, defaultVal T, normalize func(*T), clone func(T) T) (T, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultVal, nil
		}
		var zero T
		return zero, err
	}
	modNano := info.ModTime().UnixNano()
	sz := info.Size()

	s.cacheMu.RLock()
	if e, ok := s.fileCache[path]; ok && e.exists && e.modNano == modNano && e.size == sz {
		if v, ok := e.value.(T); ok {
			s.cacheMu.RUnlock()
			if clone != nil {
				return clone(v), nil
			}
			return v, nil
		}
	}
	s.cacheMu.RUnlock()

	var v T
	if err := decodeTOMLFile(path, &v); err != nil {
		if errors.Is(err, ErrNotFound) {
			return defaultVal, nil
		}
		var zero T
		return zero, err
	}
	if normalize != nil {
		normalize(&v)
	}
	stored := v
	if clone != nil {
		stored = clone(v)
	}
	s.cacheMu.Lock()
	s.fileCache[path] = fileCacheEntry{modNano: modNano, size: sz, exists: true, value: stored}
	s.cacheMu.Unlock()
	if clone != nil {
		return clone(stored), nil
	}
	return v, nil
}

// Config returns the active store config.
func (s *Store) Config() Config { return s.cfg }

// SetRunner replaces the command runner (for tests).
func (s *Store) SetRunner(r CmdRunner) {
	if r == nil {
		r = ExecRunner{}
	}
	s.mu.Lock()
	s.runner = r
	s.mu.Unlock()
}

// Runner returns the active command runner.
func (s *Store) Runner() CmdRunner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runner
}

func (s *Store) run(ctx context.Context, name string, stdin []byte, args ...string) (string, string, error) {
	return s.Runner().Run(ctx, name, stdin, args...)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	return fileutil.WriteAtomic(path, data, mode)
}

func encodeTOML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeTOMLFile(path string, v any) error {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, path)
		}
		return err
	}
	_, err := toml.DecodeFile(path, v)
	if err != nil {
		return fmt.Errorf("%w: decode %s: %v", ErrInvalid, filepath.Base(path), err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Nodes
// ---------------------------------------------------------------------------

// NodePath returns nodes/<id>.toml.
func (s *Store) NodePath(id string) string {
	return filepath.Join(s.cfg.FleetDir, "nodes", id+".toml")
}

// ListNodes loads all nodes/*.toml sorted by id (cached by directory file mtimes/sizes).
func (s *Store) ListNodes(ctx context.Context) ([]NodeSpec, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.cfg.FleetDir, "nodes")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []NodeSpec{}, nil
		}
		return nil, err
	}
	var sigBuf strings.Builder
	var tomlNames []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".toml") {
			continue
		}
		tomlNames = append(tomlNames, ent.Name())
		if info, ierr := ent.Info(); ierr == nil {
			fmt.Fprintf(&sigBuf, "%s:%d:%d;", ent.Name(), info.ModTime().UnixNano(), info.Size())
		}
	}
	sig := sigBuf.String()

	s.cacheMu.RLock()
	if s.nodeCache.sig == sig && s.nodeCache.value != nil {
		cached := append([]NodeSpec(nil), s.nodeCache.value...)
		s.cacheMu.RUnlock()
		return cached, nil
	}
	s.cacheMu.RUnlock()

	out := make([]NodeSpec, 0, len(tomlNames))
	for _, name := range tomlNames {
		var n NodeSpec
		if err := decodeTOMLFile(filepath.Join(dir, name), &n); err != nil {
			return nil, err
		}
		if n.ID == "" {
			n.ID = strings.TrimSuffix(name, ".toml")
		}
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	s.cacheMu.Lock()
	s.nodeCache = nodeCacheEntry{sig: sig, value: append([]NodeSpec(nil), out...)}
	s.cacheMu.Unlock()
	return out, nil
}

// GetNode loads one node spec.
func (s *Store) GetNode(ctx context.Context, id string) (NodeSpec, error) {
	if err := ctx.Err(); err != nil {
		return NodeSpec{}, err
	}
	if !idPattern.MatchString(id) {
		return NodeSpec{}, fmt.Errorf("%w: invalid node id %q", ErrInvalid, id)
	}
	var n NodeSpec
	if err := decodeTOMLFile(s.NodePath(id), &n); err != nil {
		return NodeSpec{}, err
	}
	n.ID = id
	return n, nil
}

// SaveNode validates and atomically writes nodes/<id>.toml.
func (s *Store) SaveNode(ctx context.Context, n NodeSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateNode(n); err != nil {
		return err
	}
	if n.Schema == "" {
		n.Schema = "mek-node/v1"
	}
	data, err := encodeTOML(n)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = writeFileAtomic(s.NodePath(n.ID), data, 0o644)
	if err == nil {
		s.invalidateNodesCache()
	}
	return err
}

// DeleteNode removes nodes/<id>.toml.
func (s *Store) DeleteNode(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !idPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid node id %q", ErrInvalid, id)
	}
	path := s.NodePath(id)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: node %s", ErrNotFound, id)
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(path)
	if err == nil {
		s.invalidateNodesCache()
	}
	return err
}

// ---------------------------------------------------------------------------
// Services
// ---------------------------------------------------------------------------

// LoadServices reads services.toml.
func (s *Store) LoadServices(ctx context.Context) (ServicesFile, error) {
	if err := ctx.Err(); err != nil {
		return ServicesFile{}, err
	}
	path := filepath.Join(s.cfg.FleetDir, "services.toml")
	return loadCachedTOML(s, path, ServicesFile{Schema: "mek-services/v2", Services: []ServiceSpec{}}, func(f *ServicesFile) {
		if f.Services == nil {
			f.Services = []ServiceSpec{}
		}
	}, func(f ServicesFile) ServicesFile {
		f.Services = cloneSlice(f.Services)
		return f
	})
}

// SaveServices validates and atomically writes services.toml.
func (s *Store) SaveServices(ctx context.Context, f ServicesFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Schema == "" {
		f.Schema = "mek-services/v2"
	}
	seen := make(map[string]bool, len(f.Services))
	for _, svc := range f.Services {
		if !idPattern.MatchString(svc.ID) {
			return fmt.Errorf("%w: service id %q is invalid", ErrInvalid, svc.ID)
		}
		if seen[svc.ID] {
			return fmt.Errorf("%w: duplicate service id %q", ErrInvalid, svc.ID)
		}
		seen[svc.ID] = true
	}
	data, err := encodeTOML(f)
	if err != nil {
		return err
	}
	path := filepath.Join(s.cfg.FleetDir, "services.toml")
	s.mu.Lock()
	defer s.mu.Unlock()
	err = writeFileAtomic(path, data, 0o644)
	if err == nil {
		s.invalidateCache(path)
	}
	return err
}

// ---------------------------------------------------------------------------
// Domains
// ---------------------------------------------------------------------------

// LoadDomains reads domains.toml.
func (s *Store) LoadDomains(ctx context.Context) (DomainsFile, error) {
	if err := ctx.Err(); err != nil {
		return DomainsFile{}, err
	}
	path := filepath.Join(s.cfg.FleetDir, "domains.toml")
	return loadCachedTOML(s, path, DomainsFile{Schema: "mek-domains/v1", TLD: "mek", Records: []DomainRecord{}}, func(f *DomainsFile) {
		if f.Records == nil {
			f.Records = []DomainRecord{}
		}
	}, func(f DomainsFile) DomainsFile {
		f.Records = cloneSlice(f.Records)
		return f
	})
}

// SaveDomains validates and atomically writes domains.toml.
func (s *Store) SaveDomains(ctx context.Context, f DomainsFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Schema == "" {
		f.Schema = "mek-domains/v1"
	}
	if f.TLD == "" {
		f.TLD = "mek"
	}
	for _, r := range f.Records {
		if strings.TrimSpace(r.FQDN) == "" || strings.TrimSpace(r.Target) == "" {
			return fmt.Errorf("%w: domain record requires fqdn and target", ErrInvalid)
		}
		if strings.ContainsAny(r.FQDN, " \t\r\n/\\") {
			return fmt.Errorf("%w: invalid fqdn %q", ErrInvalid, r.FQDN)
		}
	}
	data, err := encodeTOML(f)
	if err != nil {
		return err
	}
	path := filepath.Join(s.cfg.FleetDir, "domains.toml")
	s.mu.Lock()
	defer s.mu.Unlock()
	err = writeFileAtomic(path, data, 0o644)
	if err == nil {
		s.invalidateCache(path)
	}
	return err
}

// ---------------------------------------------------------------------------
// Storage
// ---------------------------------------------------------------------------

// LoadStorage reads storage.toml.
func (s *Store) LoadStorage(ctx context.Context) (StorageFile, error) {
	if err := ctx.Err(); err != nil {
		return StorageFile{}, err
	}
	path := filepath.Join(s.cfg.FleetDir, "storage.toml")
	return loadCachedTOML(s, path, StorageFile{Schema: "mek-storage/v2", Tiers: []StorageTier{}, BackupJobs: []BackupJob{}}, func(f *StorageFile) {
		if f.Tiers == nil {
			f.Tiers = []StorageTier{}
		}
		if f.BackupJobs == nil {
			f.BackupJobs = []BackupJob{}
		}
		if f.Gateway.Tier0Root == "" {
			f.Gateway.Tier0Root = filepath.Join(s.cfg.DataDir, "storage")
		}
	}, func(f StorageFile) StorageFile {
		f.Tiers = cloneSlice(f.Tiers)
		f.BackupJobs = cloneSlice(f.BackupJobs)
		return f
	})
}

// SaveStorage atomically writes storage.toml.
func (s *Store) SaveStorage(ctx context.Context, f StorageFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Schema == "" {
		f.Schema = "mek-storage/v2"
	}
	data, err := encodeTOML(f)
	if err != nil {
		return err
	}
	path := filepath.Join(s.cfg.FleetDir, "storage.toml")
	s.mu.Lock()
	defer s.mu.Unlock()
	err = writeFileAtomic(path, data, 0o644)
	if err == nil {
		s.invalidateCache(path)
	}
	return err
}

// ---------------------------------------------------------------------------
// Toolchains
// ---------------------------------------------------------------------------

// LoadToolchains reads toolchains.toml.
func (s *Store) LoadToolchains(ctx context.Context) (ToolchainsFile, error) {
	if err := ctx.Err(); err != nil {
		return ToolchainsFile{}, err
	}
	path := filepath.Join(s.cfg.FleetDir, "toolchains.toml")
	return loadCachedTOML(s, path, ToolchainsFile{Schema: "mek-toolchains/v2", Toolchains: []ToolchainSpec{}}, func(f *ToolchainsFile) {
		if f.Toolchains == nil {
			f.Toolchains = []ToolchainSpec{}
		}
	}, func(f ToolchainsFile) ToolchainsFile {
		f.Toolchains = cloneSlice(f.Toolchains)
		return f
	})
}

// SaveToolchains validates and atomically writes toolchains.toml.
func (s *Store) SaveToolchains(ctx context.Context, f ToolchainsFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Schema == "" {
		f.Schema = "mek-toolchains/v2"
	}
	for _, tc := range f.Toolchains {
		if !idPattern.MatchString(tc.ID) {
			return fmt.Errorf("%w: toolchain id %q is invalid", ErrInvalid, tc.ID)
		}
	}
	data, err := encodeTOML(f)
	if err != nil {
		return err
	}
	path := filepath.Join(s.cfg.FleetDir, "toolchains.toml")
	s.mu.Lock()
	defer s.mu.Unlock()
	err = writeFileAtomic(path, data, 0o644)
	if err == nil {
		s.invalidateCache(path)
	}
	return err
}

// ---------------------------------------------------------------------------
// Projects
// ---------------------------------------------------------------------------

// LoadProjects reads projects.toml.
func (s *Store) LoadProjects(ctx context.Context) (ProjectsFile, error) {
	if err := ctx.Err(); err != nil {
		return ProjectsFile{}, err
	}
	path := filepath.Join(s.cfg.FleetDir, "projects.toml")
	return loadCachedTOML(s, path, ProjectsFile{Schema: "mek-projects/v1", Projects: []ProjectSpec{}}, func(f *ProjectsFile) {
		if f.Projects == nil {
			f.Projects = []ProjectSpec{}
		}
	}, func(f ProjectsFile) ProjectsFile {
		f.Projects = cloneSlice(f.Projects)
		return f
	})
}

// SaveProjects validates and atomically writes projects.toml.
func (s *Store) SaveProjects(ctx context.Context, f ProjectsFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Schema == "" {
		f.Schema = "mek-projects/v1"
	}
	for _, p := range f.Projects {
		if !idPattern.MatchString(p.ID) {
			return fmt.Errorf("%w: project id %q is invalid", ErrInvalid, p.ID)
		}
		if p.StorageNamespace != "" {
			if err := ValidateNamespace(p.StorageNamespace); err != nil {
				return err
			}
		}
	}
	data, err := encodeTOML(f)
	if err != nil {
		return err
	}
	path := filepath.Join(s.cfg.FleetDir, "projects.toml")
	s.mu.Lock()
	defer s.mu.Unlock()
	err = writeFileAtomic(path, data, 0o644)
	if err == nil {
		s.invalidateCache(path)
	}
	return err
}

// ---------------------------------------------------------------------------
// Guardrails
// ---------------------------------------------------------------------------

// ValidateNode enforces node id regex and the flash logging red line.
func ValidateNode(n NodeSpec) error {
	if !idPattern.MatchString(n.ID) {
		return fmt.Errorf("%w: node id %q must match %s", ErrInvalid, n.ID, idPattern.String())
	}
	if n.Constraints.ForbidFlashLogging && strings.TrimSpace(n.Paths.LogDir) != "" {
		logDir := n.Paths.LogDir
		if !strings.HasPrefix(logDir, "/tmp") && !strings.HasPrefix(logDir, "/var/volatile") {
			return fmt.Errorf("%w: node %s has forbid_flash_logging=true but log_dir=%q (must be /tmp or /var/volatile)", ErrForbidden, n.ID, logDir)
		}
	}
	return nil
}

// GuardNodeTouch rejects any mutation/probe targeting passive or zero-touch nodes.
func GuardNodeTouch(n NodeSpec) error {
	if n.Management == "passive" || n.Touch == "never" || n.Management == "push-only" {
		return fmt.Errorf("%w: node %s is read-only (management=%q touch=%q)", ErrForbidden, n.ID, n.Management, n.Touch)
	}
	return nil
}

// GuardServiceAction enforces service lifecycle protections.
func GuardServiceAction(svc ServiceSpec, action string, confirm bool) error {
	return GuardServiceActionForNode(svc, nil, action, confirm)
}

// GuardServiceActionForNode additionally checks the target node touch guard.
func GuardServiceActionForNode(svc ServiceSpec, node *NodeSpec, action string, confirm bool) error {
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case "start", "stop", "restart":
	default:
		return fmt.Errorf("%w: unsupported service action %q", ErrInvalid, action)
	}
	if svc.NodeID != "" && svc.NodeID != "station" {
		// Managed Windows task on mek-host is allowed via remote-win-task.
		if !(svc.Runtime == "remote-win-task" && (node == nil || node.Management == "managed")) {
			if node != nil {
				if err := GuardNodeTouch(*node); err != nil {
					return err
				}
			}
		}
	}
	if action != "stop" {
		return nil
	}
	// Keeper itself may only be restarted, never stopped.
	if svc.ID == "keeper" {
		return fmt.Errorf("%w: service keeper can never be stopped (restart only)", ErrForbidden)
	}
	protected := svc.Lifecycle == "always-on" || (svc.AllowStop != nil && !*svc.AllowStop)
	if protected && !confirm {
		return fmt.Errorf("%w: service %s is protected (%s/allow_stop=false); pass confirm=true to stop", ErrForbidden, svc.ID, svc.Lifecycle)
	}
	return nil
}

// ValidateNamespace validates a storage namespace (no traversal/slashes).
func ValidateNamespace(ns string) error {
	trimmed := strings.TrimSpace(ns)
	if trimmed == "" {
		return fmt.Errorf("%w: namespace is required", ErrInvalid)
	}
	if trimmed != ns || strings.Contains(ns, "..") || strings.ContainsAny(ns, `/\`) {
		return fmt.Errorf("%w: namespace %q contains forbidden path characters", ErrForbidden, ns)
	}
	if !idPattern.MatchString(ns) {
		return fmt.Errorf("%w: namespace %q must match %s", ErrInvalid, ns, idPattern.String())
	}
	return nil
}

// ValidateObjectName validates a storage object name or relative sub-path.
func ValidateObjectName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: object name is required", ErrInvalid)
	}
	if len(name) > 512 {
		return fmt.Errorf("%w: object name too long", ErrInvalid)
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") || strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("%w: object name %q contains forbidden path characters", ErrForbidden, name)
	}
	segs := strings.Split(name, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." {
			return fmt.Errorf("%w: object name %q has empty path segment", ErrInvalid, name)
		}
		if seg == ".." {
			return fmt.Errorf("%w: object name %q has traversal segment", ErrForbidden, name)
		}
		if strings.ContainsAny(seg, `;|&$><`+"`"+`(){}[]*?~'"!`+" \t\r\n") {
			return fmt.Errorf("%w: object name %q contains shell metacharacters", ErrForbidden, name)
		}
		if !objectSegRegex.MatchString(seg) {
			return fmt.Errorf("%w: object name %q contains unsupported characters", ErrInvalid, name)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Git auto-commit and audit log
// ---------------------------------------------------------------------------

func (s *Store) resolveGitRepo() (repoRoot, pathspec string, ok bool) {
	realFleet, err := filepath.EvalSymlinks(s.cfg.FleetDir)
	if err != nil {
		realFleet = filepath.Clean(s.cfg.FleetDir)
	}
	if _, err := os.Stat(filepath.Join(realFleet, ".git")); err == nil {
		return realFleet, ".", true
	}
	parent := filepath.Dir(realFleet)
	if parent != realFleet {
		if _, err := os.Stat(filepath.Join(parent, ".git")); err == nil {
			rel, rerr := filepath.Rel(parent, realFleet)
			if rerr == nil && rel != "" && !strings.HasPrefix(rel, "..") {
				return parent, rel, true
			}
		}
	}
	return "", "", false
}

func (s *Store) gitAutoCommit(msg string) {
	repoRoot, pathspec, ok := s.resolveGitRepo()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, _, err := s.run(ctx, "git", nil, "-C", repoRoot, "add", "-A", "--", pathspec); err != nil {
		return
	}
	stdout, stderr, err := s.run(ctx, "git", nil, "-C", repoRoot, "commit", "-m", msg, "--", pathspec)
	if err != nil {
		combined := stdout + stderr
		if strings.Contains(combined, "nothing to commit") || strings.Contains(combined, "no changes added") || strings.Contains(combined, "nothing added to commit") {
			return
		}
	}
}

// RecordAudit appends an audit record to AuditLogPath as JSONL.
func (s *Store) RecordAudit(actor, action, target string, ok bool, detail string) {
	if strings.TrimSpace(actor) == "" {
		actor = "system"
	}
	ev := AuditEvent{
		TS:     time.Now().UTC().UnixMilli(),
		Actor:  actor,
		Action: action,
		Target: target,
		OK:     ok,
		Detail: detail,
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	path := s.cfg.AuditLogPath
	if strings.TrimSpace(path) == "" {
		return
	}
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// ReadAudit reads at most the last limit audit events in chronological order.
func (s *Store) ReadAudit(limit int) ([]AuditEvent, error) {
	path := s.cfg.AuditLogPath
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []AuditEvent{}, nil
		}
		return nil, err
	}
	defer f.Close()

	events := make([]AuditEvent, 0)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		events = append(events, ev)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	return events, nil
}
