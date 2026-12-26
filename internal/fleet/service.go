package fleet

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/events"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

type probeCounterSnapshot struct {
	tsSec    int64
	cpuTotal uint64
	cpuIdle  uint64
	net      map[string]ProbeNetCounters
}

func initialNodeLive(n NodeSpec) NodeLive {
	return NodeLive{
		Spec:     n,
		Online:   false,
		ActiveIP: n.Access.IP,
	}
}

// Service is MEK's unified Spec Maintainer & Shared Public Services engine.
type Service struct {
	cfg   Config
	store *Store
	db    *sqlite.DB
	bus   *events.Bus

	mu            sync.RWMutex
	nodes         map[string]*NodeLive
	prev          map[string]*probeCounterSnapshot
	failures      map[string]int
	watchdog      map[string]*WatchdogState
	lastDiscovery []DiscoveredDevice

	cancelFn context.CancelFunc
	wg       sync.WaitGroup
}

// NewService constructs a fleet Service backed by /srv/mek/fleet (or cfg.FleetDir).
func NewService(cfg Config, db *sqlite.DB, bus *events.Bus) (*Service, error) {
	cfg = cfg.Normalize()
	st := NewStore(cfg)
	s := &Service{
		cfg:      cfg,
		store:    st,
		db:       db,
		bus:      bus,
		nodes:    make(map[string]*NodeLive),
		prev:     make(map[string]*probeCounterSnapshot),
		failures: make(map[string]int),
		watchdog: make(map[string]*WatchdogState),
	}
	if specs, err := st.ListNodes(context.Background()); err == nil {
		for _, n := range specs {
			live := initialNodeLive(n)
			s.nodes[n.ID] = &live
		}
	}
	return s, nil
}

// Store returns the underlying TOML spec store.
func (s *Service) Store() *Store {
	return s.store
}

// Config returns the normalized fleet configuration.
func (s *Service) Config() Config {
	return s.cfg
}

// SetRunner overrides external command execution (for deterministic unit tests).
func (s *Service) SetRunner(r CmdRunner) {
	s.store.SetRunner(r)
}

func (s *Service) runner() CmdRunner {
	return s.store.Runner()
}

func (s *Service) publish(eventType string, payload any) {
	if s.bus != nil {
		s.bus.Publish(eventType, payload)
	}
}

// Start launches background unified polling and built-in host watchdog loops.
func (s *Service) Start(ctx context.Context) {
	// Ensure manifest & fleet-context.json are up to date on startup (best effort).
	_, _ = s.RenderManifest()
	if s.cfg.DisableBackground {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancelFn = cancel
	s.mu.Unlock()

	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		s.pollLoop(runCtx)
	}()
	go func() {
		defer s.wg.Done()
		s.watchdogLoop(runCtx)
	}()
}

func (s *Service) pollLoop(ctx context.Context) {
	// Initial probe shortly after startup so HTTP server binds immediately.
	select {
	case <-ctx.Done():
		return
	case <-time.After(1 * time.Second):
	}
	_, _ = s.ProbeAll(ctx)

	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.ProbeAll(ctx)
		}
	}
}

func (s *Service) watchdogLoop(ctx context.Context) {
	// Wait a short grace window after startup before checking remote host staleness.
	select {
	case <-ctx.Done():
		return
	case <-time.After(15 * time.Second):
	}
	_ = s.CheckWatchdogs(ctx)

	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.CheckWatchdogs(ctx)
		}
	}
}

// ListNodesLive returns all registered nodes merged with latest cached telemetry and push status.
func (s *Service) ListNodesLive(ctx context.Context) ([]NodeLive, error) {
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	nowMs := time.Now().UTC().UnixMilli()
	out := make([]NodeLive, 0, len(nodes))
	for _, n := range nodes {
		if n.Access.ProbeMode == "push" {
			live, err := s.enrichPushNode(ctx, n, nowMs)
			if err == nil {
				out = append(out, live)
				continue
			}
		}
		if live, ok := s.snapshotLive(n.ID); ok {
			live.Spec = n
			out = append(out, live)
			continue
		}
		out = append(out, NodeLive{
			Spec:   n,
			Online: false,
		})
	}
	return out, nil
}

// Close stops background goroutines gracefully.
func (s *Service) Close() {
	s.mu.Lock()
	cancel := s.cancelFn
	s.cancelFn = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

// Overview returns the complete unified Fleet + Services + Domains + Storage + Env + Projects snapshot.
func (s *Service) Overview(ctx context.Context) (OverviewResponse, error) {
	nodes, err := s.ListNodesLive(ctx)
	if err != nil {
		return OverviewResponse{}, err
	}
	var hub NodeLive
	for _, n := range nodes {
		if n.Spec.Role == "hub" || n.Spec.ID == "station" {
			hub = n
			break
		}
	}
	svcs, _ := s.ListServices(ctx)
	domains, _ := s.store.LoadDomains(ctx)
	storageOv, _ := s.StorageOverview(ctx)
	toolchains, _ := s.store.LoadToolchains(ctx)
	projects, _ := s.store.LoadProjects(ctx)

	return OverviewResponse{
		GeneratedAt: time.Now().UTC().UnixMilli(),
		Hub:         hub,
		Nodes:       nodes,
		Services:    svcs,
		Domains:     domains,
		Storage:     storageOv,
		Toolchains:  toolchains,
		Projects:    projects,
		Watchdog:    s.WatchdogStatus(),
	}, nil
}

// UpsertNode validates and saves a node spec, updates MANIFEST.md, commits to git, and audits.
func (s *Service) UpsertNode(ctx context.Context, actor string, n NodeSpec) (NodeSpec, error) {
	if err := s.store.SaveNode(ctx, n); err != nil {
		s.store.RecordAudit(actor, "node.upsert", n.ID, false, err.Error())
		return NodeSpec{}, err
	}
	_, _ = s.RenderManifest()
	s.store.RecordAudit(actor, "node.upsert", n.ID, true, fmt.Sprintf("role=%s management=%s", n.Role, n.Management))
	s.publish("fleet.node", map[string]any{"action": "upsert", "id": n.ID})
	return n, nil
}

// DeleteNode removes a managed node spec (refusing passive/local hub protection).
func (s *Service) DeleteNode(ctx context.Context, actor, id string) error {
	existing, err := s.store.GetNode(ctx, id)
	if err != nil {
		return err
	}
	if existing.Role == "hub" || existing.Management == "local" {
		err := fmt.Errorf("%w: cannot delete active hub node %q", ErrForbidden, id)
		s.store.RecordAudit(actor, "node.delete", id, false, err.Error())
		return err
	}
	if err := s.store.DeleteNode(ctx, id); err != nil {
		s.store.RecordAudit(actor, "node.delete", id, false, err.Error())
		return err
	}
	s.mu.Lock()
	delete(s.nodes, id)
	delete(s.prev, id)
	delete(s.failures, id)
	delete(s.watchdog, id)
	s.mu.Unlock()
	_, _ = s.RenderManifest()
	s.store.RecordAudit(actor, "node.delete", id, true, "deleted")
	s.publish("fleet.node", map[string]any{"action": "delete", "id": id})
	return nil
}

// SaveDomains validates and saves domains.toml, updates MANIFEST.md, and audits.
func (s *Service) SaveDomains(ctx context.Context, actor string, f DomainsFile) (DomainsFile, error) {
	if err := s.store.SaveDomains(ctx, f); err != nil {
		s.store.RecordAudit(actor, "domains.save", "domains.toml", false, err.Error())
		return DomainsFile{}, err
	}
	_, _ = s.RenderManifest()
	s.store.RecordAudit(actor, "domains.save", "domains.toml", true, fmt.Sprintf("records=%d", len(f.Records)))
	s.publish("fleet.domains", map[string]any{"action": "save", "count": len(f.Records)})
	return f, nil
}

// SaveToolchains validates and saves toolchains.toml, updates MANIFEST.md, and audits.
func (s *Service) SaveToolchains(ctx context.Context, actor string, f ToolchainsFile) (ToolchainsFile, error) {
	if err := s.store.SaveToolchains(ctx, f); err != nil {
		s.store.RecordAudit(actor, "toolchains.save", "toolchains.toml", false, err.Error())
		return ToolchainsFile{}, err
	}
	_, _ = s.RenderManifest()
	s.store.RecordAudit(actor, "toolchains.save", "toolchains.toml", true, fmt.Sprintf("count=%d", len(f.Toolchains)))
	return f, nil
}

// SaveProjects validates and saves projects.toml, updates MANIFEST.md, and audits.
func (s *Service) SaveProjects(ctx context.Context, actor string, f ProjectsFile) (ProjectsFile, error) {
	if err := s.store.SaveProjects(ctx, f); err != nil {
		s.store.RecordAudit(actor, "projects.save", "projects.toml", false, err.Error())
		return ProjectsFile{}, err
	}
	_, _ = s.RenderManifest()
	s.store.RecordAudit(actor, "projects.save", "projects.toml", true, fmt.Sprintf("count=%d", len(f.Projects)))
	return f, nil
}

// SaveServices validates and saves services.toml, updates MANIFEST.md, and audits.
func (s *Service) SaveServices(ctx context.Context, actor string, f ServicesFile) (ServicesFile, error) {
	if err := s.store.SaveServices(ctx, f); err != nil {
		s.store.RecordAudit(actor, "services.save", "services.toml", false, err.Error())
		return ServicesFile{}, err
	}
	_, _ = s.RenderManifest()
	s.store.RecordAudit(actor, "services.save", "services.toml", true, fmt.Sprintf("count=%d", len(f.Services)))
	return f, nil
}
