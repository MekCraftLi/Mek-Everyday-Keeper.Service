package sshtunnel

import (
	"bytes"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
)

// Options configures reusable SSH local port-forwarding tunnels.
type Options struct {
	// KeyDirs are checked in order for id_ed25519 and known_hosts.
	KeyDirs []string
	// SSHBinary defaults to "ssh".
	SSHBinary string
}

// PersistentTunnel maintains a single reusable SSH local port-forward process.
type PersistentTunnel struct {
	opts Options

	mu         sync.Mutex
	cmd        *exec.Cmd
	doneCh     chan struct{}
	target     string
	remoteIP   string
	remotePort int
	localPort  int
}

// New constructs a reusable SSH tunnel manager.
func New(opts Options) *PersistentTunnel {
	if strings.TrimSpace(opts.SSHBinary) == "" {
		opts.SSHBinary = "ssh"
	}
	return &PersistentTunnel{opts: opts}
}

// Close terminates any active SSH tunnel process and waits briefly for exit.
func (t *PersistentTunnel) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closeLocked()
}

func (t *PersistentTunnel) closeLocked() {
	if t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	if t.doneCh != nil {
		select {
		case <-t.doneCh:
		case <-time.After(2 * time.Second):
		}
	}
	t.cmd = nil
	t.doneCh = nil
	t.target = ""
	t.remoteIP = ""
	t.remotePort = 0
	t.localPort = 0
}

func (t *PersistentTunnel) isAliveLocked() bool {
	if t.cmd == nil || t.cmd.Process == nil || t.doneCh == nil {
		return false
	}
	select {
	case <-t.doneCh:
		return false
	default:
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(t.localPort)), 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// LastTarget reports the active or last established tunnel metadata and liveness.
func (t *PersistentTunnel) LastTarget() (target, ip string, port int, alive bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.target, t.remoteIP, t.remotePort, t.isAliveLocked()
}

// BuildArgs constructs ssh CLI flags for forwarding localPort to remoteIP:remotePort via target.
func BuildArgs(opts Options, localPort int, target, remoteIP string, remotePort, connectTimeoutSec int) []string {
	if connectTimeoutSec <= 0 {
		connectTimeoutSec = 8
	}
	forward := fmt.Sprintf("127.0.0.1:%d:%s:%d", localPort, remoteIP, remotePort)
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ExitOnForwardFailure=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", connectTimeoutSec),
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=2",
		"-o", "StrictHostKeyChecking=accept-new",
	}
	for _, dir := range opts.KeyDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		keyPath := dir + "/id_ed25519"
		knownPath := dir + "/known_hosts"
		hasKey := fileutil.Exists(keyPath)
		if hasKey {
			args = append(args, "-i", keyPath)
		}
		if fileutil.Exists(knownPath) {
			args = append(args, "-o", "UserKnownHostsFile="+knownPath)
		}
		if hasKey {
			break
		}
	}
	return append(args, "-N", "-L", forward, target)
}

// Ensure guarantees an active SSH tunnel to remoteIP:remotePort via target,
// returning the local loopback host and dynamically allocated port.
func (t *PersistentTunnel) Ensure(target, remoteIP string, remotePort, connectTimeoutSec int) (string, int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isAliveLocked() && t.target == target && t.remoteIP == remoteIP && t.remotePort == remotePort && t.localPort > 0 {
		return "127.0.0.1", t.localPort, nil
	}
	t.closeLocked()

	if connectTimeoutSec <= 0 {
		connectTimeoutSec = 8
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", 0, fmt.Errorf("alloc local tunnel port: %w", err)
	}
	localPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	sshBin := t.opts.SSHBinary
	if strings.TrimSpace(sshBin) == "" {
		sshBin = "ssh"
	}
	args := BuildArgs(t.opts, localPort, target, remoteIP, remotePort, connectTimeoutSec)
	cmd := exec.Command(sshBin, args...)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return "", 0, fmt.Errorf("start ssh tunnel: %w", err)
	}

	doneCh := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(doneCh)
	}()

	deadline := time.Now().Add(time.Duration(connectTimeoutSec+2) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-doneCh:
			detail := strings.TrimSpace(stderrBuf.String())
			if detail == "" {
				detail = "target host offline or connection refused"
			}
			return "", 0, fmt.Errorf("ssh tunnel (%s) failed: %s", target, detail)
		default:
		}
		if c, derr := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort)), 200*time.Millisecond); derr == nil {
			_ = c.Close()
			t.cmd = cmd
			t.doneCh = doneCh
			t.target = target
			t.remoteIP = remoteIP
			t.remotePort = remotePort
			t.localPort = localPort
			return "127.0.0.1", localPort, nil
		}
		time.Sleep(120 * time.Millisecond)
	}

	_ = cmd.Process.Kill()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
	}
	return "", 0, fmt.Errorf("ssh tunnel (%s) timed out waiting for local bind", target)
}
