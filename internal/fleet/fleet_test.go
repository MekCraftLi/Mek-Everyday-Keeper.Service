package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/events"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

type recordedCall struct {
	Name string
	Args []string
}

type fakeRunner struct {
	mu      sync.Mutex
	calls   []recordedCall
	handler func(name string, stdin []byte, args ...string) (string, string, error)
}

func (f *fakeRunner) Run(_ context.Context, name string, stdin []byte, args ...string) (string, string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, recordedCall{Name: name, Args: append([]string(nil), args...)})
	h := f.handler
	f.mu.Unlock()
	if h != nil {
		return h(name, stdin, args...)
	}
	return "", "", nil
}

func (f *fakeRunner) Calls() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func newTestFleet(t *testing.T) (*Service, *fakeRunner, *sqlite.DB, string) {
	t.Helper()
	tmp := t.TempDir()
	fleetDir := filepath.Join(tmp, "fleet")
	if err := os.MkdirAll(filepath.Join(fleetDir, "nodes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fleetDir, "probe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fleetDir, "probe", "mek-probe.sh"), []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.Open(filepath.Join(tmp, "keeper.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	cfg := Config{
		FleetDir:          fleetDir,
		ManifestPath:      filepath.Join(tmp, "MANIFEST.md"),
		ContextJSONPath:   filepath.Join(tmp, "fleet-context.json"),
		DataDir:           filepath.Join(tmp, "data"),
		AuditLogPath:      filepath.Join(tmp, "audit.jsonl"),
		MekNetBin:         "/opt/mek-net/bin/mek-net",
		MekNetNoProxyPath: filepath.Join(tmp, "no-proxy.sh"),
		DisableBackground: true,
	}

	svc, err := NewService(cfg, db, events.NewBus())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	fr := &fakeRunner{}
	svc.SetRunner(fr)

	ctx := context.Background()
	nodes := []NodeSpec{
		{
			Schema: "mek-node/v1", ID: "station", Name: "Mek-Station", Hostname: "Mek-Station",
			Domain: "station.mek", Role: "hub", Tier: "hub", Management: "local", Touch: "full",
			Arch: "x86_64", OS: "Rocky Linux 10.2", InitSystem: "systemd",
			Access: NodeAccess{IP: "192.168.0.129", ProbeMode: "local", ProbePath: filepath.Join(fleetDir, "probe", "mek-probe.sh")},
			Paths:  NodePaths{MekRoot: "/srv/mek", EtcDir: "/srv/mek/fleet", BinDir: "/srv/mek/bin", DataDir: "/srv/mek/data", LogDir: "/srv/mek/logs"},
		},
		{
			Schema: "mek-node/v1", ID: "r0-openwrt8", Name: "OpenWrt8", Hostname: "OpenWrt",
			Domain: "r0.mek", Role: "router", Tier: "edge-tiny", Management: "managed", Touch: "config-and-probe",
			Arch: "aarch64_cortex-a53", OS: "OpenWrt", InitSystem: "procd",
			Access:       NodeAccess{IP: "192.168.0.1", SSHUser: "root", SSHPort: 22, ProbeMode: "ssh", ProbePath: "/etc/mek/mek-probe.sh"},
			Paths:        NodePaths{MekRoot: "/etc/mek", EtcDir: "/etc/mek", BinDir: "/etc/mek", LogDir: "/tmp/mek"},
			Constraints:  NodeConstraints{RAMTotalMB: 496, ForbidFlashLogging: true},
			Capabilities: NodeCapabilities{Services: []string{"fastp2p", "dnsmasq"}, WANIface: "eth2", LANIface: "br-lan", TunnelIface: "f2p-lan", DiskMount: "/overlay", DNSSyncMode: "openwrt-dnsmasq"},
		},
		{
			Schema: "mek-node/v1", ID: "r2-mr3000d", Name: "MR3000D", Hostname: "mr3000d",
			Domain: "r2.mek", Role: "router", Tier: "edge-tiny", Management: "managed", Touch: "config-and-probe",
			Arch: "armv7l", OS: "Custom Linux 5.10", InitSystem: "busybox-init",
			Access:       NodeAccess{IP: "192.168.2.1", SSHUser: "root", SSHPort: 22, ProbeMode: "ssh", ProbePath: "/data/bin/mek-probe"},
			Paths:        NodePaths{MekRoot: "/data/mek", EtcDir: "/data/mek/etc", BinDir: "/data/bin", LogDir: "/tmp/mek"},
			Constraints:  NodeConstraints{RAMTotalMB: 225, RAMServiceBudgetMB: 100, FlashRO: true, ForbidFlashLogging: true},
			Capabilities: NodeCapabilities{Services: []string{"fastp2p", "v6proxy", "dnsmasq"}, WANIface: "eth0.2", LANIface: "br0", TunnelIface: "f2p-lan", DiskMount: "/data", DNSSyncMode: "mr3000d-dnsmasq"},
		},
		{
			Schema: "mek-node/v1", ID: "lab3090", Name: "Lab 3090", Hostname: "lab529-3090-7",
			Domain: "lab3090.mek", Role: "compute", Tier: "external", Management: "passive", Touch: "never",
			Arch: "x86_64", OS: "Ubuntu 22.04", InitSystem: "systemd",
			Access: NodeAccess{IP: "172.26.222.133", SSHAlias: "Lab-3090-7", SSHUser: "lmz", SSHPort: 22, ProbeMode: "none", AllowOffline: true},
		},
		{
			Schema: "mek-node/v1", ID: "mek-host", Name: "Mek-Host", Hostname: "Mek-Host",
			Domain: "host.mek", Role: "workstation", Tier: "desktop", Management: "managed", Touch: "config-and-probe",
			Arch: "x86_64", OS: "Windows 11", InitSystem: "win-task-scheduler",
			Access: NodeAccess{IP: "192.168.2.2", AltIPs: []string{"100.119.227.40"}, SSHAlias: "Mek-Host", SSHUser: "jiaha", SSHPort: 22, ProbeMode: "push", KeeperDeviceID: "win-main"},
			Paths:  NodePaths{MekRoot: `C:\Mek`, EtcDir: `C:\Mek\etc`, LogDir: `%LOCALAPPDATA%\Mek\logs`},
			Watchdog: &NodeWatchdog{
				Enabled: true, KeeperDeviceID: "win-main", TaskName: "Mek-Everyday-Keeper-Agent",
				StaleSeconds: 300, PollSeconds: 60, BackoffInitialSeconds: 60, BackoffMaxSeconds: 1800,
			},
		},
	}
	for _, n := range nodes {
		if err := svc.Store().SaveNode(ctx, n); err != nil {
			t.Fatalf("SaveNode %s: %v", n.ID, err)
		}
	}

	falseVal := false
	trueVal := true
	if err := svc.Store().SaveServices(ctx, ServicesFile{
		Schema: "mek-services/v2",
		Services: []ServiceSpec{
			{ID: "keeper", Name: "MEK Center", NodeID: "station", Category: "infra", Lifecycle: "always-on", AllowStop: &falseVal, SingletonOnHub: true, Runtime: "systemd-user", Units: []string{"mek-everyday-keeper.service"}, Ports: []int{8780}},
			{ID: "mc-web", Name: "MC Web", NodeID: "station", Category: "game", Lifecycle: "always-on", AllowStop: &falseVal, Runtime: "systemd-user", Units: []string{"mc-web.service"}, Ports: []int{25580}},
			{ID: "firecrawl", Name: "Firecrawl", NodeID: "station", Category: "web", Lifecycle: "on-demand", AllowStop: &trueVal, Runtime: "podman-compose", Units: []string{"firecrawl.service"}, Ports: []int{3002}},
			{ID: "lab-gpu", Name: "Lab GPU", NodeID: "lab3090", Category: "compute", Lifecycle: "on-demand", AllowStop: &trueVal, Runtime: "remote-systemd", Units: []string{"gpu.service"}},
		},
	}); err != nil {
		t.Fatalf("SaveServices: %v", err)
	}

	if err := svc.Store().SaveDomains(ctx, DomainsFile{
		Schema: "mek-domains/v1",
		TLD:    "mek",
		HubIP:  "192.168.0.129",
		Records: []DomainRecord{
			{FQDN: "station.mek", Target: "192.168.0.129", Kind: "node", NodeID: "station", SyncRouters: &trueVal},
			{FQDN: "r0.mek", Target: "192.168.0.1", Kind: "node", NodeID: "r0-openwrt8", SyncRouters: &trueVal},
			{FQDN: "keeper.mek", Target: "@hub", Kind: "service", ServiceID: "keeper", Port: 8780, SyncRouters: &trueVal},
			{FQDN: "host.mek", Target: "dynamic:mek-net", Kind: "dynamic", NodeID: "mek-host", SyncRouters: &falseVal},
			{FQDN: "lab3090.mek", Target: "172.26.222.133", Kind: "node", NodeID: "lab3090", SyncRouters: &falseVal},
		},
	}); err != nil {
		t.Fatalf("SaveDomains: %v", err)
	}

	if err := svc.Store().SaveStorage(ctx, StorageFile{
		Schema: "mek-storage/v2",
		Policy: StoragePolicy{DefaultHubRoot: "/srv/mek", FlashProtectionRule: "no flash logging"},
		Gateway: StorageGateway{
			Tier0Root:            filepath.Join(tmp, "tier0-storage"),
			Tier1NSRoot:          "/mnt/nas/mek-archive/namespaces",
			Tier2NSRoot:          "/MekInfra/namespaces",
			AllowedTier1Prefix:   "/mnt/nas/mek-archive",
			AllowedTier2Prefixes: []string{"/MekInfra", "/MekEverydayKeeper"},
			DefaultVerifySHA256:  true,
		},
		Tiers: []StorageTier{
			{ID: "tier0-hub-ssd", Tier: 0, Name: "Hub SSD", NodeID: "station", MountPoint: tmp, BaseDir: filepath.Join(tmp, "tier0-storage")},
			{ID: "tier1-nas", Tier: 1, Name: "NAS", NodeID: "nas-hi3798", Host: "192.168.2.10", SSHUser: "root", MountPoint: "/mnt/nas", BaseDir: "/mnt/nas/mek-archive"},
			{ID: "tier2-baidupcs", Tier: 2, Name: "BaiduPCS", ToolBin: "BaiduPCS-Go", BaseDir: "/MekInfra"},
		},
	}); err != nil {
		t.Fatalf("SaveStorage: %v", err)
	}

	if err := svc.Store().SaveToolchains(ctx, ToolchainsFile{
		Schema: "mek-toolchains/v2",
		Toolchains: []ToolchainSpec{
			{ID: "arm-gnu-hf", Name: "ARM GNU", Category: "cross-compile", TargetArch: "armv7l", Path: "/opt/arm-gcc", BinDir: "/opt/arm-gcc/bin"},
		},
	}); err != nil {
		t.Fatalf("SaveToolchains: %v", err)
	}

	if err := svc.Store().SaveProjects(ctx, ProjectsFile{
		Schema: "mek-projects/v1",
		Projects: []ProjectSpec{
			{ID: "mek-everyday-keeper", Name: "MEK", Category: "core-infra", PrimaryNode: "station", Paths: map[string]string{"station": "/home/mekli/workspace/projects/mek-everyday-keeper"}, Toolchains: []string{"arm-gnu-hf"}, StorageNamespace: "keeper"},
		},
	}); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}

	return svc, fr, db, tmp
}

func TestStoreValidationAndFlashRedline(t *testing.T) {
	svc, _, _, _ := newTestFleet(t)
	ctx := context.Background()

	nodes, err := svc.Store().ListNodes(ctx)
	if err != nil || len(nodes) != 5 {
		t.Fatalf("expected 5 nodes, got %d err=%v", len(nodes), err)
	}

	// Flash logging redline: forbid_flash_logging=true with /data/logs MUST be forbidden.
	bad := NodeSpec{
		ID: "r2-bad", Name: "Bad Router", Management: "managed", Touch: "config-and-probe",
		Paths:       NodePaths{LogDir: "/data/logs"},
		Constraints: NodeConstraints{ForbidFlashLogging: true},
	}
	if err := ValidateNode(bad); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for flash logging violation, got %v", err)
	}

	good := bad
	good.Paths.LogDir = "/tmp/mek"
	if err := ValidateNode(good); err != nil {
		t.Fatalf("expected /tmp/mek to pass flash validation, got %v", err)
	}
}

func TestLab3090ZeroTouchGuardrails(t *testing.T) {
	svc, fr, _, _ := newTestFleet(t)
	ctx := context.Background()

	if _, err := svc.ProbeNode(ctx, "lab3090"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden probing lab3090, got %v", err)
	}
	if _, err := svc.SyncNodeSpec(ctx, "lab3090"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden syncing lab3090, got %v", err)
	}
	if _, err := svc.ControlService(ctx, "test", "lab-gpu", "restart", true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden controlling service on lab3090, got %v", err)
	}
	if calls := fr.Calls(); len(calls) != 0 {
		t.Fatalf("lab3090 guardrails must execute zero commands, got %+v", calls)
	}

	// ProbeAll must never contact lab3090 IP or SSH alias.
	fr.handler = func(name string, _ []byte, args ...string) (string, string, error) {
		return `{"hostname":"ok","arch":"x86_64","ts":1700000000,"uptime_s":100,"cores":4,"load1":0.1,"mem_total_kb":1000000,"mem_avail_kb":500000,"disks":[],"ifaces":[],"net":{},"services":[]}`, "", nil
	}
	_, _ = svc.ProbeAll(ctx)
	for _, c := range fr.Calls() {
		joined := c.Name + " " + strings.Join(c.Args, " ")
		if strings.Contains(joined, "172.26.222.133") || strings.Contains(joined, "Lab-3090-7") || strings.Contains(joined, "lab3090") {
			t.Fatalf("ProbeAll touched forbidden passive node lab3090: %s", joined)
		}
	}
}

func TestServiceControlGuardrails(t *testing.T) {
	svc, fr, _, _ := newTestFleet(t)
	ctx := context.Background()

	if _, err := svc.ControlService(ctx, "test", "keeper", "stop", true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("stopping keeper must always be forbidden, got %v", err)
	}
	if _, err := svc.ControlService(ctx, "test", "mc-web", "stop", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("stopping always-on service without confirm must be forbidden, got %v", err)
	}
	if _, err := svc.ControlService(ctx, "test", "mc-web", "stop", true); err != nil {
		t.Fatalf("stopping mc-web with confirm=true should succeed, got %v", err)
	}
	if len(fr.Calls()) == 0 {
		t.Fatal("expected systemctl call for confirmed stop")
	}
}

func TestTelemetryDeltaAndRouterOverview(t *testing.T) {
	svc, fr, db, _ := newTestFleet(t)
	ctx := context.Background()

	sampleIdx := 0
	samples := []string{
		`{"hostname":"OpenWrt","arch":"aarch64","kernel":"6.18","ts":1700000000,"uptime_s":1000,"cores":4,"load1":0.25,"load5":0.20,"load15":0.15,"cpu_total":1000,"cpu_idle":800,"conntrack":120,"mem_total_kb":500000,"mem_avail_kb":300000,"temp_c":42.5,"disks":[{"mount":"/overlay","total_kb":70000,"used_kb":14000,"avail_kb":56000,"pct":20}],"ifaces":[],"net":{"eth2":{"rx":100000,"tx":50000},"f2p-lan":{"rx":20000,"tx":10000}},"services":[{"name":"fastp2p","up":true}]}`,
		`{"hostname":"OpenWrt","arch":"aarch64","kernel":"6.18","ts":1700000010,"uptime_s":1010,"cores":4,"load1":0.30,"load5":0.22,"load15":0.16,"cpu_total":1200,"cpu_idle":950,"conntrack":135,"mem_total_kb":500000,"mem_avail_kb":250000,"temp_c":43.0,"disks":[{"mount":"/overlay","total_kb":70000,"used_kb":14000,"avail_kb":56000,"pct":20}],"ifaces":[],"net":{"eth2":{"rx":200000,"tx":100000},"f2p-lan":{"rx":70000,"tx":35000}},"services":[{"name":"fastp2p","up":true}]}`,
	}
	fr.handler = func(name string, _ []byte, args ...string) (string, string, error) {
		out := samples[sampleIdx]
		if sampleIdx < len(samples)-1 {
			sampleIdx++
		}
		return out, "", nil
	}

	if _, err := svc.ProbeNode(ctx, "r0-openwrt8"); err != nil {
		t.Fatalf("first probe failed: %v", err)
	}
	live, err := svc.ProbeNode(ctx, "r0-openwrt8")
	if err != nil {
		t.Fatalf("second probe failed: %v", err)
	}
	if !live.Online || live.CPUPct == nil || *live.CPUPct != 25 {
		t.Fatalf("expected online with delta CPU=25%%, got online=%v cpu=%v", live.Online, live.CPUPct)
	}
	if live.WANRxBps == nil || *live.WANRxBps != 80000 {
		t.Fatalf("expected wan_rx_bps=80000, got %v", live.WANRxBps)
	}

	ro := svc.RouterOverview()
	found := false
	for _, r := range ro.Routers {
		if r.ID == "router-openwrt8" && r.Online && r.CPUPct != nil && *r.CPUPct == 25 {
			found = true
		}
	}
	if !found {
		t.Fatalf("RouterOverview did not contain expected router-openwrt8 live state: %+v", ro.Routers)
	}

	devs, err := db.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	hasRouterDev := false
	for _, d := range devs {
		if d.ID == "router-openwrt8" {
			hasRouterDev = true
		}
	}
	if !hasRouterDev {
		t.Fatalf("expected router-openwrt8 ingested into Keeper SQLite, got %+v", devs)
	}
}

func TestDomainSyncPlanPreservesMekNet(t *testing.T) {
	svc, _, _, _ := newTestFleet(t)
	ctx := context.Background()

	plan, err := svc.PlanDomainSync(ctx)
	if err != nil {
		t.Fatalf("PlanDomainSync: %v", err)
	}
	if len(plan.Targets) < 4 {
		t.Fatalf("expected >=4 sync targets, got %d", len(plan.Targets))
	}
	if !strings.Contains(plan.HostsBlock, "192.168.0.129") || !strings.Contains(plan.HostsBlock, "keeper.mek") {
		t.Fatalf("hosts_block missing resolved @hub keeper.mek: %s", plan.HostsBlock)
	}
	if strings.Contains(plan.HostsBlock, "host.mek") {
		t.Fatalf("hosts_block must NOT overwrite dynamic host.mek: %s", plan.HostsBlock)
	}
	if strings.Contains(plan.RouterHosts, "lab3090.mek") || strings.Contains(plan.RouterDNS, "lab3090.mek") {
		t.Fatalf("router sync must exclude sync_routers=false record lab3090.mek")
	}
	if !strings.Contains(plan.RouterHosts, "keeper.mek") || !strings.Contains(plan.RouterDNS, "address=/keeper.mek/192.168.0.129") {
		t.Fatalf("router sync missing resolved keeper.mek: hosts=%s dns=%s", plan.RouterHosts, plan.RouterDNS)
	}
}

func TestStorageGatewayTier0RoundtripAndPrefixGuards(t *testing.T) {
	svc, _, _, tmp := newTestFleet(t)
	ctx := context.Background()

	if err := ValidateNamespace("../etc"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for traversal namespace, got %v", err)
	}
	if err := ValidateNamespace("a/b"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for slash namespace, got %v", err)
	}
	if pathWithinPrefix("/mnt/nas/personal", "/mnt/nas/mek-archive") {
		t.Fatal("tier1 prefix guard failed on sibling personal directory")
	}
	if pathWithinAnyPrefix("/01_Personal/file.zip", []string{"/MekInfra", "/MekEverydayKeeper"}) {
		t.Fatal("tier2 prefix guard failed on personal BaiduPCS directory")
	}

	payload := []byte("hello-mek-unified-storage-gateway-v2")
	putRes, err := svc.StoragePut(ctx, "test", StoragePutRequest{
		Tier:         0,
		Namespace:    "demo-app",
		Name:         "config.txt",
		Data:         payload,
		VerifySHA256: true,
	})
	if err != nil {
		t.Fatalf("StoragePut: %v", err)
	}
	if !putRes.Verified || putRes.SHA256 == "" {
		t.Fatalf("expected verified sha256 put result, got %+v", putRes)
	}

	objs, err := svc.StorageList(ctx, 0, "demo-app")
	if err != nil || len(objs) != 1 || objs[0].Name != "config.txt" {
		t.Fatalf("StorageList unexpected: objs=%+v err=%v", objs, err)
	}

	dest := filepath.Join(tmp, "fetched.txt")
	fetchRes, err := svc.StorageFetch(ctx, "test", StorageFetchRequest{
		Tier:      0,
		Namespace: "demo-app",
		Name:      "config.txt",
		DestPath:  dest,
	})
	if err != nil || !fetchRes.Verified {
		t.Fatalf("StorageFetch failed: res=%+v err=%v", fetchRes, err)
	}
	gotBytes, err := os.ReadFile(dest)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("fetched content mismatch: got=%q err=%v", string(gotBytes), err)
	}
}

func TestWatchdogStaleRecoveryAndManifest(t *testing.T) {
	svc, fr, db, _ := newTestFleet(t)
	ctx := context.Background()

	ps := BuildWinTaskRecoveryPS("Mek-Everyday-Keeper-Agent", 300)
	if !strings.Contains(ps, "Start-ScheduledTask") || !strings.Contains(ps, "Mek-Everyday-Keeper-Agent") {
		t.Fatalf("unexpected PowerShell recovery script: %s", ps)
	}

	// Insert stale device record (20 minutes old).
	staleTS := time.Now().UTC().Add(-20 * time.Minute).UnixMilli()
	if err := db.UpsertDevice(ctx, model.Device{ID: "win-main", Name: "Mek-Host", OS: "windows", LastSeenAt: staleTS}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}

	fr.handler = func(name string, _ []byte, args ...string) (string, string, error) {
		if name == "ping" {
			return "1 packets transmitted, 1 received", "", nil
		}
		if name == "ssh" {
			return "[mek-watchdog] task restarted", "", nil
		}
		return "", "", nil
	}

	states := svc.CheckWatchdogs(ctx)
	if len(states) != 1 || states[0].NodeID != "mek-host" || states[0].Attempts < 1 {
		t.Fatalf("expected watchdog recovery attempt on mek-host, got %+v", states)
	}

	md, err := svc.RenderManifest()
	if err != nil {
		t.Fatalf("RenderManifest: %v", err)
	}
	for _, want := range []string{"lab3090", "r2-mr3000d", "keeper.mek", "mek-everyday-keeper", "arm-gnu-hf"} {
		if !strings.Contains(md, want) {
			t.Fatalf("MANIFEST.md missing %q", want)
		}
	}
	rawCtx, err := os.ReadFile(svc.Config().ContextJSONPath)
	if err != nil {
		t.Fatalf("read fleet-context.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawCtx, &parsed); err != nil {
		t.Fatalf("invalid fleet-context.json: %v", err)
	}
}
