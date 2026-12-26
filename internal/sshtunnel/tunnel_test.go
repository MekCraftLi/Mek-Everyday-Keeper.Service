package sshtunnel

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuildArgsSelectsFirstKeyDir(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir2, "id_ed25519"), []byte("dummy"), 0o600)
	_ = os.WriteFile(filepath.Join(dir2, "known_hosts"), []byte("dummy"), 0o600)

	args := BuildArgs(Options{KeyDirs: []string{dir1, dir2}}, 12345, "mek-host", "192.168.2.5", 6444, 0)
	if !slices.Contains(args, filepath.Join(dir2, "id_ed25519")) {
		t.Fatalf("expected key path from dir2 in args: %v", args)
	}
	if !slices.Contains(args, "UserKnownHostsFile="+filepath.Join(dir2, "known_hosts")) {
		t.Fatalf("expected known_hosts from dir2 in args: %v", args)
	}
	if !slices.Contains(args, "ConnectTimeout=8") {
		t.Fatalf("expected default ConnectTimeout=8: %v", args)
	}
	if !slices.Contains(args, "127.0.0.1:12345:192.168.2.5:6444") {
		t.Fatalf("expected forward spec: %v", args)
	}
}

func TestEnsureReusesFailureAndClose(t *testing.T) {
	tun := New(Options{SSHBinary: "/bin/false"})
	defer tun.Close()
	_, _, err := tun.Ensure("host", "127.0.0.1", 80, 2)
	if err == nil || !strings.Contains(err.Error(), "ssh tunnel (host) failed") {
		t.Fatalf("expected failure message, got %v", err)
	}
	target, _, _, alive := tun.LastTarget()
	if alive || target != "" {
		t.Fatalf("expected dead empty tunnel after failure, got target=%q alive=%v", target, alive)
	}
}
