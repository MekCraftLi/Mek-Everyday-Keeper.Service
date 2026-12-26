package fleet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/routers"
)

// RouterOverview projects fleet router telemetry into the existing Keeper
// routers.OverviewResponse shape for seamless chart compatibility.
func (s *Service) RouterOverview() routers.OverviewResponse {
	nodes, _ := s.store.ListNodes(context.Background())
	out := routers.OverviewResponse{
		Enabled:             true,
		PollIntervalSeconds: int(s.cfg.PollInterval / time.Second),
		Routers:             make([]routers.RouterLiveState, 0),
	}
	if out.PollIntervalSeconds <= 0 {
		out.PollIntervalSeconds = 60
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range nodes {
		if n.Role != "router" {
			continue
		}
		id := deviceIDForNode(n)
		role := "home"
		if n.ID == "r0-openwrt8" {
			role = "station"
		}
		st := routers.RouterLiveState{
			ID:        id,
			Name:      n.Name,
			Role:      role,
			IP:        n.Access.IP,
			Arch:      n.Arch,
			WANIF:     n.Capabilities.WANIface,
			LANIF:     n.Capabilities.LANIface,
			TunnelIF:  n.Capabilities.TunnelIface,
			DiskMount: n.Capabilities.DiskMount,
		}
		if live, ok := s.nodes[n.ID]; ok && live != nil {
			st.Online = live.Online
			st.LastPollAt = live.LastPollAt
			st.LastError = live.LastError
			st.CPUPct = copyFloatPtr(live.CPUPct)
			st.MemPct = copyFloatPtr(live.MemPct)
			st.MemUsedMB = copyFloatPtr(live.MemUsedMB)
			st.MemTotalMB = copyFloatPtr(live.MemTotalMB)
			st.Load1 = copyFloatPtr(live.Load1)
			st.Load5 = copyFloatPtr(live.Load5)
			st.Load15 = copyFloatPtr(live.Load15)
			st.TempC = copyFloatPtr(live.TempC)
			st.DiskPct = copyFloatPtr(live.DiskPct)
			st.DiskUsedMB = copyFloatPtr(live.DiskUsedMB)
			st.DiskTotalMB = copyFloatPtr(live.DiskTotalMB)
			st.UptimeSec = copyFloatPtr(live.UptimeSec)
			if live.Conntrack != nil {
				v := *live.Conntrack
				st.Conntrack = &v
			}
			st.WANRxBps = copyFloatPtr(live.WANRxBps)
			st.WANTxBps = copyFloatPtr(live.WANTxBps)
			st.TunnelRxBps = copyFloatPtr(live.TunnelRxBps)
			st.TunnelTxBps = copyFloatPtr(live.TunnelTxBps)
		}
		out.Routers = append(out.Routers, st)
	}
	return out
}

type tailscalePeer struct {
	HostName     string   `json:"HostName"`
	DNSName      string   `json:"DNSName"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	OS           string   `json:"OS"`
	Online       bool     `json:"Online"`
}

type tailscaleStatus struct {
	Self tailscalePeer            `json:"Self"`
	Peer map[string]tailscalePeer `json:"Peer"`
}

// Discover lists DHCP leases from managed routers plus Tailscale peers.
func (s *Service) Discover(ctx context.Context) ([]DiscoveredDevice, error) {
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	ipToNode := map[string]string{}
	nameToNode := map[string]string{}
	for _, n := range nodes {
		for _, ip := range nodeCandidates(n) {
			ipToNode[ip] = n.ID
		}
		nameToNode[strings.ToLower(n.ID)] = n.ID
		if n.Hostname != "" {
			nameToNode[strings.ToLower(n.Hostname)] = n.ID
		}
		if n.Domain != "" {
			nameToNode[strings.ToLower(n.Domain)] = n.ID
			if prefix := strings.SplitN(strings.ToLower(n.Domain), ".", 2)[0]; prefix != "" {
				nameToNode[prefix] = n.ID
			}
		}
	}
	resolveKnown := func(ip, hostname string) (bool, string) {
		if id, ok := ipToNode[ip]; ok {
			return true, id
		}
		if hostname != "" {
			if id, ok := nameToNode[strings.ToLower(hostname)]; ok {
				return true, id
			}
		}
		return false, ""
	}

	discovered := make([]DiscoveredDevice, 0)
	seen := map[string]bool{}
	addDevice := func(d DiscoveredDevice) {
		key := d.Source + "|" + d.IP + "|" + d.MAC + "|" + d.Hostname
		if seen[key] {
			return
		}
		seen[key] = true
		discovered = append(discovered, d)
	}

	for _, n := range nodes {
		leaseFile := strings.TrimSpace(n.Capabilities.DHCPLeasesFile)
		if leaseFile == "" {
			continue
		}
		if err := probeAllowed(n); err != nil {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(n.Access.ProbeMode))
		if mode != "ssh" {
			continue
		}
		cmd := fmt.Sprintf("cat %s 2>/dev/null || true", shellQuote(leaseFile))
		var out string
		for _, ip := range nodeCandidates(n) {
			o, _, e := s.runSSH(ctx, n, ip, cmd, nil, 2*time.Second)
			if e == nil && strings.TrimSpace(o) != "" {
				out = o
				break
			}
		}
		if out == "" {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 4 {
				continue
			}
			mac, ip, host := fields[1], fields[2], fields[3]
			if host == "*" {
				host = ""
			}
			known, nodeID := resolveKnown(ip, host)
			addDevice(DiscoveredDevice{
				Source:   "dhcp:" + n.ID,
				Site:     n.Site,
				IP:       ip,
				MAC:      mac,
				Hostname: host,
				Online:   true,
				Managed:  known,
				NodeID:   nodeID,
				Known:    known,
			})
		}
	}

	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	tsOut, _, tsErr := s.store.run(cctx, "tailscale", nil, "status", "--json")
	cancel()
	if tsErr == nil && strings.TrimSpace(tsOut) != "" {
		var ts tailscaleStatus
		if json.Unmarshal([]byte(tsOut), &ts) == nil {
			for _, peer := range ts.Peer {
				ip := ""
				for _, candidate := range peer.TailscaleIPs {
					if strings.Contains(candidate, ".") {
						ip = candidate
						break
					}
				}
				if ip == "" && len(peer.TailscaleIPs) > 0 {
					ip = peer.TailscaleIPs[0]
				}
				if ip == "" {
					continue
				}
				known, nodeID := resolveKnown(ip, peer.HostName)
				addDevice(DiscoveredDevice{
					Source:   "tailscale",
					Site:     "tailnet",
					IP:       ip,
					Hostname: peer.HostName,
					OS:       peer.OS,
					Online:   peer.Online,
					Managed:  known,
					NodeID:   nodeID,
					Known:    known,
				})
			}
		}
	}

	s.mu.Lock()
	s.lastDiscovery = append([]DiscoveredDevice(nil), discovered...)
	s.mu.Unlock()
	return discovered, nil
}

type syncFile struct {
	Name string
	Path string
	Data []byte
	Mode string
}

// SyncNodeSpec pushes mek-probe.sh, node.toml and README-MEK.md to a managed
// node using remote sha256 comparison so unchanged files never touch flash.
func (s *Service) SyncNodeSpec(ctx context.Context, nodeID string) (map[string]any, error) {
	n, err := s.store.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if err := GuardNodeTouch(n); err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(n.Access.ProbeMode))
	if mode == "local" {
		return map[string]any{
			"ok":        true,
			"node_id":   nodeID,
			"detail":    "local hub uses /srv/mek/fleet/probe/mek-probe.sh directly",
			"unchanged": []string{},
			"written":   []string{},
		}, nil
	}
	candidates := nodeCandidates(n)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("%w: node %s has no candidate IP", ErrInvalid, nodeID)
	}
	probeScript, err := os.ReadFile(filepath.Join(s.cfg.FleetDir, "probe", "mek-probe.sh"))
	if err != nil {
		return nil, fmt.Errorf("read local probe script: %w", err)
	}
	nodeToml, err := os.ReadFile(s.store.NodePath(nodeID))
	if err != nil {
		return nil, err
	}
	domains, _ := s.store.LoadDomains(ctx)
	storage, _ := s.store.LoadStorage(ctx)
	readme := []byte(RenderNodeReadme(n, domains.HubIP, domains, storage))

	etcDir := strings.TrimSpace(n.Paths.EtcDir)
	if etcDir == "" {
		etcDir = strings.TrimSpace(n.Constraints.PersistRoot)
	}
	if etcDir == "" {
		etcDir = "/opt/mek/etc"
	}
	probePath := strings.TrimSpace(n.Access.ProbePath)
	if probePath == "" {
		probePath = "/opt/mek/bin/mek-probe"
	}
	files := []syncFile{
		{Name: "mek-probe.sh", Path: probePath, Data: probeScript, Mode: "755"},
		{Name: "node.toml", Path: remoteJoin(etcDir, "node.toml"), Data: nodeToml, Mode: "644"},
		{Name: "README-MEK.md", Path: remoteJoin(etcDir, "README-MEK.md"), Data: readme, Mode: "644"},
	}

	var lastErr error
	for _, ip := range candidates {
		result, written, unchanged, serr := s.syncFilesToIP(ctx, n, ip, files)
		if serr == nil {
			return map[string]any{
				"ok":        true,
				"node_id":   nodeID,
				"ip":        ip,
				"files":     result,
				"written":   written,
				"unchanged": unchanged,
			}, nil
		}
		lastErr = serr
	}
	return nil, lastErr
}

func (s *Service) syncFilesToIP(ctx context.Context, n NodeSpec, ip string, files []syncFile) (map[string]string, []string, []string, error) {
	result := map[string]string{}
	written := make([]string, 0)
	unchanged := make([]string, 0)
	for _, f := range files {
		sum := sha256.Sum256(f.Data)
		localHex := hex.EncodeToString(sum[:])
		checkCmd := fmt.Sprintf("sha256sum %s 2>/dev/null || true", shellQuote(f.Path))
		out, errOut, err := s.runSSH(ctx, n, ip, checkCmd, nil, 2*time.Second)
		if err != nil {
			detail := strings.TrimSpace(errOut)
			if detail == "" {
				detail = err.Error()
			}
			return result, written, unchanged, fmt.Errorf("sync %s to %s: %s", f.Name, ip, detail)
		}
		fields := strings.Fields(strings.TrimSpace(out))
		if len(fields) > 0 && strings.EqualFold(fields[0], localHex) {
			result[f.Name] = "unchanged"
			unchanged = append(unchanged, f.Name)
			continue
		}
		dir := f.Path
		if idx := strings.LastIndex(f.Path, "/"); idx > 0 {
			dir = f.Path[:idx]
		} else {
			dir = "."
		}
		tmp := f.Path + ".mek.tmp"
		writeCmd := fmt.Sprintf("mkdir -p %s && cat > %s && chmod %s %s && mv %s %s",
			shellQuote(dir), shellQuote(tmp), f.Mode, shellQuote(tmp), shellQuote(tmp), shellQuote(f.Path))
		if _, wErrOut, err := s.runSSH(ctx, n, ip, writeCmd, f.Data, 5*time.Second); err != nil {
			detail := strings.TrimSpace(wErrOut)
			if detail == "" {
				detail = err.Error()
			}
			return result, written, unchanged, fmt.Errorf("sync %s to %s: %s", f.Name, ip, detail)
		}
		result[f.Name] = "written"
		written = append(written, f.Name)
	}
	return result, written, unchanged, nil
}

func (s *Service) snapshotLive(id string) (NodeLive, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if live, ok := s.nodes[id]; ok && live != nil {
		return *live, true
	}
	return NodeLive{}, false
}
