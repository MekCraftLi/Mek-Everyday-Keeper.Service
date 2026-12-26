package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fleet"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

type noopRunner struct{}

func (noopRunner) Run(_ context.Context, _ string, _ []byte, _ ...string) (string, string, error) {
	return "", "", nil
}

func newTestFleetAPIServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	tmp := t.TempDir()
	db, err := sqlite.Open(filepath.Join(tmp, "keeper.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	store, err := assets.NewStore(filepath.Join(tmp, "assets"))
	if err != nil {
		t.Fatalf("assets store: %v", err)
	}

	cfg := config.Default()
	cfg.Server.AuthToken = "test-fleet-token"
	apiSrv := NewServer(cfg, db, store)

	fleetDir := filepath.Join(tmp, "fleet")
	_ = os.MkdirAll(filepath.Join(fleetDir, "nodes"), 0o755)
	_ = os.MkdirAll(filepath.Join(fleetDir, "probe"), 0o755)
	_ = os.WriteFile(filepath.Join(fleetDir, "probe", "mek-probe.sh"), []byte("#!/bin/sh\necho '{}'\n"), 0o755)

	fSvc, err := fleet.NewService(fleet.Config{
		FleetDir:          fleetDir,
		ManifestPath:      filepath.Join(tmp, "MANIFEST.md"),
		ContextJSONPath:   filepath.Join(tmp, "fleet-context.json"),
		DataDir:           filepath.Join(tmp, "fleet-data"),
		AuditLogPath:      filepath.Join(tmp, "audit.jsonl"),
		MekNetNoProxyPath: filepath.Join(tmp, "no-proxy.sh"),
		DisableBackground: true,
	}, db, apiSrv.Bus())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	fSvc.SetRunner(noopRunner{})

	ctx := context.Background()
	_ = fSvc.Store().SaveNode(ctx, fleet.NodeSpec{
		ID: "station", Name: "Mek-Station", Role: "hub", Management: "local", Touch: "full",
		Access: fleet.NodeAccess{IP: "192.168.0.129", ProbeMode: "local"},
		Paths:  fleet.NodePaths{MekRoot: "/srv/mek", LogDir: "/srv/mek/logs"},
	})
	_ = fSvc.Store().SaveNode(ctx, fleet.NodeSpec{
		ID: "lab3090", Name: "Lab 3090", Role: "compute", Management: "passive", Touch: "never",
		Access: fleet.NodeAccess{IP: "172.26.222.133", ProbeMode: "none"},
	})
	falseVal := false
	trueVal := true
	_ = fSvc.Store().SaveServices(ctx, fleet.ServicesFile{
		Schema: "mek-services/v2",
		Services: []fleet.ServiceSpec{
			{ID: "keeper", Name: "MEK", NodeID: "station", Lifecycle: "always-on", AllowStop: &falseVal, Runtime: "systemd-user", Units: []string{"mek-everyday-keeper.service"}},
			{ID: "mc-web", Name: "MC Web", NodeID: "station", Lifecycle: "always-on", AllowStop: &falseVal, Runtime: "systemd-user", Units: []string{"mc-web.service"}},
		},
	})
	_ = fSvc.Store().SaveDomains(ctx, fleet.DomainsFile{
		Schema: "mek-domains/v1", TLD: "mek", HubIP: "192.168.0.129",
		Records: []fleet.DomainRecord{
			{FQDN: "keeper.mek", Target: "@hub", Kind: "service", SyncRouters: &trueVal},
		},
	})
	_ = fSvc.Store().SaveStorage(ctx, fleet.StorageFile{
		Schema: "mek-storage/v2",
		Gateway: fleet.StorageGateway{
			Tier0Root:            filepath.Join(tmp, "storage"),
			Tier1NSRoot:          "/mnt/nas/mek-archive/namespaces",
			Tier2NSRoot:          "/MekInfra/namespaces",
			AllowedTier1Prefix:   "/mnt/nas/mek-archive",
			AllowedTier2Prefixes: []string{"/MekInfra", "/MekEverydayKeeper"},
			DefaultVerifySHA256:  true,
		},
		Tiers: []fleet.StorageTier{
			{ID: "tier0-hub-ssd", Tier: 0, Name: "Hub SSD", MountPoint: tmp, BaseDir: filepath.Join(tmp, "storage")},
		},
	})
	_ = fSvc.Store().SaveToolchains(ctx, fleet.ToolchainsFile{Schema: "mek-toolchains/v2"})
	_ = fSvc.Store().SaveProjects(ctx, fleet.ProjectsFile{Schema: "mek-projects/v1"})

	apiSrv.SetFleetService(fSvc)
	ts := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(ts.Close)
	return ts, cfg.Server.AuthToken, tmp
}

func TestFleetAndStorageAPIContracts(t *testing.T) {
	ts, token, tmp := newTestFleetAPIServer(t)
	doReq := func(method, path string, body any, auth bool) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req, err := http.NewRequest(method, ts.URL+path, &buf)
		if err != nil {
			t.Fatal(err)
		}
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Unauthenticated request must return 401.
	if resp := doReq(http.MethodGet, "/api/v1/fleet/overview", nil, false); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 2. Authenticated overview & routers delegation must return 200.
	if resp := doReq(http.MethodGet, "/api/v1/fleet/overview", nil, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for fleet overview, got %d", resp.StatusCode)
	}
	if resp := doReq(http.MethodGet, "/api/v1/routers/overview", nil, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for routers overview delegation, got %d", resp.StatusCode)
	}

	// 3. lab3090 probe and sync MUST return 403 Forbidden.
	if resp := doReq(http.MethodPost, "/api/v1/fleet/nodes/lab3090/probe", nil, true); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 probing lab3090, got %d", resp.StatusCode)
	}
	if resp := doReq(http.MethodPost, "/api/v1/fleet/nodes/lab3090/sync", nil, true); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 syncing lab3090, got %d", resp.StatusCode)
	}

	// 4. Stopping keeper (even confirmed) and stopping always-on mc-web without confirm MUST return 403.
	if resp := doReq(http.MethodPost, "/api/v1/fleet/services/keeper/action", map[string]any{"action": "stop", "confirm": true}, true); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 stopping keeper, got %d", resp.StatusCode)
	}
	if resp := doReq(http.MethodPost, "/api/v1/fleet/services/mc-web/action", map[string]any{"action": "stop", "confirm": false}, true); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 stopping always-on mc-web without confirm, got %d", resp.StatusCode)
	}

	// 5. Storage Gateway Tier 0 Put -> List -> Fetch + traversal guard (403).
	if resp := doReq(http.MethodPost, "/api/v1/storage/put", map[string]any{
		"tier": 0, "namespace": "../escape", "name": "x.txt",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("bad")),
	}, true); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for traversal namespace, got %d", resp.StatusCode)
	}

	if resp := doReq(http.MethodPost, "/api/v1/storage/put", map[string]any{
		"tier": 0, "namespace": "test-ns", "name": "hello.txt",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("mek-public-storage")),
		"verify_sha256":  true,
	}, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for storage put, got %d", resp.StatusCode)
	}

	if resp := doReq(http.MethodGet, "/api/v1/storage/list?tier=0&namespace=test-ns", nil, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for storage list, got %d", resp.StatusCode)
	}

	destPath := filepath.Join(tmp, "dl.txt")
	if resp := doReq(http.MethodPost, "/api/v1/storage/fetch", map[string]any{
		"tier": 0, "namespace": "test-ns", "name": "hello.txt", "dest_path": destPath,
	}, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for storage fetch, got %d", resp.StatusCode)
	}
	got, err := os.ReadFile(destPath)
	if err != nil || string(got) != "mek-public-storage" {
		t.Fatalf("fetched content mismatch: %q err=%v", string(got), err)
	}

	// 6. Domains dry-run sync & manifest render.
	if resp := doReq(http.MethodPost, "/api/v1/fleet/domains/sync", map[string]any{"apply": false}, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for domains sync dry-run, got %d", resp.StatusCode)
	}
	if resp := doReq(http.MethodPost, "/api/v1/fleet/manifest/render", nil, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for manifest render, got %d", resp.StatusCode)
	}
}
