package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/routers"
)

func fptr(v float64) *float64         { return conv.Ptr(v) }
func i64ptr(v int64) *int64           { return conv.Ptr(v) }
func copyFloatPtr(p *float64) *float64 { return conv.CopyPtr(p) }
func roundTo(v float64, decimals int) float64 {
	return conv.RoundTo(v, decimals)
}

// ParseProbeOutput parses the JSON line emitted by mek-probe.sh (or router probes).
func ParseProbeOutput(raw string) (*ProbeOutput, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, fmt.Errorf("%w: empty probe output", ErrInvalid)
	}
	// Take the last line that looks like a JSON object (SSH warnings may precede it).
	jsonLine := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			jsonLine = trimmed
		}
	}
	if jsonLine == "" {
		// Try raw payload directly (in case of pretty-printed JSON).
		if strings.HasPrefix(text, "{") {
			jsonLine = text
		} else {
			return nil, fmt.Errorf("%w: no JSON object found in probe output", ErrInvalid)
		}
	}
	var out ProbeOutput
	if err := json.Unmarshal([]byte(jsonLine), &out); err != nil {
		return nil, fmt.Errorf("%w: invalid probe json: %v", ErrInvalid, err)
	}
	if out.Hostname == "" && out.TS == 0 && out.MemTotalKB == 0 && out.CPUTotal == 0 && len(out.Disks) == 0 {
		return nil, fmt.Errorf("%w: probe output contained no usable fields", ErrInvalid)
	}
	if out.Net == nil {
		out.Net = map[string]ProbeNetCounters{}
	}
	return &out, nil
}

func probeAllowed(n NodeSpec) error {
	mode := strings.ToLower(strings.TrimSpace(n.Access.ProbeMode))
	if mode == "" || mode == "none" {
		return fmt.Errorf("%w: node %s has probe_mode=%q (passive/read-only archive)", ErrForbidden, n.ID, n.Access.ProbeMode)
	}
	if n.Management == "passive" {
		return fmt.Errorf("%w: node %s has management=passive (read-only archive)", ErrForbidden, n.ID)
	}
	if n.Touch == "never" && mode != "push" {
		return fmt.Errorf("%w: node %s has touch=never (zero-touch archive)", ErrForbidden, n.ID)
	}
	return nil
}

func deviceIDForNode(n NodeSpec) string {
	switch n.ID {
	case "r0-openwrt8":
		return "router-openwrt8"
	case "r2-mr3000d":
		return "router-mr3000d"
	default:
		return n.ID
	}
}

func nodeCandidates(n NodeSpec) []string {
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	add := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" || seen[ip] {
			return
		}
		seen[ip] = true
		out = append(out, ip)
	}
	add(n.Access.IP)
	add(n.Access.StaticTargetIP)
	for _, ip := range n.Access.AltIPs {
		add(ip)
	}
	return out
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func remoteJoin(dir, name string) string {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func (s *Service) sshTimeoutSeconds() int {
	sec := int(s.cfg.SSHTimeout / time.Second)
	if sec <= 0 {
		sec = 6
	}
	return sec
}

func (s *Service) sshArgs(ip string, port int, user, remoteCmd string) []string {
	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", s.sshTimeoutSeconds()),
		"-o", "StrictHostKeyChecking=accept-new",
	}
	if port > 0 && port != 22 {
		args = append(args, "-p", strconv.Itoa(port))
	}
	target := ip
	if user != "" {
		target = user + "@" + ip
	}
	args = append(args, target, remoteCmd)
	return args
}

func (s *Service) runSSH(ctx context.Context, n NodeSpec, ip, remoteCmd string, stdin []byte, extra time.Duration) (string, string, error) {
	timeout := s.cfg.SSHTimeout + extra
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := s.sshArgs(ip, n.Access.SSHPort, n.Access.SSHUser, remoteCmd)
	return s.store.run(cctx, "ssh", stdin, args...)
}

// ProbeNode runs an on-demand probe for one node, strictly honoring guards.
func (s *Service) ProbeNode(ctx context.Context, id string) (NodeLive, error) {
	return s.probeNode(ctx, id, false)
}

func (s *Service) probeNode(ctx context.Context, id string, respectBackoff bool) (NodeLive, error) {
	if err := ctx.Err(); err != nil {
		return NodeLive{}, err
	}
	n, err := s.store.GetNode(ctx, id)
	if err != nil {
		return NodeLive{}, err
	}
	if err := probeAllowed(n); err != nil {
		return NodeLive{}, err
	}
	now := time.Now().UTC()
	nowMs := now.UnixMilli()
	if respectBackoff && n.Access.AllowOffline {
		if cur, ok := s.snapshotLive(id); ok && cur.BackoffUntil > nowMs {
			return cur, nil
		}
	}
	mode := strings.ToLower(strings.TrimSpace(n.Access.ProbeMode))
	if mode == "push" {
		return s.enrichPushNode(ctx, n, nowMs)
	}

	var (
		raw      string
		activeIP string
		rtt      *float64
	)
	switch mode {
	case "local":
		activeIP = n.Access.IP
		if activeIP == "" {
			activeIP = "127.0.0.1"
		}
		script := n.Access.ProbePath
		if strings.TrimSpace(script) == "" {
			script = filepath.Join(s.cfg.FleetDir, "probe", "mek-probe.sh")
		}
		csv := strings.Join(n.Capabilities.Services, ",")
		args := []string{script}
		if csv != "" {
			args = append(args, csv)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, errOut, err := s.store.run(cctx, "sh", nil, args...)
		cancel()
		if err != nil {
			detail := strings.TrimSpace(errOut)
			if detail == "" {
				detail = err.Error()
			}
			live := s.applyProbeError(n, activeIP, "local probe failed: "+detail, nowMs)
			return live, nil
		}
		raw = out
	case "ssh":
		raw, activeIP, rtt, err = s.runSSHProbe(ctx, n)
		if err != nil {
			live := s.applyProbeError(n, activeIP, err.Error(), nowMs)
			return live, nil
		}
	case "ping-only":
		raw, activeIP, rtt, err = s.runPingProbe(ctx, n)
		if err != nil {
			live := s.applyProbeError(n, activeIP, err.Error(), nowMs)
			return live, nil
		}
		live := NodeLive{
			ID:            n.ID,
			Spec:          n,
			Online:        true,
			Status:        "online",
			ActiveIP:      activeIP,
			ProbeMode:     mode,
			LastPollAt:    nowMs,
			LastSuccessAt: nowMs,
			RTTMs:         rtt,
			Hostname:      n.Hostname,
			Arch:          n.Arch,
		}
		s.mu.Lock()
		s.failures[n.ID] = 0
		cp := live
		s.nodes[n.ID] = &cp
		s.mu.Unlock()
		return live, nil
	default:
		return NodeLive{}, fmt.Errorf("%w: unsupported probe_mode %q for node %s", ErrForbidden, n.Access.ProbeMode, n.ID)
	}

	parsed, perr := ParseProbeOutput(raw)
	if perr != nil {
		live := s.applyProbeError(n, activeIP, perr.Error(), nowMs)
		return live, nil
	}
	live := s.applyProbeResult(n, parsed, activeIP, nowMs, rtt)
	s.ingestNodeTelemetry(ctx, n, live, nowMs)
	return live, nil
}

func (s *Service) runSSHProbe(ctx context.Context, n NodeSpec) (string, string, *float64, error) {
	candidates := nodeCandidates(n)
	if len(candidates) == 0 {
		return "", "", nil, fmt.Errorf("%w: node %s has no candidate IP", ErrInvalid, n.ID)
	}
	probePath := n.Access.ProbePath
	if strings.TrimSpace(probePath) == "" {
		probePath = "/opt/mek/bin/mek-probe"
	}
	csv := strings.Join(n.Capabilities.Services, ",")
	probeCmd := shellQuote(probePath)
	if csv != "" {
		probeCmd += " " + shellQuote(csv)
	}
	fallbackCmd := "sh -s --"
	if csv != "" {
		fallbackCmd += " " + shellQuote(csv)
	}
	scriptBytes, scriptErr := os.ReadFile(filepath.Join(s.cfg.FleetDir, "probe", "mek-probe.sh"))

	var lastErr string
	var lastIP string
	for _, ip := range candidates {
		lastIP = ip
		start := time.Now()
		out, errOut, err := s.runSSH(ctx, n, ip, probeCmd, nil, 2*time.Second)
		if err == nil && strings.Contains(out, "{") {
			rtt := float64(time.Since(start).Milliseconds())
			return out, ip, &rtt, nil
		}
		if err != nil {
			lastErr = strings.TrimSpace(errOut)
			if lastErr == "" {
				lastErr = err.Error()
			}
		} else {
			lastErr = "empty probe output"
		}
		// Fallback: pipe the local mek-probe.sh via ssh stdin (sh -s -- <csv>).
		if scriptErr == nil {
			out2, errOut2, err2 := s.runSSH(ctx, n, ip, fallbackCmd, scriptBytes, 2*time.Second)
			if err2 == nil && strings.Contains(out2, "{") {
				rtt := float64(time.Since(start).Milliseconds())
				return out2, ip, &rtt, nil
			}
			if err2 != nil {
				detail := strings.TrimSpace(errOut2)
				if detail == "" {
					detail = err2.Error()
				}
				lastErr = detail
			}
		}
	}
	return "", lastIP, nil, fmt.Errorf("ssh probe failed for node %s: %s", n.ID, lastErr)
}

func (s *Service) runPingProbe(ctx context.Context, n NodeSpec) (string, string, *float64, error) {
	candidates := nodeCandidates(n)
	if len(candidates) == 0 {
		return "", "", nil, fmt.Errorf("%w: node %s has no candidate IP", ErrInvalid, n.ID)
	}
	var lastErr string
	lastIP := ""
	for _, ip := range candidates {
		lastIP = ip
		cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		out, errOut, err := s.store.run(cctx, "ping", nil, "-c", "1", "-W", "2", ip)
		cancel()
		if err == nil {
			var rtt *float64
			for _, tok := range strings.Fields(out) {
				if strings.HasPrefix(tok, "time=") {
					v := strings.TrimSuffix(strings.TrimPrefix(tok, "time="), "ms")
					if parsed, perr := strconv.ParseFloat(v, 64); perr == nil {
						rtt = fptr(parsed)
					}
				}
			}
			return "", ip, rtt, nil
		}
		lastErr = strings.TrimSpace(errOut)
		if lastErr == "" {
			lastErr = err.Error()
		}
	}
	return "", lastIP, nil, fmt.Errorf("ping probe failed for node %s: %s", n.ID, lastErr)
}

func selectProbeDisk(n NodeSpec, disks []ProbeDisk) *ProbeDisk {
	if len(disks) == 0 {
		return nil
	}
	target := strings.TrimSpace(n.Capabilities.DiskMount)
	if target != "" {
		for i := range disks {
			if disks[i].Mount == target {
				d := disks[i]
				return &d
			}
		}
	}
	var chosen *ProbeDisk
	for i := range disks {
		d := disks[i]
		if n.Constraints.FlashRO && d.Mount == "/" {
			continue
		}
		if chosen == nil || d.Pct > chosen.Pct {
			cp := d
			chosen = &cp
		}
	}
	if chosen == nil {
		d := disks[0]
		return &d
	}
	return chosen
}

func (s *Service) applyProbeResult(n NodeSpec, parsed *ProbeOutput, activeIP string, nowMs int64, rtt *float64) NodeLive {
	curTS := parsed.TS
	if curTS <= 0 {
		curTS = nowMs / 1000
	}

	s.mu.Lock()
	prev, hasPrev := s.prev[n.ID]
	live := NodeLive{
		ID:            n.ID,
		Spec:          n,
		Online:        true,
		Status:        "online",
		ActiveIP:      activeIP,
		ProbeMode:     n.Access.ProbeMode,
		LastPollAt:    nowMs,
		LastSuccessAt: nowMs,
		Probe:         parsed,
		RTTMs:         rtt,
		Hostname:      parsed.Hostname,
		Arch:          parsed.Arch,
		Kernel:        parsed.Kernel,
		Cores:         parsed.Cores,
		Disks:         parsed.Disks,
		Ifaces:        parsed.Ifaces,
		Services:      parsed.Services,
	}
	if live.Hostname == "" {
		live.Hostname = n.Hostname
	}
	if live.Arch == "" {
		live.Arch = n.Arch
	}

	// Delta CPU % and interface byte rates from cumulative counters.
	if hasPrev && prev != nil && curTS > prev.tsSec && prev.tsSec > 0 {
		dt := float64(curTS - prev.tsSec)
		if prev.cpuTotal > 0 && parsed.CPUTotal > prev.cpuTotal && parsed.CPUIdle >= prev.cpuIdle {
			dTotal := float64(parsed.CPUTotal - prev.cpuTotal)
			dIdle := float64(parsed.CPUIdle - prev.cpuIdle)
			pct := roundTo(math.Max(0, math.Min(100, (dTotal-dIdle)/dTotal*100.0)), 2)
			live.CPUPct = fptr(pct)
		}
		if prevNet, ok := prev.net[n.Capabilities.WANIface]; ok && n.Capabilities.WANIface != "" {
			if curNet, ok2 := parsed.Net[n.Capabilities.WANIface]; ok2 {
				if curNet.Rx >= prevNet.Rx {
					live.WANRxBps = fptr(roundTo(float64(curNet.Rx-prevNet.Rx)*8.0/dt, 0))
				}
				if curNet.Tx >= prevNet.Tx {
					live.WANTxBps = fptr(roundTo(float64(curNet.Tx-prevNet.Tx)*8.0/dt, 0))
				}
			}
		}
		if prevNet, ok := prev.net[n.Capabilities.TunnelIface]; ok && n.Capabilities.TunnelIface != "" {
			if curNet, ok2 := parsed.Net[n.Capabilities.TunnelIface]; ok2 {
				if curNet.Rx >= prevNet.Rx {
					live.TunnelRxBps = fptr(roundTo(float64(curNet.Rx-prevNet.Rx)*8.0/dt, 0))
				}
				if curNet.Tx >= prevNet.Tx {
					live.TunnelTxBps = fptr(roundTo(float64(curNet.Tx-prevNet.Tx)*8.0/dt, 0))
				}
			}
		}
	}
	s.prev[n.ID] = &probeCounterSnapshot{
		tsSec:    curTS,
		cpuTotal: parsed.CPUTotal,
		cpuIdle:  parsed.CPUIdle,
		net:      parsed.Net,
	}
	s.failures[n.ID] = 0

	// Memory / swap.
	if parsed.MemTotalKB > 0 {
		usedKB := parsed.MemTotalKB
		if parsed.MemAvailKB <= parsed.MemTotalKB {
			usedKB = parsed.MemTotalKB - parsed.MemAvailKB
		}
		memPct := roundTo(float64(usedKB)*100.0/float64(parsed.MemTotalKB), 2)
		live.MemPct = fptr(memPct)
		live.MemUsedMB = fptr(roundTo(float64(usedKB)/1024.0, 1))
		live.MemTotalMB = fptr(roundTo(float64(parsed.MemTotalKB)/1024.0, 1))
		live.MemAvailMB = fptr(roundTo(float64(parsed.MemAvailKB)/1024.0, 1))
	}
	if parsed.SwapTotalKB > 0 {
		swapPct := roundTo(float64(parsed.SwapUsedKB)*100.0/float64(parsed.SwapTotalKB), 2)
		if swapPct < 0 {
			swapPct = 0
		}
		live.SwapPct = fptr(swapPct)
	}
	if parsed.Cores > 0 || parsed.Load1 > 0 || parsed.Load5 > 0 || parsed.Load15 > 0 {
		live.Load1 = fptr(roundTo(parsed.Load1, 2))
		live.Load5 = fptr(roundTo(parsed.Load5, 2))
		live.Load15 = fptr(roundTo(parsed.Load15, 2))
	}
	if parsed.UptimeS > 0 {
		live.UptimeSec = fptr(math.Round(parsed.UptimeS))
	}
	if parsed.TempC != nil {
		live.TempC = fptr(roundTo(*parsed.TempC, 1))
	}
	if parsed.Conntrack != nil {
		live.Conntrack = i64ptr(*parsed.Conntrack)
	}
	if d := selectProbeDisk(n, parsed.Disks); d != nil {
		live.DiskPct = fptr(roundTo(d.Pct, 1))
		live.DiskUsedMB = fptr(roundTo(float64(d.UsedKB)/1024.0, 1))
		live.DiskTotalMB = fptr(roundTo(float64(d.TotalKB)/1024.0, 1))
	}

	// Preserve previous computed values when this sample did not produce a delta.
	if prevLive, ok := s.nodes[n.ID]; ok && prevLive != nil {
		if live.CPUPct == nil {
			live.CPUPct = copyFloatPtr(prevLive.CPUPct)
		}
		if live.WANRxBps == nil {
			live.WANRxBps = copyFloatPtr(prevLive.WANRxBps)
			live.WANTxBps = copyFloatPtr(prevLive.WANTxBps)
		}
		if live.TunnelRxBps == nil {
			live.TunnelRxBps = copyFloatPtr(prevLive.TunnelRxBps)
			live.TunnelTxBps = copyFloatPtr(prevLive.TunnelTxBps)
		}
	}

	// Constraint alerts.
	alerts := make([]string, 0)
	if n.Constraints.RAMServiceBudgetMB > 0 && parsed.MemAvailKB > 0 && float64(parsed.MemAvailKB)/1024.0 < 50 {
		alerts = append(alerts, fmt.Sprintf("low available memory: %.0f MiB (<50 MiB)", float64(parsed.MemAvailKB)/1024.0))
	}
	if n.Constraints.SwapWarnPct > 0 && live.SwapPct != nil && *live.SwapPct >= n.Constraints.SwapWarnPct {
		alerts = append(alerts, fmt.Sprintf("swap usage %.0f%% >= warn %.0f%%", *live.SwapPct, n.Constraints.SwapWarnPct))
	}
	if n.Constraints.DiskWarnPct > 0 && live.DiskPct != nil && *live.DiskPct >= n.Constraints.DiskWarnPct {
		alerts = append(alerts, fmt.Sprintf("disk usage %.0f%% >= warn %.0f%%", *live.DiskPct, n.Constraints.DiskWarnPct))
	}
	for _, sc := range parsed.Services {
		if !sc.Up {
			alerts = append(alerts, "declared service down: "+sc.Name)
		}
	}
	live.Alerts = alerts

	cp := live
	s.nodes[n.ID] = &cp
	s.mu.Unlock()
	return live
}

func (s *Service) applyProbeError(n NodeSpec, activeIP, errMsg string, nowMs int64) NodeLive {
	s.mu.Lock()
	defer s.mu.Unlock()
	failures := s.failures[n.ID] + 1
	s.failures[n.ID] = failures
	var backoffUntil int64
	if n.Access.AllowOffline {
		base := 30.0
		maxBackoff := 600.0
		if n.Watchdog != nil {
			if n.Watchdog.BackoffInitialSeconds > 0 {
				base = float64(n.Watchdog.BackoffInitialSeconds)
			}
			if n.Watchdog.BackoffMaxSeconds > 0 {
				maxBackoff = float64(n.Watchdog.BackoffMaxSeconds)
			}
		}
		exp := math.Pow(2, float64(failures-1))
		if exp > 64 {
			exp = 64
		}
		sec := base * exp
		if sec > maxBackoff {
			sec = maxBackoff
		}
		backoffUntil = nowMs + int64(sec*1000)
	}
	status := "offline"
	if n.Access.AllowOffline {
		status = "offline-expected"
	}
	live := NodeLive{
		ID:           n.ID,
		Spec:         n,
		Online:       false,
		Status:       status,
		ActiveIP:     activeIP,
		ProbeMode:    n.Access.ProbeMode,
		LastPollAt:   nowMs,
		LastError:    errMsg,
		BackoffUntil: backoffUntil,
		Hostname:     n.Hostname,
		Arch:         n.Arch,
	}
	if prev, ok := s.nodes[n.ID]; ok && prev != nil {
		live.LastSuccessAt = prev.LastSuccessAt
		live.Probe = prev.Probe
		live.Hostname = prev.Hostname
		live.Arch = prev.Arch
		live.Kernel = prev.Kernel
		live.Cores = prev.Cores
		live.RTTMs = prev.RTTMs
		live.CPUPct = copyFloatPtr(prev.CPUPct)
		live.MemPct = copyFloatPtr(prev.MemPct)
		live.MemUsedMB = copyFloatPtr(prev.MemUsedMB)
		live.MemTotalMB = copyFloatPtr(prev.MemTotalMB)
		live.MemAvailMB = copyFloatPtr(prev.MemAvailMB)
		live.SwapPct = copyFloatPtr(prev.SwapPct)
		live.TempC = copyFloatPtr(prev.TempC)
		live.Load1 = copyFloatPtr(prev.Load1)
		live.Load5 = copyFloatPtr(prev.Load5)
		live.Load15 = copyFloatPtr(prev.Load15)
		live.UptimeSec = copyFloatPtr(prev.UptimeSec)
		live.Conntrack = prev.Conntrack
		live.DiskPct = copyFloatPtr(prev.DiskPct)
		live.DiskUsedMB = copyFloatPtr(prev.DiskUsedMB)
		live.DiskTotalMB = copyFloatPtr(prev.DiskTotalMB)
		live.Disks = prev.Disks
		live.Ifaces = prev.Ifaces
		live.WANRxBps = copyFloatPtr(prev.WANRxBps)
		live.WANTxBps = copyFloatPtr(prev.WANTxBps)
		live.TunnelRxBps = copyFloatPtr(prev.TunnelRxBps)
		live.TunnelTxBps = copyFloatPtr(prev.TunnelTxBps)
		live.Services = prev.Services
	}
	cp := live
	s.nodes[n.ID] = &cp
	return live
}

func (s *Service) ingestNodeTelemetry(ctx context.Context, n NodeSpec, live NodeLive, nowMs int64) {
	if s.db == nil || !live.Online {
		return
	}
	devID := deviceIDForNode(n)
	devOS := n.OS
	if n.Role == "router" {
		devOS = routers.DeviceOS
	}
	_ = s.db.UpsertDevice(ctx, model.Device{
		ID:         devID,
		Name:       n.Name,
		OS:         devOS,
		LastSeenAt: nowMs,
	})
	var samples []model.MetricSample
	add := func(metric string, val float64) {
		samples = append(samples, model.MetricSample{
			DeviceID: devID,
			Metric:   metric,
			TS:       nowMs,
			Value:    val,
		})
	}
	if live.CPUPct != nil {
		add("cpu.usage_pct", *live.CPUPct)
	}
	if live.MemPct != nil {
		add("mem.usage_pct", *live.MemPct)
	}
	if live.MemUsedMB != nil {
		add("mem.used_mb", *live.MemUsedMB)
	}
	if live.Load1 != nil {
		add("cpu.load1", *live.Load1)
	}
	if live.TempC != nil {
		add("thermal.temp_c", *live.TempC)
	}
	if live.DiskPct != nil {
		add("disk.usage_pct", *live.DiskPct)
	}
	if live.Conntrack != nil {
		add("router.conntrack", float64(*live.Conntrack))
	}
	if live.WANRxBps != nil {
		add("net.rx_bps", *live.WANRxBps)
	}
	if live.WANTxBps != nil {
		add("net.tx_bps", *live.WANTxBps)
	}
	if live.TunnelRxBps != nil {
		add("net.tunnel_rx_bps", *live.TunnelRxBps)
	}
	if live.TunnelTxBps != nil {
		add("net.tunnel_tx_bps", *live.TunnelTxBps)
	}
	if len(samples) > 0 {
		_, _ = s.db.IngestMetrics(ctx, samples)
	}
}

func (s *Service) enrichPushNode(ctx context.Context, n NodeSpec, nowMs int64) (NodeLive, error) {
	live := NodeLive{
		ID:         n.ID,
		Spec:       n,
		Push:       true,
		ProbeMode:  "push",
		Status:     "offline",
		Hostname:   n.Hostname,
		Arch:       n.Arch,
		LastPollAt: nowMs,
	}
	devID := strings.TrimSpace(n.Access.KeeperDeviceID)
	if devID == "" {
		devID = n.ID
	}
	if s.db == nil {
		live.PushStatus = "no-db"
		s.mu.Lock()
		cp := live
		s.nodes[n.ID] = &cp
		s.mu.Unlock()
		return live, nil
	}
	var lastSeen int64
	if devices, err := s.db.ListDevices(ctx); err == nil {
		for _, d := range devices {
			if d.ID == devID {
				lastSeen = d.LastSeenAt
				break
			}
		}
	}
	signals, _ := s.db.QueryDeviceLiveSignals(ctx, []string{devID})
	sig := signals[devID]
	if sig.CpuPct != nil {
		live.CPUPct = copyFloatPtr(sig.CpuPct)
	}
	if sig.MemPct != nil {
		live.MemPct = copyFloatPtr(sig.MemPct)
	}
	if sig.TempC != nil {
		live.TempC = copyFloatPtr(sig.TempC)
	}
	if sig.Load1 != nil {
		live.Load1 = copyFloatPtr(sig.Load1)
	}
	if sig.DiskPct != nil {
		live.DiskPct = copyFloatPtr(sig.DiskPct)
	}
	if sig.BatteryPct != nil {
		live.BatteryPct = copyFloatPtr(sig.BatteryPct)
	}
	live.LastEventAt = sig.LastEventAt
	if activity := strings.TrimSpace(strings.Join([]string{sig.LastProcess, sig.LastTitle, sig.LastDomain, sig.LastDocument}, " · ")); activity != "·" {
		activity = strings.Trim(activity, " ·")
		if activity != "" {
			live.LastActivity = activity
		}
	}
	latestTS := lastSeen
	if sig.LastMetricAt > latestTS {
		latestTS = sig.LastMetricAt
	}
	if sig.LastEventAt > latestTS {
		latestTS = sig.LastEventAt
	}
	staleSec := int64(300)
	if n.Watchdog != nil && n.Watchdog.StaleSeconds > 0 {
		staleSec = int64(n.Watchdog.StaleSeconds)
	}
	if latestTS == 0 {
		live.PushStatus = "no-data"
		live.Status = "offline"
		live.Online = false
	} else {
		live.LastSuccessAt = latestTS
		ageMs := nowMs - latestTS
		if ageMs < 0 {
			ageMs = 0
		}
		if ageMs <= staleSec*1000 {
			live.Online = true
			live.Status = "online"
			live.PushStatus = "fresh"
		} else {
			live.Online = false
			live.Status = "push-stale"
			live.PushStatus = "stale"
			live.LastError = fmt.Sprintf("last push %.0fs ago (stale threshold %ds)", float64(ageMs)/1000.0, staleSec)
		}
	}
	s.mu.Lock()
	cp := live
	s.nodes[n.ID] = &cp
	s.mu.Unlock()
	return live, nil
}

// ProbeAll probes all eligible nodes once (skipping passive/zero-touch nodes).
func (s *Service) ProbeAll(ctx context.Context) ([]NodeLive, error) {
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NodeLive, 0, len(nodes))
	for _, n := range nodes {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		mode := strings.ToLower(strings.TrimSpace(n.Access.ProbeMode))
		if mode == "" || mode == "none" || n.Management == "passive" {
			continue
		}
		if n.Touch == "never" && mode != "push" {
			continue
		}
		live, perr := s.probeNode(ctx, n.ID, true)
		if perr != nil {
			if isForbidden(perr) {
				continue
			}
			continue
		}
		out = append(out, live)
	}
	return out, nil
}

func isForbidden(err error) bool {
	return err != nil && (errorsIs(err, ErrForbidden) || errorsIs(err, ErrNotFound))
}

func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

