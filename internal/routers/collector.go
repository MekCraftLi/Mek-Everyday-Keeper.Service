package routers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// NetDevCounters holds cumulative RX and TX byte counters for a network interface.
type NetDevCounters struct {
	RxBytes uint64
	TxBytes uint64
}

// ProbeOutput represents one parsed `/proc` + `df` snapshot from an OpenWrt/Linux router.
type ProbeOutput struct {
	HasCPU       bool
	CPUTotal     uint64
	CPUIdle      uint64
	HasMem       bool
	MemTotalKB   uint64
	MemUsedKB    uint64
	HasLoad      bool
	Load1        float64
	Load5        float64
	Load15       float64
	HasUptime    bool
	UptimeSec    float64
	HasTemp      bool
	TempC        float64
	HasConntrack bool
	Conntrack    int64
	HasDisk      bool
	DiskTotalKB  uint64
	DiskUsedKB   uint64
	DiskPct      float64
	NetDevs      map[string]NetDevCounters
}

// BuildProbeCommand returns a read-only BusyBox-compatible shell command collecting system stats.
func BuildProbeCommand(diskMount string) string {
	mount := strings.TrimSpace(diskMount)
	if mount == "" {
		mount = "/"
	}
	// Quote mount safely for POSIX sh.
	quotedMount := "'" + strings.ReplaceAll(mount, "'", "'\\''") + "'"
	return strings.Join([]string{
		`awk '/^cpu /{print "STAT",$2,$3,$4,$5,$6,$7,$8,$9}' /proc/stat`,
		`awk '/^(MemTotal|MemFree|MemAvailable|Buffers|Cached):/{gsub(/ kB/,"");print "MEM",$1,$2}' /proc/meminfo`,
		`awk '{print "LOAD",$1,$2,$3,$4}' /proc/loadavg`,
		`awk '{print "UP",$1}' /proc/uptime`,
		`cat /sys/class/thermal/thermal_zone0/temp 2>/dev/null | awk '{print "TEMP",$1}'`,
		`cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null | awk '{print "CONN",$1}'`,
		fmt.Sprintf(`df -k %s 2>/dev/null | awk 'NR==2{print "DF",$2,$3,$5}'`, quotedMount),
		`awk 'NR>2{gsub(/:/," "); if($1!="") print "NET",$1,$2,$10}' /proc/net/dev`,
	}, "; ")
}

// ParseProbeOutput parses lines emitted by BuildProbeCommand.
func ParseProbeOutput(raw string) (*ProbeOutput, error) {
	out := &ProbeOutput{
		NetDevs: make(map[string]NetDevCounters),
	}
	var memTotal, memFree, memAvail, memBuffers, memCached uint64
	var hasMemAvail bool

	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "STAT":
			if len(fields) < 5 {
				continue
			}
			var vals []uint64
			for _, f := range fields[1:] {
				v, err := strconv.ParseUint(f, 10, 64)
				if err != nil {
					vals = nil
					break
				}
				vals = append(vals, v)
			}
			if len(vals) >= 4 {
				var total uint64
				for _, v := range vals {
					total += v
				}
				idle := vals[3]
				if len(vals) >= 5 {
					idle += vals[4] // idle + iowait
				}
				out.CPUTotal = total
				out.CPUIdle = idle
				out.HasCPU = total > 0
			}

		case "MEM":
			if len(fields) < 3 {
				continue
			}
			v, err := strconv.ParseUint(fields[2], 10, 64)
			if err != nil {
				continue
			}
			switch strings.TrimSuffix(fields[1], ":") {
			case "MemTotal":
				memTotal = v
			case "MemFree":
				memFree = v
			case "MemAvailable":
				memAvail = v
				hasMemAvail = true
			case "Buffers":
				memBuffers = v
			case "Cached":
				memCached = v
			}

		case "LOAD":
			if len(fields) < 4 {
				continue
			}
			l1, err1 := strconv.ParseFloat(fields[1], 64)
			l5, err2 := strconv.ParseFloat(fields[2], 64)
			l15, err3 := strconv.ParseFloat(fields[3], 64)
			if err1 == nil && err2 == nil && err3 == nil {
				out.Load1 = l1
				out.Load5 = l5
				out.Load15 = l15
				out.HasLoad = true
			}

		case "UP":
			if up, err := strconv.ParseFloat(fields[1], 64); err == nil && up >= 0 {
				out.UptimeSec = up
				out.HasUptime = true
			}

		case "TEMP":
			if milli, err := strconv.ParseFloat(fields[1], 64); err == nil {
				if milli > 200 {
					out.TempC = milli / 1000.0
				} else {
					out.TempC = milli
				}
				out.HasTemp = true
			}

		case "CONN":
			if cnt, err := strconv.ParseInt(fields[1], 10, 64); err == nil && cnt >= 0 {
				out.Conntrack = cnt
				out.HasConntrack = true
			}

		case "DF":
			if len(fields) < 4 {
				continue
			}
			tot, err1 := strconv.ParseUint(fields[1], 10, 64)
			used, err2 := strconv.ParseUint(fields[2], 10, 64)
			pctStr := strings.TrimSuffix(fields[3], "%")
			pct, err3 := strconv.ParseFloat(pctStr, 64)
			if err1 == nil && err2 == nil && tot > 0 {
				out.DiskTotalKB = tot
				out.DiskUsedKB = used
				if err3 == nil {
					out.DiskPct = pct
				} else {
					out.DiskPct = float64(used) * 100.0 / float64(tot)
				}
				out.HasDisk = true
			}

		case "NET":
			if len(fields) < 4 {
				continue
			}
			rx, err1 := strconv.ParseUint(fields[2], 10, 64)
			tx, err2 := strconv.ParseUint(fields[3], 10, 64)
			if err1 == nil && err2 == nil {
				out.NetDevs[fields[1]] = NetDevCounters{RxBytes: rx, TxBytes: tx}
			}
		}
	}

	if memTotal > 0 {
		avail := memAvail
		if !hasMemAvail {
			avail = memFree + memBuffers + memCached
		}
		if avail > memTotal {
			avail = memTotal
		}
		out.MemTotalKB = memTotal
		out.MemUsedKB = memTotal - avail
		out.HasMem = true
	}

	if !out.HasCPU && !out.HasMem && !out.HasLoad {
		return nil, errors.New("probe output contained no valid system metrics")
	}
	return out, nil
}

// SSHProbe runs BuildProbeCommand on sshTarget using container or user SSH keys.
func SSHProbe(ctx context.Context, sshTarget, diskMount, dataDir string, timeoutSec int) (string, error) {
	if strings.TrimSpace(sshTarget) == "" {
		return "", errors.New("ssh_target is required")
	}
	if timeoutSec <= 0 {
		timeoutSec = 8
	}

	args := []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", timeoutSec),
		"-o", "StrictHostKeyChecking=accept-new",
	}

	if kh := resolveKnownHostsPath(dataDir); kh != "" {
		args = append(args, "-o", "UserKnownHostsFile="+kh)
	}
	if key := resolveSSHKeyPath(dataDir); key != "" {
		args = append(args, "-i", key)
	}

	args = append(args, sshTarget, BuildProbeCommand(diskMount))

	cmd := exec.CommandContext(ctx, "ssh", args...)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderrBuf.String())
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("ssh %s: %s", sshTarget, detail)
	}
	return stdoutBuf.String(), nil
}

func resolveSSHKeyPath(dataDir string) string {
	candidates := []string{
		filepath.Join(dataDir, "ssh", "id_ed25519"),
		"/data/routers/ssh/id_ed25519",
		"/data/energy/ssh/id_ed25519",
		"./data/energy/ssh/id_ed25519",
		"/data/camera/ssh/id_ed25519",
		"./data/camera/ssh/id_ed25519",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".ssh", "id_ed25519"))
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func resolveKnownHostsPath(dataDir string) string {
	if dataDir != "" {
		dir := filepath.Join(dataDir, "ssh")
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return filepath.Join(dir, "known_hosts")
		}
	}
	for _, p := range []string{"/data/energy/ssh/known_hosts", "./data/energy/ssh/known_hosts"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
