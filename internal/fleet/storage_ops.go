package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

func (s *Service) tier1SSHHosts(st StorageFile) ([]string, string) {
	t, _ := findTier(st, 1)
	user := strings.TrimSpace(t.SSHUser)
	if user == "" {
		user = "root"
	}
	hosts := make([]string, 0, 2)
	add := func(h string) {
		h = strings.TrimSpace(h)
		if h == "" {
			return
		}
		for _, x := range hosts {
			if x == h {
				return
			}
		}
		hosts = append(hosts, h)
	}
	// Prefer the semantic host name (nas.mek) when configured, then fallback IP.
	add(t.Host)
	add("nas.mek")
	add(t.FallbackIP)
	if len(hosts) == 0 {
		add("192.168.2.151")
	}
	return hosts, user
}

func (s *Service) runTier1SSH(ctx context.Context, st StorageFile, remoteCmd string, stdin []byte, timeout time.Duration) (string, string, error) {
	hosts, user := s.tier1SSHHosts(st)
	if len(hosts) == 0 {
		return "", "", fmt.Errorf("%w: tier1 host not configured", ErrInvalid)
	}
	var lastErr error
	lastOut := ""
	for _, h := range hosts {
		args := []string{
			"-o", "BatchMode=yes",
			"-o", fmt.Sprintf("ConnectTimeout=%d", s.sshTimeoutSeconds()),
			"-o", "StrictHostKeyChecking=accept-new",
		}
		target := h
		if user != "" && !strings.Contains(h, "@") {
			target = user + "@" + h
		}
		args = append(args, target, remoteCmd)
		cctx, cancel := context.WithTimeout(ctx, timeout)
		out, errOut, err := s.store.run(cctx, "ssh", stdin, args...)
		cancel()
		if err == nil {
			return out, h, nil
		}
		lastOut = errOut
		lastErr = err
	}
	if strings.TrimSpace(lastOut) != "" {
		return "", "", fmt.Errorf("%s", strings.TrimSpace(lastOut))
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("tier1 ssh failed")
	}
	return "", "", lastErr
}

func (s *Service) scpTier1(ctx context.Context, st StorageFile, localPath, remotePath string, timeout time.Duration) error {
	hosts, user := s.tier1SSHHosts(st)
	if len(hosts) == 0 {
		return fmt.Errorf("%w: tier1 host not configured", ErrInvalid)
	}
	var lastErr error
	lastOut := ""
	for _, h := range hosts {
		target := h
		if user != "" && !strings.Contains(h, "@") {
			target = user + "@" + h
		}
		args := []string{
			"-q",
			"-o", "BatchMode=yes",
			"-o", fmt.Sprintf("ConnectTimeout=%d", s.sshTimeoutSeconds()),
			"-o", "StrictHostKeyChecking=accept-new",
			localPath,
			target + ":" + remotePath,
		}
		cctx, cancel := context.WithTimeout(ctx, timeout)
		_, errOut, err := s.store.run(cctx, "scp", nil, args...)
		cancel()
		if err == nil {
			return nil
		}
		lastOut = errOut
		lastErr = err
	}
	if strings.TrimSpace(lastOut) != "" {
		return fmt.Errorf("%s", strings.TrimSpace(lastOut))
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("tier1 scp failed")
	}
	return lastErr
}

// ---------------------------------------------------------------------------
// Disk statfs & BaiduPCS quota cache (5 minute TTL)
// ---------------------------------------------------------------------------

func statfsUsage(dir string) (totalGB, usedGB, freeGB, pct float64, resolved string, err error) {
	probe := dir
	for {
		var st syscall.Statfs_t
		if serr := syscall.Statfs(probe, &st); serr == nil {
			bsize := uint64(st.Bsize)
			total := st.Blocks * bsize
			free := st.Bavail * bsize
			used := uint64(0)
			if st.Blocks >= st.Bfree {
				used = (st.Blocks - st.Bfree) * bsize
			}
			const gib = 1024 * 1024 * 1024
			totalGB = roundTo(float64(total)/float64(gib), 1)
			usedGB = roundTo(float64(used)/float64(gib), 1)
			freeGB = roundTo(float64(free)/float64(gib), 1)
			if total > 0 {
				pct = roundTo(float64(used)/float64(total)*100.0, 1)
			}
			return totalGB, usedGB, freeGB, pct, probe, nil
		} else {
			err = serr
		}
		parent := filepath.Dir(probe)
		if parent == probe || probe == "." || probe == "/" {
			break
		}
		probe = parent
	}
	return 0, 0, 0, 0, "", err
}

func parseDiskFields(out string) (totalGB, usedGB, freeGB, pct float64, ok bool) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 0 {
		return 0, 0, 0, 0, false
	}
	line := lines[len(lines)-1]
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) < 5 {
		if len(lines) > 1 {
			fields = strings.Fields(strings.TrimSpace(lines[0]))
		}
		if len(fields) < 5 {
			return 0, 0, 0, 0, false
		}
	}
	totKB, e1 := strconv.ParseFloat(fields[1], 64)
	usedKB, e2 := strconv.ParseFloat(fields[2], 64)
	availKB, e3 := strconv.ParseFloat(fields[3], 64)
	if e1 != nil || e2 != nil || e3 != nil {
		return 0, 0, 0, 0, false
	}
	pctVal, e4 := strconv.ParseFloat(strings.TrimSuffix(fields[4], "%"), 64)
	totalGB = roundTo(totKB/(1024*1024), 1)
	usedGB = roundTo(usedKB/(1024*1024), 1)
	freeGB = roundTo(availKB/(1024*1024), 1)
	if e4 == nil {
		pct = roundTo(pctVal, 1)
	} else if totKB > 0 {
		pct = roundTo(usedKB/totKB*100.0, 1)
	}
	return totalGB, usedGB, freeGB, pct, true
}

type tier2QuotaEntry struct {
	expires    time.Time
	capacityGB float64
	usedGB     float64
	freeGB     float64
	pct        float64
}

var (
	quotaCacheMu sync.Mutex
	quotaCache   = map[string]tier2QuotaEntry{}

	quotaTotalRe = regexp.MustCompile(`(?:总空间|Total\s*[Ss]pace)\s*:\s*([0-9.]+)\s*(TB|GB|TiB|GiB)`)
	quotaUsedRe  = regexp.MustCompile(`(?:已用空间|Used\s*[Ss]pace)\s*:\s*([0-9.]+)\s*(TB|GB|TiB|GiB)`)
	quotaPctRe   = regexp.MustCompile(`(?:比率|Usage|Percent)\s*:\s*([0-9.]+)\s*%`)
)

func parseBaiduQuota(out string) (capacityGB, usedGB, freeGB, pct float64, ok bool) {
	toGB := func(v float64, unit string) float64 {
		switch strings.ToUpper(unit) {
		case "TB", "TIB":
			return v * 1024
		default:
			return v
		}
	}
	if m := quotaTotalRe.FindStringSubmatch(out); len(m) == 3 {
		v, _ := strconv.ParseFloat(m[1], 64)
		capacityGB = toGB(v, m[2])
		ok = true
	}
	if m := quotaUsedRe.FindStringSubmatch(out); len(m) == 3 {
		v, _ := strconv.ParseFloat(m[1], 64)
		usedGB = toGB(v, m[2])
		ok = true
	}
	if capacityGB > 0 {
		freeGB = max(0.0, capacityGB-usedGB)
	}
	if m := quotaPctRe.FindStringSubmatch(out); len(m) == 2 {
		v, _ := strconv.ParseFloat(m[1], 64)
		pct = v
	} else if capacityGB > 0 {
		pct = usedGB / capacityGB * 100.0
	}
	capacityGB = roundTo(capacityGB, 1)
	usedGB = roundTo(usedGB, 1)
	freeGB = roundTo(freeGB, 1)
	pct = roundTo(pct, 1)
	return
}

func findCachedDisk(disks []ProbeDisk, mounts ...string) *ProbeDisk {
	want := map[string]bool{}
	for _, m := range mounts {
		m = pathpkg.Clean(strings.TrimSpace(m))
		if m != "" && m != "." && m != "/" {
			want[m] = true
		}
	}
	for i := range disks {
		d := disks[i]
		if want[pathpkg.Clean(d.Mount)] {
			cp := d
			return &cp
		}
	}
	return nil
}

// StorageOverview returns live capacity and static policy for all three tiers.
func (s *Service) StorageOverview(ctx context.Context) (StorageOverview, error) {
	st, err := s.store.LoadStorage(ctx)
	if err != nil {
		return StorageOverview{}, err
	}
	now := time.Now().UTC()
	ov := StorageOverview{
		GeneratedAt: now.UnixMilli(),
		Policy:      st.Policy,
		Gateway:     st.Gateway,
		Tiers:       make([]StorageTierLive, 0, len(st.Tiers)),
		Namespaces:  []string{},
		BackupJobs:  st.BackupJobs,
	}
	if ov.BackupJobs == nil {
		ov.BackupJobs = []BackupJob{}
	}
	nsSet := map[string]bool{}

	for _, t := range st.Tiers {
		live := StorageTierLive{
			ID:           t.ID,
			Tier:         t.Tier,
			Name:         t.Name,
			NodeID:       t.NodeID,
			MountPoint:   t.MountPoint,
			BaseDir:      t.BaseDir,
			AccessMethod: t.AccessMethod,
			CheckedAt:    now.UnixMilli(),
		}
		switch t.Tier {
		case 0:
			root := s.tier0Root(st)
			live.BaseDir = root
			probe := strings.TrimSpace(t.MountPoint)
			if probe == "" {
				probe = root
			}
			total, used, free, pct, resolved, serr := statfsUsage(probe)
			if serr != nil {
				live.Online = false
				live.Error = serr.Error()
			} else {
				live.Online = true
				live.CapacityGB = total
				live.UsedGB = used
				live.FreeGB = free
				live.UsagePct = pct
				if resolved != "" && strings.TrimSpace(t.MountPoint) == "" {
					live.MountPoint = resolved
				}
			}
			if entries, rerr := os.ReadDir(root); rerr == nil {
				for _, ent := range entries {
					if ent.IsDir() {
						nsSet[ent.Name()] = true
					}
				}
			}

		case 1:
			base := strings.TrimSpace(t.BaseDir)
			if base == "" {
				base = tier1AllowedPrefix(st)
			}
			live.BaseDir = base
			lookupIDs := []string{}
			if id := strings.TrimSpace(t.NodeID); id != "" {
				lookupIDs = append(lookupIDs, id)
			}
			if t.NodeID != "nas-hi3798" {
				lookupIDs = append(lookupIDs, "nas-hi3798")
			}
			var cachedDisk *ProbeDisk
			for _, id := range lookupIDs {
				if liveNode, ok := s.cachedLiveNode(id); ok {
					mounts := []string{"/mnt/nas"}
					if mp := strings.TrimSpace(t.MountPoint); mp != "" {
						mounts = append(mounts, mp)
					}
					if d := findCachedDisk(liveNode.Disks, mounts...); d != nil {
						cachedDisk = d
						break
					}
				}
			}
			if cachedDisk != nil {
				live.Online = true
				live.CapacityGB = roundTo(float64(cachedDisk.TotalKB)/(1024*1024), 1)
				live.UsedGB = roundTo(float64(cachedDisk.UsedKB)/(1024*1024), 1)
				live.FreeGB = roundTo(float64(cachedDisk.AvailKB)/(1024*1024), 1)
				if cachedDisk.Pct > 0 {
					live.UsagePct = roundTo(cachedDisk.Pct, 1)
				} else if cachedDisk.TotalKB > 0 {
					live.UsagePct = roundTo(float64(cachedDisk.UsedKB)/float64(cachedDisk.TotalKB)*100.0, 1)
				}
			} else {
				mp := strings.TrimSpace(t.MountPoint)
				if mp == "" {
					mp = "/mnt/nas"
				}
				cmd := fmt.Sprintf("df -Pk %s | tail -n 1", shellQuote(mp))
				out, _, rerr := s.runTier1SSH(ctx, st, cmd, nil, s.cfg.SSHTimeout+4*time.Second)
				if rerr != nil {
					live.Online = false
					live.Error = rerr.Error()
				} else if tot, used, free, pct, ok := parseDiskFields(out); ok {
					live.Online = true
					live.CapacityGB = tot
					live.UsedGB = used
					live.FreeGB = free
					live.UsagePct = pct
				} else {
					live.Online = false
					live.Error = "df parse error"
				}
			}

		case 2:
			tool, _ := s.tier2Tool(st)
			key := fmt.Sprintf("%s|%s|%s", s.cfg.FleetDir, tool, s.cfg.DataDir)
			nowT := time.Now()
			quotaCacheMu.Lock()
			entry, hit := quotaCache[key]
			if hit && nowT.Before(entry.expires) {
				live.Online = true
				live.CapacityGB = entry.capacityGB
				live.UsedGB = entry.usedGB
				live.FreeGB = entry.freeGB
				live.UsagePct = entry.pct
				quotaCacheMu.Unlock()
				break
			}
			quotaCacheMu.Unlock()

			out, errOut, rerr := s.runBounded(ctx, 12*time.Second, tool, nil, "quota")
			if rerr != nil {
				live.Online = false
				detail := strings.TrimSpace(errOut)
				if detail == "" {
					detail = rerr.Error()
				}
				live.Error = detail
			} else {
				live.Online = true
				capGB, usedGB, freeGB, pct, ok := parseBaiduQuota(out)
				if ok {
					live.CapacityGB = capGB
					live.UsedGB = usedGB
					live.FreeGB = freeGB
					live.UsagePct = pct
					quotaCacheMu.Lock()
					quotaCache[key] = tier2QuotaEntry{
						expires:    nowT.Add(5 * time.Minute),
						capacityGB: capGB,
						usedGB:     usedGB,
						freeGB:     freeGB,
						pct:        pct,
					}
					quotaCacheMu.Unlock()
				}
			}

		default:
			live.Online = false
			live.Error = "unknown tier"
		}
		ov.Tiers = append(ov.Tiers, live)
	}

	if projects, perr := s.store.LoadProjects(ctx); perr == nil {
		for _, p := range projects.Projects {
			if ns := strings.TrimSpace(p.StorageNamespace); ns != "" && ValidateNamespace(ns) == nil {
				nsSet[ns] = true
			}
		}
	}
	for ns := range nsSet {
		ov.Namespaces = append(ov.Namespaces, ns)
	}
	sort.Strings(ov.Namespaces)
	for _, t := range ov.Tiers {
		if t.Online {
			ov.TotalCapacityGB += t.CapacityGB
			ov.TotalUsedGB += t.UsedGB
		}
	}
	ov.TotalCapacityGB = roundTo(ov.TotalCapacityGB, 1)
	ov.TotalUsedGB = roundTo(ov.TotalUsedGB, 1)
	return ov, nil
}

func parseSHA256Sidecar(data []byte) string {
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(fields[0])
}

// StorageList lists objects in a namespace on the given tier.
func (s *Service) StorageList(ctx context.Context, tier int, namespace string) ([]StorageObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ValidateNamespace(namespace); err != nil {
		return nil, err
	}
	if tier < 0 || tier > 2 {
		return nil, fmt.Errorf("%w: unsupported storage tier %d", ErrInvalid, tier)
	}
	st, err := s.store.LoadStorage(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]StorageObject, 0)
	switch tier {
	case 0:
		dir := filepath.Join(s.tier0Root(st), namespace)
		walkErr := filepath.WalkDir(dir, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				if errors.Is(werr, os.ErrNotExist) {
					return nil
				}
				return werr
			}
			if p == dir {
				return nil
			}
			rel, rerr := filepath.Rel(dir, p)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				info, _ := d.Info()
				obj := StorageObject{Name: rel, Path: p, Tier: 0, Namespace: namespace, IsDir: true}
				if info != nil {
					obj.ModTime = info.ModTime().UTC().UnixMilli()
				}
				out = append(out, obj)
				return nil
			}
			if strings.HasSuffix(d.Name(), ".sha256") {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			obj := StorageObject{
				Name:      rel,
				Path:      p,
				Tier:      0,
				Namespace: namespace,
				SizeBytes: info.Size(),
				ModTime:   info.ModTime().UTC().UnixMilli(),
			}
			if side, serr := readFileString(p + ".sha256"); serr == nil {
				obj.SHA256 = parseSHA256Sidecar([]byte(side))
			}
			out = append(out, obj)
			return nil
		})
		if walkErr != nil && !errors.Is(walkErr, os.ErrNotExist) {
			return nil, walkErr
		}

	case 1:
		remoteDir := pathpkg.Join(tier1NamespaceRoot(st), namespace)
		if err := checkAllowedTier1Path(st, remoteDir); err != nil {
			return nil, err
		}
		cmd := fmt.Sprintf("find %s -maxdepth 3 -type f ! -name '*.sha256' -printf '%%P|%%s|%%T@\\n' 2>/dev/null || true", shellQuote(remoteDir))
		outStr, _, rerr := s.runTier1SSH(ctx, st, cmd, nil, 15*time.Second)
		if rerr != nil {
			return nil, rerr
		}
		for _, line := range strings.Split(strings.TrimSpace(outStr), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.Split(line, "|")
			if len(parts) < 3 {
				continue
			}
			size, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
			var mod int64
			if f, ferr := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); ferr == nil {
				mod = int64(f * 1000)
			}
			name := strings.TrimPrefix(parts[0], "./")
			out = append(out, StorageObject{
				Name:      name,
				Path:      pathpkg.Join(remoteDir, name),
				Tier:      1,
				Namespace: namespace,
				SizeBytes: size,
				ModTime:   mod,
			})
		}

	case 2:
		remoteDir := pathpkg.Join(tier2NamespaceRoot(st), namespace)
		if err := checkAllowedTier2Path(st, remoteDir); err != nil {
			return nil, err
		}
		tool, _ := s.tier2Tool(st)
		outStr, _, rerr := s.runBounded(ctx, 30*time.Second, tool, nil, "ls", remoteDir)
		if rerr != nil {
			return nil, rerr
		}
		for _, line := range strings.Split(strings.TrimSpace(outStr), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.Contains(line, "文件大小") || strings.Contains(line, "----") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			last := fields[len(fields)-1]
			if last == "" || last == "." || last == ".." || strings.HasPrefix(last, "-") {
				continue
			}
			if strings.HasSuffix(last, "/") || strings.HasSuffix(last, ".sha256") {
				continue
			}
			base := pathpkg.Base(last)
			if base == "" || base == "." || base == "/" {
				continue
			}
			out = append(out, StorageObject{
				Name:      base,
				Path:      pathpkg.Join(remoteDir, base),
				Tier:      2,
				Namespace: namespace,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// StoragePut uploads an object into Tier 0 (local SSD), Tier 1 (NAS) or Tier 2 (BaiduPCS).
func (s *Service) StoragePut(ctx context.Context, actor string, req StoragePutRequest) (StoragePutResult, error) {
	if strings.TrimSpace(actor) == "" {
		actor = "keeper"
	}
	auditFail := func(target string, err error) (StoragePutResult, error) {
		s.store.RecordAudit(actor, "storage.put", target, false, err.Error())
		return StoragePutResult{}, err
	}
	if req.Tier < 0 || req.Tier > 2 {
		return auditFail(fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name),
			fmt.Errorf("%w: unsupported storage tier %d", ErrInvalid, req.Tier))
	}
	if err := ValidateNamespace(req.Namespace); err != nil {
		return auditFail(fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name), err)
	}
	if err := ValidateObjectName(req.Name); err != nil {
		return auditFail(fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name), err)
	}
	var data []byte
	if len(req.Data) > 0 {
		data = req.Data
	} else if strings.TrimSpace(req.SourcePath) != "" {
		b, rerr := os.ReadFile(req.SourcePath)
		if rerr != nil {
			return auditFail(fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name), rerr)
		}
		data = b
	} else {
		return auditFail(fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name),
			fmt.Errorf("%w: either data or source_path is required", ErrInvalid))
	}
	st, err := s.store.LoadStorage(ctx)
	if err != nil {
		return StoragePutResult{}, err
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	verify := req.VerifySHA256 || st.Gateway.DefaultVerifySHA256
	res := StoragePutResult{
		Tier:      req.Tier,
		Namespace: req.Namespace,
		Name:      req.Name,
		SizeBytes: int64(len(data)),
		SHA256:    digest,
		Targets:   map[string]string{},
	}

	switch req.Tier {
	case 0:
		root := s.tier0Root(st)
		nsDir := filepath.Join(root, req.Namespace)
		target := filepath.Join(nsDir, filepath.FromSlash(req.Name))
		rel, rerr := filepath.Rel(nsDir, target)
		if rerr != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			return auditFail("tier0:"+req.Namespace+"/"+req.Name, fmt.Errorf("%w: object path escapes namespace", ErrForbidden))
		}
		if werr := writeFileAtomic(target, data, 0o644); werr != nil {
			return auditFail("tier0:"+req.Namespace+"/"+req.Name, werr)
		}
		sidecar := digest + "  " + pathpkg.Base(req.Name) + "\n"
		if werr := writeFileAtomic(target+".sha256", []byte(sidecar), 0o644); werr != nil {
			return auditFail("tier0:"+req.Namespace+"/"+req.Name, werr)
		}
		back, rerr := os.ReadFile(target)
		if rerr != nil {
			return auditFail("tier0:"+req.Namespace+"/"+req.Name, rerr)
		}
		backSum := sha256.Sum256(back)
		res.Verified = hex.EncodeToString(backSum[:]) == digest
		res.Path = target
		res.Targets["tier0"] = target
		if verify && !res.Verified {
			return auditFail("tier0:"+req.Namespace+"/"+req.Name, fmt.Errorf("%w: tier0 sha256 verification failed", ErrInvalid))
		}

	case 1:
		remoteDir := pathpkg.Join(tier1NamespaceRoot(st), req.Namespace)
		remotePath := pathpkg.Join(remoteDir, req.Name)
		if err := checkAllowedTier1Path(st, remotePath); err != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, err)
		}
		base := pathpkg.Base(remotePath)
		sidecar := digest + "  " + base + "\n"
		tmpDir, terr := s.tempWorkDir("tier1-put-*")
		if terr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, terr)
		}
		defer os.RemoveAll(tmpDir)
		localPath := filepath.Join(tmpDir, base)
		if werr := os.WriteFile(localPath, data, 0o600); werr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, werr)
		}
		localSide := localPath + ".sha256"
		if werr := os.WriteFile(localSide, []byte(sidecar), 0o600); werr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, werr)
		}
		if _, _, werr := s.runTier1SSH(ctx, st, "mkdir -p "+shellQuote(remoteDir), nil, 20*time.Second); werr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, werr)
		}
		if uerr := s.scpTier1(ctx, st, localPath, remotePath, 60*time.Second); uerr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, uerr)
		}
		if uerr := s.scpTier1(ctx, st, localSide, remotePath+".sha256", 30*time.Second); uerr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, uerr)
		}
		verifyCmd := fmt.Sprintf("cd %s && sha256sum -c %s", shellQuote(remoteDir), shellQuote(base+".sha256"))
		out, _, verr := s.runTier1SSH(ctx, st, verifyCmd, nil, 20*time.Second)
		if verr != nil {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, verr)
		}
		if strings.Contains(strings.ToUpper(out), "FAILED") {
			return auditFail("tier1:"+req.Namespace+"/"+req.Name, fmt.Errorf("%w: tier1 remote sha256 verification failed", ErrInvalid))
		}
		res.Verified = true
		res.Path = remotePath
		res.Targets["tier1"] = remotePath

	case 2:
		remoteDir := pathpkg.Join(tier2NamespaceRoot(st), req.Namespace)
		remotePath := pathpkg.Join(remoteDir, req.Name)
		if err := checkAllowedTier2Path(st, remotePath); err != nil {
			return auditFail("tier2:"+req.Namespace+"/"+req.Name, err)
		}
		targetDir := pathpkg.Dir(remotePath)
		base := pathpkg.Base(remotePath)
		tool, _ := s.tier2Tool(st)
		tmpDir, terr := s.tempWorkDir("tier2-put-*")
		if terr != nil {
			return auditFail("tier2:"+req.Namespace+"/"+req.Name, terr)
		}
		defer os.RemoveAll(tmpDir)
		localPath := filepath.Join(tmpDir, base)
		if werr := os.WriteFile(localPath, data, 0o600); werr != nil {
			return auditFail("tier2:"+req.Namespace+"/"+req.Name, werr)
		}
		_, _, _ = s.runBounded(ctx, 30*time.Second, tool, nil, "mkdir", targetDir)
		if _, _, uerr := s.runBounded(ctx, 90*time.Second, tool, nil, "upload", "--policy", "overwrite", localPath, targetDir); uerr != nil {
			return auditFail("tier2:"+req.Namespace+"/"+req.Name, uerr)
		}
		out, _, lerr := s.runBounded(ctx, 30*time.Second, tool, nil, "ls", targetDir)
		if lerr != nil {
			return auditFail("tier2:"+req.Namespace+"/"+req.Name, lerr)
		}
		if !strings.Contains(out, base) {
			return auditFail("tier2:"+req.Namespace+"/"+req.Name,
				fmt.Errorf("%w: tier2 ls verification failed for %s", ErrInvalid, base))
		}
		res.Verified = true
		res.Path = remotePath
		res.Targets["tier2"] = remotePath
	}

	s.store.RecordAudit(actor, "storage.put", fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name), true, "sha256="+digest)
	if s.bus != nil {
		s.bus.Publish("fleet.storage", map[string]any{
			"op":        "put",
			"tier":      req.Tier,
			"namespace": req.Namespace,
			"name":      req.Name,
			"path":      res.Path,
			"sha256":    digest,
			"size":      res.SizeBytes,
		})
	}
	return res, nil
}

// StorageFetch retrieves an object from a tier and verifies its SHA256 sidecar.
func (s *Service) StorageFetch(ctx context.Context, actor string, req StorageFetchRequest) (StorageFetchResult, error) {
	if strings.TrimSpace(actor) == "" {
		actor = "keeper"
	}
	if req.Tier < 0 || req.Tier > 2 {
		return StorageFetchResult{}, fmt.Errorf("%w: unsupported storage tier %d", ErrInvalid, req.Tier)
	}
	if err := ValidateNamespace(req.Namespace); err != nil {
		return StorageFetchResult{}, err
	}
	if err := ValidateObjectName(req.Name); err != nil {
		return StorageFetchResult{}, err
	}
	st, err := s.store.LoadStorage(ctx)
	if err != nil {
		return StorageFetchResult{}, err
	}
	res := StorageFetchResult{
		Tier:      req.Tier,
		Namespace: req.Namespace,
		Name:      req.Name,
	}
	var data []byte
	verifySidecar := func(expected string) error {
		if expected == "" {
			return nil
		}
		actual := sha256Hex(data)
		if !strings.EqualFold(expected, actual) {
			return fmt.Errorf("%w: sha256 mismatch for %s (expected %s got %s)", ErrInvalid, req.Name, expected, actual)
		}
		res.Verified = true
		return nil
	}
	switch req.Tier {
	case 0:
		src := filepath.Join(s.tier0Root(st), req.Namespace, filepath.FromSlash(req.Name))
		b, rerr := os.ReadFile(src)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return StorageFetchResult{}, fmt.Errorf("%w: %s", ErrNotFound, src)
			}
			return StorageFetchResult{}, rerr
		}
		data = b
		res.Path = src
		if side, serr := os.ReadFile(src + ".sha256"); serr == nil {
			if verr := verifySidecar(parseSHA256Sidecar(side)); verr != nil {
				return StorageFetchResult{}, verr
			}
		}

	case 1:
		remotePath := pathpkg.Join(tier1NamespaceRoot(st), req.Namespace, req.Name)
		if err := checkAllowedTier1Path(st, remotePath); err != nil {
			return StorageFetchResult{}, err
		}
		out, _, rerr := s.runTier1SSH(ctx, st, fmt.Sprintf("cat %s", shellQuote(remotePath)), nil, 30*time.Second)
		if rerr != nil {
			return StorageFetchResult{}, rerr
		}
		data = []byte(out)
		res.Path = remotePath
		if sideOut, _, serr := s.runTier1SSH(ctx, st, fmt.Sprintf("cat %s 2>/dev/null || true", shellQuote(remotePath+".sha256")), nil, 10*time.Second); serr == nil {
			if verr := verifySidecar(parseSHA256Sidecar([]byte(sideOut))); verr != nil {
				return StorageFetchResult{}, verr
			}
		}

	case 2:
		remotePath := pathpkg.Join(tier2NamespaceRoot(st), req.Namespace, req.Name)
		if err := checkAllowedTier2Path(st, remotePath); err != nil {
			return StorageFetchResult{}, err
		}
		tool, _ := s.tier2Tool(st)
		tmpDir, terr := s.tempWorkDir("tier2-fetch-*")
		if terr != nil {
			return StorageFetchResult{}, terr
		}
		defer os.RemoveAll(tmpDir)
		if _, _, derr := s.runBounded(ctx, 120*time.Second, tool, nil, "download", remotePath, "-savedir", tmpDir); derr != nil {
			return StorageFetchResult{}, derr
		}
		localPath := filepath.Join(tmpDir, pathpkg.Base(req.Name))
		b, rerr := os.ReadFile(localPath)
		if rerr != nil {
			return StorageFetchResult{}, rerr
		}
		data = b
		res.Path = remotePath
		if sideOut, _, serr := s.runBounded(ctx, 30*time.Second, tool, nil, "cat", remotePath+".sha256"); serr == nil {
			if verr := verifySidecar(parseSHA256Sidecar([]byte(sideOut))); verr != nil {
				return StorageFetchResult{}, verr
			}
		}
	}
	sum := sha256.Sum256(data)
	res.SHA256 = hex.EncodeToString(sum[:])
	res.SizeBytes = int64(len(data))
	res.Data = data
	if strings.TrimSpace(req.DestPath) != "" {
		if werr := writeFileAtomic(req.DestPath, data, 0o644); werr != nil {
			return StorageFetchResult{}, werr
		}
	}
	s.store.RecordAudit(actor, "storage.fetch", fmt.Sprintf("tier%d:%s/%s", req.Tier, req.Namespace, req.Name), true, "sha256="+res.SHA256)
	if s.bus != nil {
		s.bus.Publish("fleet.storage", map[string]any{
			"op":        "fetch",
			"tier":      req.Tier,
			"namespace": req.Namespace,
			"name":      req.Name,
			"path":      res.Path,
			"sha256":    res.SHA256,
			"size":      res.SizeBytes,
		})
	}
	return res, nil
}
