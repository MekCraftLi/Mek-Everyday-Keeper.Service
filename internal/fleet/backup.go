package fleet

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type backupArchive struct {
	Path   string
	Name   string
	SHA256 string
	Size   int64
}

// createLocalTarGz archives local files and directories. Top-level symlinked
// directories/files are resolved safely via EvalSymlinks so control-plane
// symlinks are never silently skipped.
func createLocalTarGz(dest string, sources []string, mapSource func(string) string) (int, error) {
	f, err := os.Create(dest)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	count := 0
	skipName := func(name string) bool {
		base := filepath.Base(name)
		if base == "panel.env" || base == "__pycache__" || base == ".git" || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".pem") {
			return true
		}
		return false
	}
	for _, raw := range sources {
		src := raw
		if mapSource != nil {
			src = mapSource(src)
		}
		cleanSrc := filepath.Clean(src)
		info, serr := os.Stat(cleanSrc)
		if serr != nil {
			continue
		}
		if !info.IsDir() {
			if skipName(cleanSrc) {
				continue
			}
			if err := addFileToTar(tw, cleanSrc, strings.TrimPrefix(cleanSrc, "/")); err != nil {
				return count, err
			}
			count++
			continue
		}
		walkRoot := cleanSrc
		if resolved, rerr := filepath.EvalSymlinks(cleanSrc); rerr == nil && resolved != "" {
			walkRoot = resolved
		}
		walkErr := filepath.Walk(walkRoot, func(p string, fi os.FileInfo, werr error) error {
			if werr != nil {
				return nil
			}
			if skipName(p) {
				if fi.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if fi.IsDir() || !fi.Mode().IsRegular() {
				return nil
			}
			rel, rerr := filepath.Rel(walkRoot, p)
			if rerr != nil {
				return nil
			}
			arc := strings.TrimPrefix(filepath.Join(cleanSrc, rel), "/")
			if err := addFileToTar(tw, p, arc); err != nil {
				return err
			}
			count++
			return nil
		})
		if walkErr != nil {
			return count, walkErr
		}
	}
	if err := tw.Close(); err != nil {
		return count, err
	}
	if err := gz.Close(); err != nil {
		return count, err
	}
	return count, nil
}

func addFileToTar(tw *tar.Writer, path, arcName string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	hdr, err := tar.FileInfoHeader(fi, "")
	if err != nil {
		return err
	}
	hdr.Name = arcName
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

func fileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func expandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func defaultBackupJob(jobID string) (BackupJob, bool) {
	switch jobID {
	case "hub-control-plane":
		return BackupJob{
			ID:            "hub-control-plane",
			Name:          "中心节点控制面与全网规范快照",
			Sources:       []string{"/srv/mek/infra", "/opt/mek-net/config", "~/.config/systemd/user", "~/.ssh/config.d"},
			Targets:       []string{"tier1-nas:hub_snapshots", "tier2-baidupcs:hub_snapshots"},
			VerifySHA256:  true,
			RetentionDays: 30,
		}, true
	case "routers-config":
		return BackupJob{
			ID:   "routers-config",
			Name: "双路由器配置与脚本冷备",
			Sources: []string{
				"r0-openwrt8:/etc/config",
				"r0-openwrt8:/etc/mek",
				"r2-mr3000d:/data/scripts",
				"r2-mr3000d:/data/etc",
				"r2-mr3000d:/data/mek/etc",
			},
			Targets:       []string{"tier1-nas:routers", "tier2-baidupcs:routers"},
			VerifySHA256:  true,
			RetentionDays: 90,
		}, true
	}
	return BackupJob{}, false
}

// RunBackupJob creates verified tar.gz archives and uploads them to Tier 1 + Tier 2.
func (s *Service) RunBackupJob(ctx context.Context, actor, jobID string) (BackupRunResult, error) {
	if strings.TrimSpace(actor) == "" {
		actor = "keeper"
	}
	started := time.Now().UTC()
	res := BackupRunResult{
		JobID:     jobID,
		StartedAt: started.UnixMilli(),
		Targets:   make([]BackupTargetResult, 0),
	}
	st, err := s.store.LoadStorage(ctx)
	if err != nil {
		return res, err
	}
	var job *BackupJob
	for i := range st.BackupJobs {
		if st.BackupJobs[i].ID == jobID {
			j := st.BackupJobs[i]
			job = &j
			break
		}
	}
	if job == nil {
		if j, ok := defaultBackupJob(jobID); ok {
			job = &j
		}
	}
	if job == nil {
		return res, fmt.Errorf("%w: backup job %s", ErrNotFound, jobID)
	}
	res.Name = job.Name

	nodes, _ := s.store.ListNodes(ctx)
	nodeByID := map[string]NodeSpec{}
	for _, n := range nodes {
		nodeByID[n.ID] = n
	}

	workDir := filepath.Join(s.cfg.DataDir, "backups", jobID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		workDir, err = s.tempWorkDir("backup-" + jobID + "-")
		if err != nil {
			return res, err
		}
	}
	ts := started.Format("20060102-150405")
	archives := make([]backupArchive, 0)

	localSources := make([]string, 0)
	remoteSources := map[string][]string{}
	for _, src := range job.Sources {
		if idx := strings.Index(src, ":"); idx > 0 {
			nodeID := src[:idx]
			remotePath := src[idx+1:]
			if _, ok := nodeByID[nodeID]; ok && strings.HasPrefix(remotePath, "/") {
				remoteSources[nodeID] = append(remoteSources[nodeID], remotePath)
				continue
			}
		}
		localSources = append(localSources, expandHomePath(src))
	}

	if len(localSources) > 0 {
		name := fmt.Sprintf("%s-%s.tar.gz", jobID, ts)
		dest := filepath.Join(workDir, name)
		mapSrc := func(src string) string {
			switch src {
			case "/srv/mek/fleet":
				return s.cfg.FleetDir
			case "/srv/mek/MANIFEST.md":
				return s.cfg.ManifestPath
			default:
				return src
			}
		}
		count, terr := createLocalTarGz(dest, localSources, mapSrc)
		if terr != nil {
			res.Error = terr.Error()
			res.FinishedAt = time.Now().UTC().UnixMilli()
			return res, terr
		}
		if count == 0 && len(remoteSources) > 0 {
			_ = os.Remove(dest)
		} else {
			sum, size, ferr := fileSHA256(dest)
			if ferr != nil {
				return res, ferr
			}
			archives = append(archives, backupArchive{Path: dest, Name: name, SHA256: sum, Size: size})
		}
	}

	remoteIDs := make([]string, 0, len(remoteSources))
	for id := range remoteSources {
		remoteIDs = append(remoteIDs, id)
	}
	sort.Strings(remoteIDs)
	for _, nodeID := range remoteIDs {
		paths := remoteSources[nodeID]
		n, ok := nodeByID[nodeID]
		if !ok {
			continue
		}
		if gerr := GuardNodeTouch(n); gerr != nil {
			res.Error = gerr.Error()
			continue
		}
		quoted := make([]string, 0, len(paths))
		for _, p := range paths {
			quoted = append(quoted, shellQuote(p))
		}
		cmd := "tar -czf - " + strings.Join(quoted, " ") + " 2>/dev/null"
		out, _, rerr := s.runNodeSSHStdin(ctx, n, cmd, nil, 30*time.Second)
		if rerr != nil {
			res.Error = "remote tar " + nodeID + ": " + rerr.Error()
			continue
		}
		if len(out) == 0 {
			res.Error = "remote tar " + nodeID + " returned empty archive"
			continue
		}
		name := fmt.Sprintf("%s-%s.tar.gz", nodeID, ts)
		dest := filepath.Join(workDir, name)
		if werr := os.WriteFile(dest, []byte(out), 0o644); werr != nil {
			return res, werr
		}
		archives = append(archives, backupArchive{Path: dest, Name: name, SHA256: sha256Hex([]byte(out)), Size: int64(len(out))})
	}
	if len(archives) == 0 {
		err := fmt.Errorf("%w: backup job %s produced no archives", ErrInvalid, jobID)
		res.Error = err.Error()
		res.FinishedAt = time.Now().UTC().UnixMilli()
		return res, err
	}

	var sums strings.Builder
	for _, a := range archives {
		fmt.Fprintf(&sums, "%s  %s\n", a.SHA256, a.Name)
	}
	sumsPath := filepath.Join(workDir, "SHA256SUMS")
	if err := os.WriteFile(sumsPath, []byte(sums.String()), 0o644); err != nil {
		return res, err
	}
	sumsSHA := sha256Hex([]byte(sums.String()))

	res.Archives = make([]string, 0, len(archives))
	var totalSize int64
	for _, a := range archives {
		res.Archives = append(res.Archives, a.Path)
		totalSize += a.Size
	}
	res.Archive = archives[0].Name
	res.ArchivePath = archives[0].Path
	res.SHA256 = archives[0].SHA256
	res.SizeBytes = totalSize

	allOK := res.Error == ""
	for _, target := range job.Targets {
		parts := strings.SplitN(target, ":", 2)
		if len(parts) != 2 {
			res.Targets = append(res.Targets, BackupTargetResult{Target: target, OK: false, Error: "invalid target format"})
			allOK = false
			continue
		}
		targetKind, subkey := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		tr := BackupTargetResult{Target: target, OK: true}
		uploadFile := func(localPath string) error {
			switch targetKind {
			case "tier1-nas":
				rp, verified, uerr := s.tier1BackupUpload(ctx, st, subkey, localPath, job.VerifySHA256)
				if uerr != nil {
					return uerr
				}
				tr.Path = rp
				tr.Verified = verified
				return nil
			case "tier2-baidupcs":
				rp, verified, uerr := s.tier2BackupUpload(ctx, st, subkey, localPath, job.VerifySHA256)
				if uerr != nil {
					return uerr
				}
				tr.Path = rp
				tr.Verified = verified
				return nil
			default:
				return fmt.Errorf("unsupported backup target kind %q", targetKind)
			}
		}
		for _, a := range archives {
			if err := uploadFile(a.Path); err != nil {
				tr.OK = false
				tr.Error = err.Error()
				break
			}
		}
		if tr.OK {
			if err := uploadFile(sumsPath); err != nil {
				tr.OK = false
				tr.Error = err.Error()
			}
		}
		if !tr.OK {
			allOK = false
		}
		res.Targets = append(res.Targets, tr)
	}
	res.OK = allOK
	res.FinishedAt = time.Now().UTC().UnixMilli()
	var out strings.Builder
	fmt.Fprintf(&out, "archives=%d size=%d sha256=%s sums_sha256=%s targets_ok=%v\n", len(archives), totalSize, res.SHA256, sumsSHA, allOK)
	for _, t := range res.Targets {
		fmt.Fprintf(&out, "%s -> %s ok=%v verified=%v %s\n", t.Target, t.Path, t.OK, t.Verified, t.Error)
	}
	res.Output = out.String()
	s.store.RecordAudit(actor, "storage.backup", jobID, res.OK, res.Output)
	if s.bus != nil {
		s.bus.Publish("fleet.backup", map[string]any{
			"job_id":  jobID,
			"ok":      res.OK,
			"archive": res.ArchivePath,
			"sha256":  res.SHA256,
			"targets": res.Targets,
		})
	}
	if !res.OK && res.Error == "" {
		res.Error = "one or more backup targets failed"
	}
	return res, nil
}

func (s *Service) tier1BackupUpload(ctx context.Context, st StorageFile, subkey, localPath string, verify bool) (string, bool, error) {
	tier, _ := findTier(st, 1)
	dir := ""
	if tier.Subdirs != nil {
		dir = tier.Subdirs[subkey]
	}
	if strings.TrimSpace(dir) == "" {
		dir = pathpkg.Join(tier1AllowedPrefix(st), subkey)
	}
	if err := checkAllowedTier1Path(st, dir); err != nil {
		return "", false, err
	}
	remotePath := pathpkg.Join(dir, pathpkg.Base(localPath))
	if err := checkAllowedTier1Path(st, remotePath); err != nil {
		return "", false, err
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return "", false, err
	}
	cmd := fmt.Sprintf("mkdir -p %s && cat > %s", shellQuote(dir), shellQuote(remotePath))
	if _, _, werr := s.runTier1SSH(ctx, st, cmd, data, 60*time.Second); werr != nil {
		return remotePath, false, werr
	}
	verified := false
	if verify {
		out, _, verr := s.runTier1SSH(ctx, st, fmt.Sprintf("sha256sum %s", shellQuote(remotePath)), nil, 20*time.Second)
		if verr != nil {
			return remotePath, false, verr
		}
		fields := strings.Fields(strings.TrimSpace(out))
		localHash := sha256Hex(data)
		if len(fields) > 0 && !strings.EqualFold(fields[0], localHash) {
			return remotePath, false, fmt.Errorf("%w: tier1 backup sha256 verification failed for %s", ErrInvalid, remotePath)
		}
		if len(fields) == 0 {
			return remotePath, false, fmt.Errorf("%w: tier1 backup sha256 verification returned no digest for %s", ErrInvalid, remotePath)
		}
		verified = true
	}
	return remotePath, verified, nil
}

func (s *Service) tier2BackupUpload(ctx context.Context, st StorageFile, subkey, localPath string, verify bool) (string, bool, error) {
	tier, _ := findTier(st, 2)
	dir := ""
	if tier.Subdirs != nil {
		dir = tier.Subdirs[subkey]
	}
	if strings.TrimSpace(dir) == "" {
		base := strings.TrimSpace(tier.BaseDir)
		if base == "" {
			base = "/MekInfra"
		}
		dir = pathpkg.Join(base, subkey)
	}
	if err := checkAllowedTier2Path(st, dir); err != nil {
		return "", false, err
	}
	remotePath := pathpkg.Join(dir, pathpkg.Base(localPath))
	if err := checkAllowedTier2Path(st, remotePath); err != nil {
		return "", false, err
	}
	tool, _ := s.tier2Tool(st)
	if _, _, uerr := s.runBounded(ctx, 120*time.Second, tool, nil, "upload", "--policy", "overwrite", localPath, dir); uerr != nil {
		return remotePath, false, uerr
	}
	verified := false
	if verify {
		out, _, lerr := s.runBounded(ctx, 30*time.Second, tool, nil, "ls", dir)
		if lerr != nil {
			return remotePath, false, lerr
		}
		if !strings.Contains(out, pathpkg.Base(localPath)) {
			return remotePath, false, fmt.Errorf("%w: tier2 ls verification failed for %s", ErrInvalid, pathpkg.Base(localPath))
		}
		verified = true
	}
	return remotePath, verified, nil
}
