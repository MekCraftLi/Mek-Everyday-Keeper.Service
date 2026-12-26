package fleet

import (
	"context"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// WatchdogState is the runtime state of one node watchdog.
type WatchdogState struct {
	NodeID         string `json:"node_id"`
	DeviceID       string `json:"device_id"`
	TaskName       string `json:"task_name"`
	Enabled        bool   `json:"enabled"`
	Healthy        bool   `json:"healthy"`
	StaleSeconds   int    `json:"stale_seconds"`
	LastSeenAt     int64  `json:"last_seen_at,omitempty"`
	LastCheckAt    int64  `json:"last_check_at,omitempty"`
	LastRecoveryAt int64  `json:"last_recovery_at,omitempty"`
	NextRecoveryAt int64  `json:"next_recovery_at,omitempty"`
	Failures       int    `json:"failures,omitempty"`
	Attempts       int    `json:"attempts,omitempty"`
	Reachable      bool   `json:"reachable"`
	ActiveIP       string `json:"active_ip,omitempty"`
	Status         string `json:"status"`
	LastError      string `json:"last_error,omitempty"`
}

// BuildWinTaskRecoveryPS returns a PowerShell script that restarts the named
// Windows Task Scheduler task after stale telemetry is detected.
func BuildWinTaskRecoveryPS(taskName string, staleSec int) string {
	safe := strings.ReplaceAll(strings.TrimSpace(taskName), "'", "''")
	if safe == "" {
		safe = "Mek-Everyday-Keeper-Agent"
	}
	if staleSec <= 0 {
		staleSec = 300
	}
	return strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		fmt.Sprintf("$taskName = '%s'", safe),
		fmt.Sprintf("$staleSec = %d", staleSec),
		`Write-Output ("[mek-watchdog] telemetry stale > {0}s; recovering scheduled task: {1}" -f $staleSec, $taskName)`,
		"$task = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue",
		"if (-not $task) {",
		`    Write-Output ("[mek-watchdog] scheduled task not found: {0}" -f $taskName)`,
		"    exit 2",
		"}",
		"Stop-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue",
		"Start-Sleep -Seconds 2",
		"Start-ScheduledTask -TaskName $taskName",
		"Start-Sleep -Seconds 2",
		"$info = Get-ScheduledTaskInfo -TaskName $taskName",
		`Write-Output ("[mek-watchdog] task restarted: {0} lastRun={1} lastResult={2}" -f $taskName, $info.LastRunTime, $info.LastTaskResult)`,
	}, "\n")
}

func encodePowerShell(script string) string {
	runes := utf16.Encode([]rune(script))
	raw := make([]byte, 0, len(runes)*2)
	for _, r := range runes {
		raw = append(raw, byte(r), byte(r>>8))
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func (s *Service) watchdogSSHArgs(n NodeSpec, ip, remoteCmd string) []string {
	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", s.sshTimeoutSeconds()),
		"-o", "StrictHostKeyChecking=accept-new",
	}
	if n.Access.SSHPort > 0 && n.Access.SSHPort != 22 {
		args = append(args, "-p", fmt.Sprintf("%d", n.Access.SSHPort))
	}
	target := ""
	if alias := strings.TrimSpace(n.Access.SSHAlias); alias != "" {
		target = alias
	} else if n.Access.SSHUser != "" {
		target = n.Access.SSHUser + "@" + ip
	} else {
		target = ip
	}
	args = append(args, target, remoteCmd)
	return args
}

func (s *Service) pingCandidate(ctx context.Context, ip string) bool {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, _, err := s.store.run(cctx, "ping", nil, "-c", "1", "-W", "1", ip)
	return err == nil
}

func (s *Service) probeReachable(ctx context.Context, n NodeSpec) (bool, string) {
	for _, ip := range nodeCandidates(n) {
		if s.pingCandidate(ctx, ip) {
			return true, ip
		}
	}
	return false, ""
}

func (s *Service) latestKeeperActivity(ctx context.Context, deviceID string) int64 {
	if s.db == nil {
		return 0
	}
	var latest int64
	if devices, err := s.db.ListDevices(ctx); err == nil {
		for _, d := range devices {
			if d.ID == deviceID && d.LastSeenAt > latest {
				latest = d.LastSeenAt
			}
		}
	}
	if signals, err := s.db.QueryDeviceLiveSignals(ctx, []string{deviceID}); err == nil {
		if sig, ok := signals[deviceID]; ok {
			if sig.LastMetricAt > latest {
				latest = sig.LastMetricAt
			}
			if sig.LastEventAt > latest {
				latest = sig.LastEventAt
			}
		}
	}
	return latest
}

func (s *Service) setWatchdogState(st WatchdogState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watchdog == nil {
		s.watchdog = map[string]*WatchdogState{}
	}
	cp := st
	s.watchdog[st.NodeID] = &cp
}

func (s *Service) getWatchdogState(nodeID string) WatchdogState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if st, ok := s.watchdog[nodeID]; ok && st != nil {
		return *st
	}
	return WatchdogState{NodeID: nodeID}
}

// CheckWatchdogs scans watchdog-enabled nodes, updates freshness state and
// triggers Task Scheduler recovery over SSH when stale but reachable.
func (s *Service) CheckWatchdogs(ctx context.Context) []WatchdogState {
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return s.WatchdogStatus()
	}
	now := time.Now().UTC().UnixMilli()
	for _, n := range nodes {
		if n.Watchdog == nil || !n.Watchdog.Enabled {
			continue
		}
		wd := n.Watchdog
		devID := strings.TrimSpace(wd.KeeperDeviceID)
		if devID == "" {
			devID = strings.TrimSpace(n.Access.KeeperDeviceID)
		}
		if devID == "" {
			devID = n.ID
		}
		taskName := strings.TrimSpace(wd.TaskName)
		if taskName == "" {
			taskName = "Mek-Everyday-Keeper-Agent"
		}
		staleSec := wd.StaleSeconds
		if staleSec <= 0 {
			staleSec = 300
		}
		prev := s.getWatchdogState(n.ID)
		st := WatchdogState{
			NodeID:         n.ID,
			DeviceID:       devID,
			TaskName:       taskName,
			Enabled:        true,
			StaleSeconds:   staleSec,
			LastCheckAt:    now,
			Attempts:       prev.Attempts,
			Failures:       prev.Failures,
			LastRecoveryAt: prev.LastRecoveryAt,
			NextRecoveryAt: prev.NextRecoveryAt,
		}
		lastSeen := s.latestKeeperActivity(ctx, devID)
		st.LastSeenAt = lastSeen
		ageMs := now - lastSeen
		if lastSeen > 0 && ageMs <= int64(staleSec)*1000 {
			st.Healthy = true
			st.Status = "healthy"
			st.Failures = 0
			st.NextRecoveryAt = 0
			reachable, ip := s.probeReachable(ctx, n)
			st.Reachable = reachable
			st.ActiveIP = ip
			s.setWatchdogState(st)
			continue
		}

		// Stale telemetry: ping management IPs before attempting recovery.
		st.Healthy = false
		reachable, ip := s.probeReachable(ctx, n)
		st.Reachable = reachable
		st.ActiveIP = ip
		if !reachable {
			st.Status = "stale-unreachable"
			st.LastError = "telemetry stale and host unreachable"
			s.setWatchdogState(st)
			continue
		}
		if now < prev.NextRecoveryAt {
			st.Status = "stale-backoff"
			st.LastError = fmt.Sprintf("backoff until %d", prev.NextRecoveryAt)
			s.setWatchdogState(st)
			continue
		}

		st.Attempts = prev.Attempts + 1
		script := BuildWinTaskRecoveryPS(taskName, staleSec)
		encoded := encodePowerShell(script)
		remoteCmd := "powershell -NoProfile -ExecutionPolicy Bypass -EncodedCommand " + encoded
		args := s.watchdogSSHArgs(n, ip, remoteCmd)
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		out, errOut, rerr := s.store.run(cctx, "ssh", nil, args...)
		cancel()
		st.LastRecoveryAt = now
		if rerr != nil {
			st.Status = "recovery-failed"
			detail := strings.TrimSpace(errOut)
			if detail == "" {
				detail = rerr.Error()
			}
			st.LastError = detail
			st.Failures = prev.Failures + 1
		} else {
			st.Status = "recovery-triggered"
			st.LastError = ""
			st.Failures = 0
			if strings.TrimSpace(out) != "" {
				st.LastError = ""
			}
			if s.bus != nil {
				s.bus.Publish("fleet.watchdog", map[string]any{
					"node_id":     n.ID,
					"device_id":   devID,
					"task_name":   taskName,
					"stale_sec":   staleSec,
					"recovery_at": now,
					"output":      strings.TrimSpace(out),
				})
			}
		}
		// Exponential backoff capped by backoff_max_seconds.
		base := wd.BackoffInitialSeconds
		if base <= 0 {
			base = 60
		}
		maxBackoff := wd.BackoffMaxSeconds
		if maxBackoff <= 0 {
			maxBackoff = 1800
		}
		delay := base
		for i := 1; i < st.Attempts && delay < maxBackoff; i++ {
			delay *= 2
		}
		if delay > maxBackoff {
			delay = maxBackoff
		}
		st.NextRecoveryAt = now + int64(delay)*1000
		s.setWatchdogState(st)
	}
	return s.WatchdogStatus()
}

// WatchdogStatus returns a sorted snapshot of all watchdog states.
func (s *Service) WatchdogStatus() []WatchdogState {
	s.mu.RLock()
	out := make([]WatchdogState, 0, len(s.watchdog))
	for _, st := range s.watchdog {
		if st != nil {
			out = append(out, *st)
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out
}
