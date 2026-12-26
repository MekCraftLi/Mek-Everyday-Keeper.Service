package fleet

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func findSSBinary() string {
	for _, cand := range []string{"/usr/sbin/ss", "/sbin/ss"} {
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath("ss"); err == nil && p != "" {
		return p
	}
	return "ss"
}

func readFileString(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// runBounded executes a command through the store runner with a deadline.
func (s *Service) runBounded(ctx context.Context, timeout time.Duration, name string, stdin []byte, args ...string) (string, string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.store.run(cctx, name, stdin, args...)
}

// cachedLiveNode returns the latest cached telemetry for a node without doing any I/O.
func (s *Service) cachedLiveNode(id string) (NodeLive, bool) {
	if strings.TrimSpace(id) == "" {
		return NodeLive{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if live, ok := s.nodes[id]; ok && live != nil {
		return *live, true
	}
	return NodeLive{}, false
}

func parseContainers(out string) map[string]ContainerStatus {
	res := map[string]ContainerStatus{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 3 {
			continue
		}
		cs := ContainerStatus{Name: strings.TrimSpace(parts[0]), State: strings.TrimSpace(parts[1]), Status: strings.TrimSpace(parts[2])}
		if len(parts) >= 4 {
			cs.Image = strings.TrimSpace(parts[3])
		}
		if cs.Name == "" {
			continue
		}
		res[cs.Name] = cs
	}
	return res
}

func parseListenPorts(out string) map[int]bool {
	ports := map[int]bool{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		local := fields[3]
		if idx := strings.LastIndex(local, ":"); idx >= 0 && idx+1 < len(local) {
			if p, err := strconv.Atoi(local[idx+1:]); err == nil {
				ports[p] = true
			}
		}
	}
	return ports
}

func parseSystemctlShow(out, unit, scope string) UnitStatus {
	ui := UnitStatus{
		Unit:        unit,
		Scope:       scope,
		ActiveState: "unknown",
	}
	for _, line := range strings.Split(out, "\n") {
		idx := strings.Index(line, "=")
		if idx <= 0 {
			continue
		}
		key, val := strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:])
		switch key {
		case "ActiveState":
			if val != "" {
				ui.ActiveState = val
			}
		case "SubState":
			ui.SubState = val
		case "UnitFileState":
			ui.Enabled = val
		case "MainPID":
			if n, err := strconv.Atoi(val); err == nil {
				ui.MainPID = n
			}
		case "MemoryCurrent":
			if n, err := strconv.ParseInt(val, 10, 64); err == nil && n > 0 && n < (1<<60) {
				ui.MemoryMB = roundTo(float64(n)/1024.0/1024.0, 1)
			}
		}
	}
	return ui
}

func (s *Service) systemdUnitStatus(ctx context.Context, unit string, system bool) UnitStatus {
	const props = "--property=ActiveState,SubState,UnitFileState,MainPID,MemoryCurrent,Description"
	scope := "user"
	args := []string{"--user", "show", unit, props}
	if system {
		scope = "system"
		args = []string{"show", unit, props}
	}
	out, _, err := s.runBounded(ctx, 5*time.Second, "systemctl", nil, args...)
	if err != nil && strings.TrimSpace(out) == "" {
		return UnitStatus{Unit: unit, Scope: scope, ActiveState: "unknown"}
	}
	return parseSystemctlShow(out, unit, scope)
}

func (s *Service) sshNodeTarget(n NodeSpec) ([]string, int, string) {
	if alias := strings.TrimSpace(n.Access.SSHAlias); alias != "" {
		return []string{alias}, n.Access.SSHPort, ""
	}
	return nodeCandidates(n), n.Access.SSHPort, n.Access.SSHUser
}

// runNodeSSH executes a remote command over SSH without any extra probe or
// polling side effects. Callers are responsible for touch/guard enforcement.
func (s *Service) runNodeSSH(ctx context.Context, n NodeSpec, remoteCmd string, timeout time.Duration) (string, string, error) {
	targets, port, user := s.sshNodeTarget(n)
	if len(targets) == 0 {
		return "", "", fmt.Errorf("%w: node %s has no address", ErrInvalid, n.ID)
	}
	var lastErr error
	lastOut := ""
	for _, target := range targets {
		args := []string{
			"-o", "BatchMode=yes",
			"-o", fmt.Sprintf("ConnectTimeout=%d", s.sshTimeoutSeconds()),
			"-o", "StrictHostKeyChecking=accept-new",
		}
		if port > 0 && port != 22 {
			args = append(args, "-p", strconv.Itoa(port))
		}
		sshTarget := target
		if user != "" {
			sshTarget = user + "@" + target
		}
		args = append(args, sshTarget, remoteCmd)
		cctx, cancel := context.WithTimeout(ctx, timeout)
		out, errOut, err := s.store.run(cctx, "ssh", nil, args...)
		cancel()
		if err == nil {
			return out, target, nil
		}
		lastOut = errOut
		lastErr = err
	}
	if strings.TrimSpace(lastOut) != "" {
		return "", "", fmt.Errorf("%s", strings.TrimSpace(lastOut))
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("ssh failed")
	}
	return "", "", lastErr
}

func unitStateFromStatuses(units []UnitStatus) (state, enabled string) {
	if len(units) == 0 {
		return "unknown", "unknown"
	}
	enabled = units[0].Enabled
	if enabled == "" {
		enabled = "unknown"
	}
	anyActive := false
	anyFailed := false
	for _, u := range units {
		if u.ActiveState == "active" {
			anyActive = true
		}
		if u.ActiveState == "failed" {
			anyFailed = true
		}
	}
	if anyActive {
		return "active", enabled
	}
	if anyFailed {
		return "failed", enabled
	}
	return units[0].ActiveState, enabled
}

func stripUnitSuffix(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.TrimSuffix(n, ".service")
	return n
}

// matchProbeService finds the probe service check matching any of names.
func matchProbeService(checks []ProbeServiceCheck, names ...string) (ProbeServiceCheck, bool) {
	candidates := make([]string, 0, len(names))
	for _, n := range names {
		if c := stripUnitSuffix(n); c != "" {
			candidates = append(candidates, c)
		}
	}
	if len(candidates) == 0 {
		return ProbeServiceCheck{}, false
	}
	for _, sc := range checks {
		pn := stripUnitSuffix(sc.Name)
		for _, c := range candidates {
			if pn == c {
				return sc, true
			}
		}
	}
	for _, sc := range checks {
		pn := stripUnitSuffix(sc.Name)
		for _, c := range candidates {
			if len(c) >= 3 && len(pn) >= 3 && (strings.Contains(pn, c) || strings.Contains(c, pn)) {
				return sc, true
			}
		}
	}
	return ProbeServiceCheck{}, false
}

func procVmRSSKB(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					return kb
				}
			}
		}
	}
	return 0
}

// ListServices loads services.toml and collects live runtime status. Remote
// runtimes are derived strictly from cached telemetry to avoid SSH storms.
func (s *Service) ListServices(ctx context.Context) ([]ServiceLive, error) {
	file, err := s.store.LoadServices(ctx)
	if err != nil {
		return nil, err
	}
	nodes, _ := s.store.ListNodes(ctx)
	nodeByID := map[string]NodeSpec{}
	for _, n := range nodes {
		nodeByID[n.ID] = n
	}

	needPorts := false
	for _, svc := range file.Services {
		if len(svc.Ports) > 0 && (svc.NodeID == "" || svc.NodeID == "station") && svc.Runtime != "archived" {
			needPorts = true
		}
	}
	listening := map[int]bool{}
	if needPorts {
		ssOut, _, _ := s.runBounded(ctx, 5*time.Second, findSSBinary(), nil, "-tlnH")
		listening = parseListenPorts(ssOut)
	}

	nowMs := time.Now().UTC().UnixMilli()
	out := make([]ServiceLive, 0, len(file.Services))
	for _, svc := range file.Services {
		live := ServiceLive{
			Spec:      svc,
			ID:        svc.ID,
			Name:      svc.Name,
			NodeID:    svc.NodeID,
			Lifecycle: svc.Lifecycle,
			Runtime:   svc.Runtime,
			State:     "unknown",
			CheckedAt: nowMs,
		}

		switch svc.Runtime {
		case "systemd-user", "systemd-system":
			isSystem := svc.Runtime == "systemd-system"
			for _, u := range svc.Units {
				live.Units = append(live.Units, s.systemdUnitStatus(ctx, u, isSystem))
			}
			for _, t := range svc.Timers {
				live.Timers = append(live.Timers, s.systemdUnitStatus(ctx, t, isSystem))
			}
			all := live.Units
			if len(all) == 0 && isSystem {
				all = live.Timers
			}
			live.State, live.Enabled = unitStateFromStatuses(all)
			for _, u := range live.Units {
				live.MemoryMB += u.MemoryMB
			}
			live.MemoryMB = roundTo(live.MemoryMB, 1)
			live.RSSKB = int64(live.MemoryMB * 1024)
			if live.RSSKB == 0 && len(live.Units) > 0 {
				var rss int64
				for _, u := range live.Units {
					rss += procVmRSSKB(u.MainPID)
				}
				live.RSSKB = rss
				live.MemoryMB = roundTo(float64(rss)/1024.0, 1)
			}
			live.Controllable = len(all) > 0

		case "podman-compose":
			live.State = "deprecated"
			live.Enabled = "disabled"
			live.Controllable = false
			live.LastError = "podman runtime removed; migrate service to host-native runtime"

		case "process":
			pat := strings.TrimSpace(svc.ProcessMatch)
			matched := 0
			var rss int64
			if pat != "" {
				pgOut, _, _ := s.runBounded(ctx, 5*time.Second, "pgrep", nil, "-af", pat)
				for _, line := range strings.Split(pgOut, "\n") {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}
					fields := strings.Fields(line)
					if len(fields) == 0 {
						continue
					}
					pid, perr := strconv.Atoi(fields[0])
					if perr != nil {
						continue
					}
					matched++
					rss += procVmRSSKB(pid)
				}
			}
			if matched > 0 {
				live.State = "active"
			} else {
				live.State = "inactive"
			}
			live.Enabled = "manual"
			live.RSSKB = rss
			live.MemoryMB = roundTo(float64(rss)/1024.0, 1)
			live.Controllable = pat != ""

		case "remote-procd", "remote-busybox", "remote-systemd":
			live.Controllable = true
			if _, ok := nodeByID[svc.NodeID]; !ok {
				live.State = "unknown"
				live.LastError = "node spec not found"
				break
			}
			liveNode, ok := s.cachedLiveNode(svc.NodeID)
			if !ok {
				live.State = "unknown"
				live.LastError = "no cached telemetry for node " + svc.NodeID
				break
			}
			names := make([]string, 0, 2)
			if strings.TrimSpace(svc.ProcessMatch) != "" {
				names = append(names, svc.ProcessMatch)
			}
			if len(svc.Units) > 0 {
				names = append(names, svc.Units[0])
			}
			if len(names) == 0 {
				names = append(names, svc.ID)
			}
			unitName := names[0]
			scope := "remote"
			if svc.Runtime == "remote-systemd" {
				scope = "remote-system"
			}
			if sc, found := matchProbeService(liveNode.Services, names...); found {
				state := "inactive"
				if sc.Up {
					state = "active"
				}
				live.State = state
				live.Enabled = "remote"
				live.Units = append(live.Units, UnitStatus{Unit: unitName, Scope: scope, ActiveState: state, Enabled: "remote"})
			} else if liveNode.Status == "" || liveNode.Status == "pending" || (liveNode.Probe == nil && len(liveNode.Services) == 0 && liveNode.LastPollAt == 0) {
				live.State = "unknown"
				live.LastError = "no probe service data in cached telemetry"
			} else if !liveNode.Online {
				live.State = "offline"
				live.LastError = liveNode.LastError
				live.Units = append(live.Units, UnitStatus{Unit: unitName, Scope: scope, ActiveState: "offline", Enabled: "remote"})
			} else {
				live.State = "unknown"
				live.LastError = "service not present in probe services list"
			}

		case "remote-win-task":
			live.Controllable = true
			if _, ok := nodeByID[svc.NodeID]; !ok {
				live.State = "unknown"
				live.LastError = "node spec not found"
				break
			}
			task := ""
			if len(svc.Units) > 0 {
				task = svc.Units[0]
			} else {
				task = svc.ProcessMatch
			}
			liveNode, hasLive := s.cachedLiveNode(svc.NodeID)
			wdState := ""
			s.mu.RLock()
			if ws, ok := s.watchdog[svc.NodeID]; ok && ws != nil {
				wdState = ws.Status
			}
			s.mu.RUnlock()
			state := "unknown"
			switch {
			case hasLive && liveNode.Online:
				state = "active"
			case hasLive && (liveNode.PushStatus == "stale" || liveNode.Status == "push-stale" || liveNode.LastPollAt > 0):
				state = "inactive"
				live.LastError = liveNode.LastError
			case wdState == "healthy" || wdState == "recovery-triggered":
				state = "active"
			case hasLive && liveNode.Status == "pending":
				state = "unknown"
			case wdState != "":
				state = "inactive"
			}
			live.State = state
			live.Enabled = "task-scheduler"
			if task != "" {
				live.Units = append(live.Units, UnitStatus{Unit: task, Scope: "win-task", ActiveState: state, Enabled: "task-scheduler"})
			}

		case "archived":
			live.State = "archived"
			live.Enabled = "disabled"
			live.Controllable = false

		default:
			live.State = "unknown"
		}

		isLocalStation := (svc.NodeID == "" || svc.NodeID == "station") && svc.Runtime != "archived" && !strings.HasPrefix(svc.Runtime, "remote-")
		if isLocalStation {
			for _, p := range svc.Ports {
				live.PortChecks = append(live.PortChecks, PortCheck{Port: p, Listening: listening[p]})
			}
		}
		out = append(out, live)
	}
	return out, nil
}

func findService(file ServicesFile, id string) (ServiceSpec, bool) {
	for _, svc := range file.Services {
		if svc.ID == id {
			return svc, true
		}
	}
	return ServiceSpec{}, false
}

// GetServiceLogs returns recent log lines for one service.
func (s *Service) GetServiceLogs(ctx context.Context, id string, lines int) (string, error) {
	file, err := s.store.LoadServices(ctx)
	if err != nil {
		return "", err
	}
	svc, ok := findService(file, id)
	if !ok {
		return "", fmt.Errorf("%w: service %s", ErrNotFound, id)
	}
	if lines <= 0 {
		lines = 80
	}
	if lines < 10 {
		lines = 10
	}
	if lines > 500 {
		lines = 500
	}
	nStr := strconv.Itoa(lines)

	loadRemoteNode := func() (NodeSpec, error) {
		n, nerr := s.store.GetNode(ctx, svc.NodeID)
		if nerr != nil {
			return NodeSpec{}, nerr
		}
		if gerr := GuardNodeTouch(n); gerr != nil {
			return NodeSpec{}, gerr
		}
		return n, nil
	}

	formatRun := func(name, out, errOut string, cerr error) (string, error) {
		if strings.TrimSpace(out) != "" {
			return strings.TrimRight(out, "\n"), nil
		}
		if cerr != nil {
			detail := strings.TrimSpace(errOut)
			if detail == "" {
				detail = cerr.Error()
			}
			return "", fmt.Errorf("%s: %s", name, detail)
		}
		return "(no logs)", nil
	}

	switch svc.Runtime {
	case "systemd-user", "podman-compose":
		if len(svc.Units) > 0 {
			out, errOut, cerr := s.runBounded(ctx, 8*time.Second, "journalctl", nil, "--user", "-u", svc.Units[0], "-n", nStr, "--no-pager")
			return formatRun("journalctl", out, errOut, cerr)
		}
		if svc.Runtime == "podman-compose" && len(svc.Containers) > 0 {
			out, errOut, cerr := s.runBounded(ctx, 8*time.Second, "podman", nil, "logs", "--tail", nStr, svc.Containers[0])
			if cerr != nil && strings.TrimSpace(out) == "" {
				if strings.TrimSpace(errOut) != "" {
					return strings.TrimRight(errOut, "\n"), nil
				}
				return "", cerr
			}
			return strings.TrimRight(out, "\n"), nil
		}
		return "(no logs)", nil

	case "systemd-system":
		units := svc.Units
		if len(units) == 0 {
			units = svc.Timers
		}
		if len(units) == 0 {
			return "(no logs)", nil
		}
		out, errOut, cerr := s.runBounded(ctx, 8*time.Second, "journalctl", nil, "-u", units[0], "-n", nStr, "--no-pager")
		return formatRun("journalctl", out, errOut, cerr)

	case "process":
		path := "/srv/mek/logs/" + id + ".log"
		data, rerr := readFileTail(path, lines)
		if rerr != nil {
			if os.IsNotExist(rerr) {
				return "(log file not found: " + path + ")", nil
			}
			return "", rerr
		}
		if strings.TrimSpace(data) == "" {
			return "(log file is empty)", nil
		}
		return data, nil

	case "remote-procd", "remote-busybox":
		n, nerr := loadRemoteNode()
		if nerr != nil {
			return "", nerr
		}
		remoteCmd := fmt.Sprintf("logread -l %s 2>/dev/null", nStr)
		if pat := strings.TrimSpace(svc.ProcessMatch); pat != "" {
			remoteCmd += fmt.Sprintf(" | grep -F -- %s | tail -n %s", shellQuote(pat), nStr)
		}
		remoteCmd += " || true"
		out, errOut, rerr := s.runNodeSSH(ctx, n, remoteCmd, 8*time.Second)
		if rerr != nil {
			return "", rerr
		}
		if strings.TrimSpace(out) == "" {
			_ = errOut
			return "(no logs)", nil
		}
		return strings.TrimRight(out, "\n"), nil

	case "remote-systemd":
		n, nerr := loadRemoteNode()
		if nerr != nil {
			return "", nerr
		}
		units := svc.Units
		if len(units) == 0 {
			units = svc.Timers
		}
		unit := ""
		if len(units) > 0 {
			unit = units[0]
		}
		remoteCmd := fmt.Sprintf("journalctl -u %s -n %s --no-pager 2>/dev/null || true", shellQuote(unit), nStr)
		out, _, rerr := s.runNodeSSH(ctx, n, remoteCmd, 8*time.Second)
		if rerr != nil {
			return "", rerr
		}
		if strings.TrimSpace(out) == "" {
			return "(no logs)", nil
		}
		return strings.TrimRight(out, "\n"), nil

	case "remote-win-task":
		n, nerr := loadRemoteNode()
		if nerr != nil {
			return "", nerr
		}
		task := svc.ProcessMatch
		if len(svc.Units) > 0 {
			task = svc.Units[0]
		}
		remoteCmd := fmt.Sprintf(`powershell -NoProfile -Command "Get-ScheduledTaskInfo -TaskName %s | Format-List"`, shellQuote(task))
		out, _, rerr := s.runNodeSSH(ctx, n, remoteCmd, 10*time.Second)
		if rerr != nil {
			return "", rerr
		}
		if strings.TrimSpace(out) == "" {
			return "(no logs)", nil
		}
		return strings.TrimRight(out, "\n"), nil

	case "archived":
		return "(archived service: no live logs)", nil

	default:
		return "(service has no available logs)", nil
	}
}

func readFileTail(path string, lines int) (string, error) {
	data, err := readFileString(path)
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.TrimRight(data, "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n") + "\n", nil
}

// ControlService performs a guarded start/stop/restart and records an audit event.
func (s *Service) ControlService(ctx context.Context, actor, id, action string, confirm bool) (map[string]any, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	if strings.TrimSpace(actor) == "" {
		actor = "keeper"
	}

	file, err := s.store.LoadServices(ctx)
	if err != nil {
		s.store.RecordAudit(actor, "service."+action, id, false, err.Error())
		return nil, err
	}
	svc, ok := findService(file, id)
	if !ok {
		ferr := fmt.Errorf("%w: service %s", ErrNotFound, id)
		s.store.RecordAudit(actor, "service."+action, id, false, ferr.Error())
		return nil, ferr
	}
	var node *NodeSpec
	if svc.NodeID != "" && svc.NodeID != "station" {
		if n, nerr := s.store.GetNode(ctx, svc.NodeID); nerr == nil {
			node = &n
		}
	}
	if gerr := GuardServiceActionForNode(svc, node, action, confirm); gerr != nil {
		s.store.RecordAudit(actor, "service."+action, id, false, gerr.Error())
		s.publishServiceEvent(id, svc.NodeID, action, false, gerr.Error())
		return nil, gerr
	}
	if node != nil && node.ID != "station" && node.Management != "local" {
		if gerr := GuardNodeTouch(*node); gerr != nil {
			// Managed Windows task is the sole remote exception.
			if !(svc.Runtime == "remote-win-task" && node.Management == "managed") {
				s.store.RecordAudit(actor, "service."+action, id, false, gerr.Error())
				s.publishServiceEvent(id, svc.NodeID, action, false, gerr.Error())
				return nil, gerr
			}
		}
	}
	if svc.Runtime == "archived" {
		gerr := fmt.Errorf("%w: service %s is archived and cannot be controlled", ErrInvalid, id)
		s.store.RecordAudit(actor, "service."+action, id, false, gerr.Error())
		return nil, gerr
	}

	logs := make([]string, 0)
	record := func(line string) {
		if strings.TrimSpace(line) != "" {
			logs = append(logs, strings.TrimSpace(line))
		}
	}
	runStep := func(timeout time.Duration, name string, args ...string) error {
		out, errOut, cerr := s.runBounded(ctx, timeout, name, nil, args...)
		if cerr != nil {
			detail := strings.TrimSpace(errOut)
			if detail == "" {
				detail = cerr.Error()
			}
			record(name + ": " + detail)
			return fmt.Errorf("%s failed: %s", name, detail)
		}
		if strings.TrimSpace(out) != "" {
			record(out)
		} else {
			record(name + " ok")
		}
		return nil
	}

	var ctrlErr error
	switch svc.Runtime {
	case "systemd-user":
		if len(svc.Units) == 0 {
			ctrlErr = fmt.Errorf("%w: service %s has no systemd units", ErrInvalid, id)
			break
		}
		if id == "keeper" && action == "restart" {
			for _, u := range svc.Units {
				// Schedule via systemd transient timer so the HTTP response returns first.
				if err := runStep(10*time.Second, "systemd-run", "--user", "--on-active=1s", "systemctl", "--user", "restart", u); err != nil {
					// Fallback: asynchronous shell restarter.
					cmd := fmt.Sprintf("sleep 1 && systemctl --user restart %s", shellQuote(u))
					if err2 := runStep(5*time.Second, "sh", "-c", "nohup sh -c "+shellQuote(cmd)+" >/dev/null 2>&1 &"); err2 != nil {
						ctrlErr = err2
						break
					}
					ctrlErr = nil
				}
			}
			break
		}
		args := append([]string{"--user", action}, svc.Units...)
		ctrlErr = runStep(30*time.Second, "systemctl", args...)

	case "systemd-system":
		units := svc.Units
		if len(units) == 0 {
			units = svc.Timers
		}
		if len(units) == 0 {
			ctrlErr = fmt.Errorf("%w: service %s has no systemd units", ErrInvalid, id)
			break
		}
		args := append([]string{"-n", "systemctl", action}, units...)
		ctrlErr = runStep(30*time.Second, "sudo", args...)

	case "podman-compose":
		if len(svc.Units) == 0 {
			ctrlErr = fmt.Errorf("%w: service %s has no systemd units", ErrInvalid, id)
			break
		}
		args := append([]string{"--user", action}, svc.Units...)
		ctrlErr = runStep(30*time.Second, "systemctl", args...)

	case "process":
		pat := strings.TrimSpace(svc.ProcessMatch)
		if pat == "" {
			ctrlErr = fmt.Errorf("%w: process service %s missing process_match", ErrInvalid, id)
			break
		}
		if action == "stop" || action == "restart" {
			out, errOut, cerr := s.runBounded(ctx, 10*time.Second, "pkill", nil, "-f", pat)
			if cerr != nil {
				record("pkill -f " + pat + " (no match or exited)")
			} else if strings.TrimSpace(out) != "" {
				record(out)
			} else {
				record("pkill -f " + pat + " ok")
			}
			_ = errOut
			if action == "stop" {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if action == "start" || action == "restart" {
			if strings.TrimSpace(svc.StartCmd) == "" {
				ctrlErr = fmt.Errorf("%w: process service %s missing start_cmd", ErrInvalid, id)
				break
			}
			ctrlErr = runStep(15*time.Second, "sh", "-c", svc.StartCmd)
		}

	case "remote-procd", "remote-busybox", "remote-systemd", "remote-win-task":
		if node == nil {
			ctrlErr = fmt.Errorf("%w: node spec not found for service %s", ErrInvalid, id)
			break
		}
		remoteCmd := buildRemoteControlCommand(svc, action)
		out, _, rerr := s.runNodeSSH(ctx, *node, remoteCmd, 20*time.Second)
		if rerr != nil {
			ctrlErr = rerr
			break
		}
		if strings.TrimSpace(out) != "" {
			record(out)
		}
		record("remote " + action + " issued")

	default:
		ctrlErr = fmt.Errorf("%w: service %s runtime %q cannot be controlled", ErrInvalid, id, svc.Runtime)
	}

	if ctrlErr != nil {
		s.store.RecordAudit(actor, "service."+action, id, false, ctrlErr.Error())
		s.publishServiceEvent(id, svc.NodeID, action, false, ctrlErr.Error())
		return nil, ctrlErr
	}
	output := strings.Join(logs, "\n")
	s.store.RecordAudit(actor, "service."+action, id, true, "runtime="+svc.Runtime+" action="+action)
	s.publishServiceEvent(id, svc.NodeID, action, true, "")
	return map[string]any{
		"ok":         true,
		"service_id": id,
		"action":     action,
		"runtime":    svc.Runtime,
		"node_id":    svc.NodeID,
		"output":     output,
		"logs":       logs,
	}, nil
}

func buildRemoteControlCommand(svc ServiceSpec, action string) string {
	taskOrUnit := ""
	if len(svc.Units) > 0 {
		taskOrUnit = svc.Units[0]
	}
	switch svc.Runtime {
	case "remote-procd", "remote-busybox":
		unit := taskOrUnit
		if svc.ProcessMatch != "" && svc.Runtime == "remote-busybox" {
			unit = svc.ProcessMatch
		}
		if unit == "" {
			unit = svc.ID
		}
		return fmt.Sprintf("/etc/init.d/%s %s", unit, action)
	case "remote-systemd":
		unit := taskOrUnit
		if unit == "" {
			unit = svc.ID
		}
		return fmt.Sprintf("systemctl %s %s", action, shellQuote(unit))
	case "remote-win-task":
		task := taskOrUnit
		if task == "" {
			task = svc.ProcessMatch
		}
		switch action {
		case "start":
			return fmt.Sprintf(`powershell -NoProfile -Command "Start-ScheduledTask -TaskName %s"`, shellQuote(task))
		case "stop":
			return fmt.Sprintf(`powershell -NoProfile -Command "Stop-ScheduledTask -TaskName %s"`, shellQuote(task))
		default:
			return fmt.Sprintf(`powershell -NoProfile -Command "Stop-ScheduledTask -TaskName %s -ErrorAction SilentlyContinue; Start-ScheduledTask -TaskName %s"`, shellQuote(task), shellQuote(task))
		}
	}
	return "true"
}

func (s *Service) publishServiceEvent(id, nodeID, action string, ok bool, detail string) {
	if s.bus == nil {
		return
	}
	s.bus.Publish("fleet.service", map[string]any{
		"service_id": id,
		"node_id":    nodeID,
		"action":     action,
		"ok":         ok,
		"detail":     detail,
		"ts":         time.Now().UTC().UnixMilli(),
	})
}
