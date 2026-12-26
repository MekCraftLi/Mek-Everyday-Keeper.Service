package lanprobe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
)

// DefaultDHCPRange is the router's LAN DHCP pool used for fallback discovery
// when a device's configured IP changes after a lease renewal.
const DefaultDHCPRange = "192.168.2.140-192.168.2.149"

const maxRangeSize = 64

// ExpandIPRange parses a comma-separated list of IPv4 addresses or ranges
// (e.g. "192.168.10.140-192.168.10.149" or "192.168.10.140-149").
// Empty input defaults to DefaultDHCPRange; "off", "none", or "disabled"
// disables probing and returns nil.
func ExpandIPRange(spec string) []string {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		trimmed = DefaultDHCPRange
	}
	switch strings.ToLower(trimmed) {
	case "off", "none", "disabled":
		return nil
	}

	var out []string
	seen := make(map[string]struct{})
	add := func(ip string) {
		if _, ok := seen[ip]; ok {
			return
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}

	for _, part := range strings.Split(trimmed, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "-") {
			if ip := net.ParseIP(part).To4(); ip != nil {
				add(ip.String())
			}
			continue
		}
		sides := strings.SplitN(part, "-", 2)
		startIP := net.ParseIP(strings.TrimSpace(sides[0])).To4()
		if startIP == nil {
			continue
		}
		endStr := strings.TrimSpace(sides[1])
		var endIP net.IP
		if n, err := strconv.Atoi(endStr); err == nil && n >= 0 && n <= 255 {
			endIP = net.IPv4(startIP[0], startIP[1], startIP[2], byte(n)).To4()
		} else {
			endIP = net.ParseIP(endStr).To4()
		}
		if endIP == nil {
			continue
		}
		if startIP[0] != endIP[0] || startIP[1] != endIP[1] || startIP[2] != endIP[2] {
			continue
		}
		startHost := int(startIP[3])
		endHost := int(endIP[3])
		if endHost < startHost {
			continue
		}
		if endHost-startHost+1 > maxRangeSize {
			endHost = startHost + maxRangeSize - 1
		}
		for h := startHost; h <= endHost; h++ {
			add(fmt.Sprintf("%d.%d.%d.%d", startIP[0], startIP[1], startIP[2], h))
		}
	}
	return out
}

// FilterRemaining returns items in all that do not appear in exclude.
func FilterRemaining(all, exclude []string) []string {
	skip := make(map[string]struct{}, len(exclude))
	for _, ip := range exclude {
		if s := strings.TrimSpace(ip); s != "" {
			skip[s] = struct{}{}
		}
	}
	var out []string
	for _, ip := range all {
		if _, ok := skip[ip]; !ok {
			out = append(out, ip)
		}
	}
	return out
}

// ProbeDirect dials all ips on port in parallel and returns those accepting TCP,
// preserving the input order.
func ProbeDirect(ctx context.Context, ips []string, port int, timeout time.Duration) []string {
	if len(ips) == 0 || port <= 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	open := make([]bool, len(ips))
	var wg sync.WaitGroup
	dialer := net.Dialer{Timeout: timeout}
	for i, ip := range ips {
		wg.Add(1)
		go func(idx int, addr string) {
			defer wg.Done()
			conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
			if err == nil {
				_ = conn.Close()
				open[idx] = true
			}
		}(i, ip)
	}
	wg.Wait()

	var found []string
	for i, ok := range open {
		if ok {
			found = append(found, ips[i])
		}
	}
	return found
}

// ProbeViaSSH opens a single multi-forward SSH session to target and probes
// all ips on port in parallel, returning those that accept TCP in input order.
func ProbeViaSSH(ctx context.Context, target string, ips []string, port int, connectTimeoutSec int, probeTimeout time.Duration) ([]string, error) {
	if len(ips) == 0 || port <= 0 {
		return nil, nil
	}
	if connectTimeoutSec <= 0 {
		connectTimeoutSec = 8
	}
	if probeTimeout <= 0 {
		probeTimeout = 1500 * time.Millisecond
	}

	localPorts := make([]int, len(ips))
	for i := range ips {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("alloc probe port: %w", err)
		}
		localPorts[i] = ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
	}

	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ExitOnForwardFailure=no",
		"-o", fmt.Sprintf("ConnectTimeout=%d", connectTimeoutSec),
		"-o", "StrictHostKeyChecking=accept-new",
	}
	for _, dir := range []string{"/data/energy/ssh", "./data/energy/ssh", "/data/camera/ssh", "./data/camera/ssh"} {
		if fileExists(dir + "/id_ed25519") {
			args = append(args, "-i", dir+"/id_ed25519")
			if fileExists(dir + "/known_hosts") {
				args = append(args, "-o", "UserKnownHostsFile="+dir+"/known_hosts")
			}
			break
		}
	}
	args = append(args, "-N")
	for i, ip := range ips {
		args = append(args, "-L", fmt.Sprintf("127.0.0.1:%d:%s:%d", localPorts[i], ip, port))
	}
	args = append(args, target)

	cmd := exec.CommandContext(ctx, "ssh", args...)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh probe: %w", err)
	}
	doneCh := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(doneCh)
	}()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-doneCh:
		case <-time.After(time.Second):
		}
	}()

	// Wait until ssh has bound the first local forwarding port.
	readyAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(localPorts[0]))
	deadline := time.Now().Add(time.Duration(connectTimeoutSec+2) * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		select {
		case <-doneCh:
			detail := strings.TrimSpace(stderrBuf.String())
			if detail == "" {
				detail = "ssh target unreachable"
			}
			return nil, errors.New(detail)
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		c, err := net.DialTimeout("tcp", readyAddr, 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			ready = true
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !ready {
		return nil, fmt.Errorf("ssh probe tunnel timeout (%s)", target)
	}

	open := make([]bool, len(ips))
	var wg sync.WaitGroup
	for i := range ips {
		wg.Add(1)
		go func(idx int, lp int) {
			defer wg.Done()
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(lp))
			conn, err := net.DialTimeout("tcp", addr, probeTimeout)
			if err != nil {
				return
			}
			defer conn.Close()
			// OpenSSH accepts the local socket before sshd completes the remote
			// connect; if remote connect fails, ssh closes the socket (EOF/reset).
			_ = conn.SetReadDeadline(time.Now().Add(probeTimeout))
			var buf [1]byte
			n, rerr := conn.Read(buf[:])
			if n > 0 {
				open[idx] = true
				return
			}
			if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
				open[idx] = true
				return
			}
			if rerr == nil || errors.Is(rerr, io.EOF) {
				return
			}
		}(i, localPorts[i])
	}
	wg.Wait()

	var found []string
	for i, ok := range open {
		if ok {
			found = append(found, ips[i])
		}
	}
	return found, nil
}

func fileExists(path string) bool {
	return fileutil.Exists(path)
}
