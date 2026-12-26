package fleet

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServicesUnitFileStateAndLocalOnlyPortChecks(t *testing.T) {
	svc, _, _, _ := newTestFleet(t)
	ctx := context.Background()

	// Add a remote node service with a port colliding with a local listening port (8780).
	falseVal := false
	_ = svc.Store().SaveServices(ctx, ServicesFile{
		Schema: "mek-services/v2",
		Services: []ServiceSpec{
			{ID: "keeper", Name: "Keeper", NodeID: "station", Runtime: "systemd-user", Units: []string{"mek-everyday-keeper.service"}, Ports: []int{8780}, AllowStop: &falseVal},
			{ID: "nas-smbd", Name: "NAS SMB", NodeID: "nas-hi3798", Runtime: "remote-systemd", Units: []string{"smbd.service"}, Ports: []int{8780}},
		},
	})

	var sawUnitFileStateProp bool
	var sawSS bool
	svc.SetRunner(fakeRunnerFunc(func(_ context.Context, name string, _ []byte, args ...string) (string, string, error) {
		switch {
		case strings.HasSuffix(name, "/ss") || name == "ss":
			sawSS = true
			return "LISTEN 0 4096 *:8780 *:*\n", "", nil
		case name == "systemctl":
			for _, a := range args {
				if strings.Contains(a, "UnitFileState") {
					sawUnitFileStateProp = true
				}
			}
			return "ActiveState=active\nSubState=running\nUnitFileState=enabled\nMainPID=1234\nMemoryCurrent=104857600\n", "", nil
		default:
			return "", "", nil
		}
	}))

	list, err := svc.ListServices(ctx)
	if err != nil {
		t.Fatalf("ListServices: %v", err)
	}
	if !sawUnitFileStateProp || !sawSS {
		t.Fatalf("expected UnitFileState prop (%v) and ss call (%v)", sawUnitFileStateProp, sawSS)
	}
	for _, item := range list {
		switch item.ID {
		case "keeper":
			if item.Enabled != "enabled" {
				t.Fatalf("keeper enabled=%q, want enabled", item.Enabled)
			}
			if len(item.PortChecks) != 1 || !item.PortChecks[0].Listening {
				t.Fatalf("keeper port_checks=%+v, want 8780 listening", item.PortChecks)
			}
		case "nas-smbd":
			if len(item.PortChecks) != 0 {
				t.Fatalf("remote service nas-smbd must not inherit local ss port_checks, got %+v", item.PortChecks)
			}
		}
	}
}

func TestRunHygieneHostNativeNoPodman(t *testing.T) {
	svc, _, _, _ := newTestFleet(t)

	var calledPodman bool
	svc.SetRunner(fakeRunnerFunc(func(_ context.Context, name string, _ []byte, args ...string) (string, string, error) {
		if name == "podman" {
			calledPodman = true
			return "", "podman not found", os.ErrNotExist
		}
		if name == "du" {
			return "1024\t/tmp\n", "", nil
		}
		return "", "", nil
	}))

	res, err := svc.RunHygiene(context.Background(), "test", true)
	if err != nil {
		t.Fatalf("RunHygiene: %v", err)
	}
	if calledPodman {
		t.Fatalf("RunHygiene must not invoke podman")
	}
	if !res.OK || len(res.Actions) != 4 {
		t.Fatalf("unexpected hygiene result: %+v", res)
	}
}

func TestGitAutoCommitResolvesParentMonorepoAndPathspec(t *testing.T) {
	root := t.TempDir()
	infra := filepath.Join(root, "infra")
	realFleet := filepath.Join(infra, "fleet")
	linkFleet := filepath.Join(root, "fleet")
	_ = os.MkdirAll(filepath.Join(infra, ".git"), 0o755)
	_ = os.MkdirAll(realFleet, 0o755)
	if err := os.Symlink(realFleet, linkFleet); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	var cmds []string
	st := NewStore(Config{FleetDir: linkFleet})
	st.SetRunner(fakeRunnerFunc(func(_ context.Context, name string, _ []byte, args ...string) (string, string, error) {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		return "", "", nil
	}))
	st.gitAutoCommit("update fleet")
	if len(cmds) != 2 {
		t.Fatalf("expected add+commit, got %v", cmds)
	}
	if !strings.Contains(cmds[0], "-C "+infra+" add -A -- fleet") {
		t.Fatalf("expected scoped git add, got %q", cmds[0])
	}
	if !strings.Contains(cmds[1], "-C "+infra+" commit -m update fleet -- fleet") {
		t.Fatalf("expected scoped git commit, got %q", cmds[1])
	}
}

func TestCreateLocalTarGzFollowsTopLevelSymlinkDir(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real-infra")
	linkDir := filepath.Join(root, "link-infra")
	_ = os.MkdirAll(realDir, 0o755)
	_ = os.WriteFile(filepath.Join(realDir, "domains.toml"), []byte("tld = 'mek'\n"), 0o644)
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	archive := filepath.Join(root, "out.tar.gz")
	n, err := createLocalTarGz(archive, []string{linkDir}, nil)
	if err != nil || n != 1 {
		t.Fatalf("createLocalTarGz n=%d err=%v, want 1/nil", n, err)
	}

	f, _ := os.Open(archive)
	defer f.Close()
	gz, _ := gzip.NewReader(f)
	defer gz.Close()
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read: %v", err)
		}
		names = append(names, hdr.Name)
	}
	if len(names) != 1 || !strings.HasSuffix(names[0], "link-infra/domains.toml") {
		t.Fatalf("unexpected archive entries: %v", names)
	}
}

type fakeRunnerFunc func(ctx context.Context, name string, stdin []byte, args ...string) (string, string, error)

func (f fakeRunnerFunc) Run(ctx context.Context, name string, stdin []byte, args ...string) (string, string, error) {
	return f(ctx, name, stdin, args...)
}
