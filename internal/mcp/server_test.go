package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/api"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/client"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestMCPStdioInitializeListAndCallTool(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Server.AuthToken = "mcp-tok"
	cfg.Storage.DataDir = dir
	cfg.Storage.DBPath = filepath.Join(dir, "keeper.db")
	cfg.Storage.AssetsDir = filepath.Join(dir, "assets")

	db, err := sqlite.Open(cfg.Storage.DBPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	store, err := assets.NewStore(cfg.Storage.AssetsDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	ts := httptest.NewServer(api.NewServer(cfg, db, store).Handler())
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"keeper_status","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	cli := client.New(ts.URL, cfg.Server.AuthToken)
	if err := ServeStdio(context.Background(), cli, strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	var resp3 struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &resp3); err != nil {
		t.Fatalf("unmarshal resp3: %v", err)
	}
	if len(resp3.Result.Content) != 1 || !strings.Contains(resp3.Result.Content[0].Text, `"status":"ok"`) {
		t.Fatalf("expected keeper_status output inside MCP response, got: %s", lines[2])
	}
}

// mcpRecordedCall is one HTTP request the MCP layer issued against the fake Keeper API.
type mcpRecordedCall struct {
	Method string
	Path   string
	Query  map[string]string
	Body   map[string]any
}

type mcpRecorder struct {
	mu    sync.Mutex
	calls []mcpRecordedCall
}

func (r *mcpRecorder) add(c mcpRecordedCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
}

func (r *mcpRecorder) snapshot() []mcpRecordedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]mcpRecordedCall, len(r.calls))
	copy(out, r.calls)
	return out
}

func (r *mcpRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = nil
}

// TestMCPMangaToolsListAndRouting verifies the keeper_manga_* tools are advertised and that
// each one maps onto the expected HTTP method/path/params of the Keeper REST API.
func TestMCPMangaToolsListAndRouting(t *testing.T) {
	rec := &mcpRecorder{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 {
			if err := json.Unmarshal(trimmed, &body); err != nil {
				t.Errorf("tool sent invalid JSON body: %v (%s)", err, trimmed)
			}
		}
		q := map[string]string{}
		for k, v := range r.URL.Query() {
			if len(v) > 0 {
				q[k] = v[0]
			}
		}
		rec.add(mcpRecordedCall{Method: r.Method, Path: r.URL.Path, Query: q, Body: body})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()

	cli := client.New(ts.URL, "mcp-tok")
	ctx := context.Background()

	// tools/list must advertise every manga tool.
	listResp := handleRPC(ctx, cli, rpcRequest{ID: 1, Method: "tools/list"})
	result, ok := listResp.Result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected tools/list result: %#v", listResp.Result)
	}
	tools, ok := result["tools"].([]map[string]any)
	if !ok {
		t.Fatalf("unexpected tools payload: %#v", result["tools"])
	}
	names := map[string]bool{}
	for _, tool := range tools {
		if n, ok := tool["name"].(string); ok {
			names[n] = true
		}
	}
	for _, name := range []string{
		"keeper_manga_sources", "keeper_manga_categories", "keeper_manga_search",
		"keeper_manga_detail", "keeper_manga_library_list", "keeper_manga_library_save",
		"keeper_manga_library_sync", "keeper_manga_download",
	} {
		if !names[name] {
			t.Errorf("tools/list missing %s", name)
		}
	}

	run := func(tool string, args map[string]any) mcpRecordedCall {
		t.Helper()
		rec.reset()
		if _, err := callTool(ctx, cli, tool, args); err != nil {
			t.Fatalf("%s(%v): %v", tool, args, err)
		}
		calls := rec.snapshot()
		if len(calls) != 1 {
			t.Fatalf("%s(%v): expected 1 HTTP call, got %d", tool, args, len(calls))
		}
		return calls[0]
	}
	expect := func(c mcpRecordedCall, method, path string, query map[string]string) {
		t.Helper()
		if c.Method != method || c.Path != path {
			t.Fatalf("want %s %s, got %s %s", method, path, c.Method, c.Path)
		}
		for k, want := range query {
			if c.Query[k] != want {
				t.Fatalf("%s %s: query %q = %q, want %q", method, path, k, c.Query[k], want)
			}
		}
	}
	expectBody := func(c mcpRecordedCall, want map[string]any) {
		t.Helper()
		for k, v := range want {
			if !reflect.DeepEqual(c.Body[k], v) {
				t.Fatalf("%s %s: body %q = %#v, want %#v", c.Method, c.Path, k, c.Body[k], v)
			}
		}
	}

	// Sources and categories.
	c := run("keeper_manga_sources", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/manga/sources", nil)

	c = run("keeper_manga_categories", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/manga/library/categories", nil)

	c = run("keeper_manga_categories", map[string]any{"create_name": "later"})
	expect(c, http.MethodPost, "/api/v1/manga/library/categories", nil)
	expectBody(c, map[string]any{"name": "later"})

	// Search modes map onto /search, /filter, /leaderboard and /random.
	c = run("keeper_manga_search", map[string]any{"source": "pica", "query": "yuri", "sort": "mr", "page": float64(2)})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/search", map[string]string{"q": "yuri", "o": "mr", "page": "2"})

	c = run("keeper_manga_search", map[string]any{"source": "pica", "mode": "tag", "query": "百合"})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/filter", map[string]string{"t": "百合"})

	c = run("keeper_manga_search", map[string]any{"source": "pica", "mode": "author", "query": "abc"})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/filter", map[string]string{"a": "abc"})

	c = run("keeper_manga_search", map[string]any{"source": "pica", "mode": "filter", "category": "cat_pure_love"})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/filter", map[string]string{"c": "cat_pure_love"})

	c = run("keeper_manga_search", map[string]any{"source": "pica", "mode": "leaderboard", "period": "D7"})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/leaderboard", map[string]string{"tt": "D7"})

	c = run("keeper_manga_search", map[string]any{"source": "pica", "mode": "random"})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/random", nil)

	// Detail escapes path segments.
	c = run("keeper_manga_detail", map[string]any{"source": "pica", "comic_id": "123456"})
	expect(c, http.MethodGet, "/api/v1/manga/sources/pica/comics/123456", nil)

	// Local library list and save.
	c = run("keeper_manga_library_list", map[string]any{
		"category": "cat_pure_love", "source": "pica", "query": "x", "page": float64(2), "limit": float64(10),
	})
	expect(c, http.MethodGet, "/api/v1/manga/library/favorites", map[string]string{
		"category": "cat_pure_love", "source": "pica", "q": "x", "page": "2", "limit": "10",
	})

	c = run("keeper_manga_library_save", map[string]any{
		"source": "pica", "comic_id": "123", "title": "T",
		"category_ids": []any{"cat_pure_love"}, "keep_existing_categories": true,
	})
	expect(c, http.MethodPost, "/api/v1/manga/library/favorites", nil)
	expectBody(c, map[string]any{
		"source_id": "pica", "comic_id": "123", "title": "T",
		"keep_existing_categories": true, "category_ids": []any{"cat_pure_love"},
	})

	c = run("keeper_manga_library_save", map[string]any{
		"source": "pica", "comic_id": "123", "category_ids": []any{"cat_shenren"}, "categories_only": true,
	})
	expect(c, http.MethodPut, "/api/v1/manga/library/favorites/pica/123/categories", nil)
	expectBody(c, map[string]any{"category_ids": []any{"cat_shenren"}})

	// Sync posts the chunking options.
	c = run("keeper_manga_library_sync", map[string]any{"source": "pica", "mode": "full", "max_pages": float64(3)})
	expect(c, http.MethodPost, "/api/v1/manga/library/sync/pica", nil)
	expectBody(c, map[string]any{"mode": "full", "max_pages": float64(3)})

	// Downloads: start one chapter, start several, and poll a job.
	c = run("keeper_manga_download", map[string]any{"source": "pica", "comic_id": "77", "chapter_id": "99", "title": "T"})
	expect(c, http.MethodPost, "/api/v1/manga/downloads/pica/99", nil)
	expectBody(c, map[string]any{"comic_id": "77", "comic_title": "T"})

	// Unified Fleet & 3-Tier Public Storage Gateway MCP tools.
	c = run("mek_fleet_overview", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/fleet/overview", nil)

	c = run("mek_fleet_nodes", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/fleet/nodes", nil)

	c = run("mek_fleet_services", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/fleet/services", nil)

	c = run("mek_fleet_service_logs", map[string]any{"id": "keeper", "lines": float64(50)})
	expect(c, http.MethodGet, "/api/v1/fleet/services/keeper/logs", map[string]string{"lines": "50"})

	c = run("mek_fleet_projects", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/fleet/projects", nil)

	c = run("mek_fleet_toolchains", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/fleet/toolchains", nil)

	c = run("mek_fleet_manifest", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/fleet/manifest", nil)

	c = run("mek_storage_overview", map[string]any{})
	expect(c, http.MethodGet, "/api/v1/storage/overview", nil)

	c = run("mek_storage_list", map[string]any{"tier": float64(1), "namespace": "keeper"})
	expect(c, http.MethodGet, "/api/v1/storage/list", map[string]string{"tier": "1", "namespace": "keeper"})

	c = run("mek_storage_put", map[string]any{"tier": float64(1), "namespace": "keeper", "source_path": "/tmp/a.txt"})
	expect(c, http.MethodPost, "/api/v1/storage/put", nil)
	expectBody(c, map[string]any{"tier": float64(1), "namespace": "keeper", "source_path": "/tmp/a.txt", "name": "a.txt", "verify_sha256": true})

	c = run("mek_storage_fetch", map[string]any{"tier": float64(2), "namespace": "routers", "name": "cfg.tar.gz", "dest_path": "/tmp/cfg.tar.gz"})
	expect(c, http.MethodPost, "/api/v1/storage/fetch", nil)
	expectBody(c, map[string]any{"tier": float64(2), "namespace": "routers", "name": "cfg.tar.gz", "dest_path": "/tmp/cfg.tar.gz"})

	rec.reset()
	if _, err := callTool(ctx, cli, "keeper_manga_download", map[string]any{
		"source": "pica", "comic_id": "77", "chapters": []any{"1", "2"},
	}); err != nil {
		t.Fatalf("multi-chapter download: %v", err)
	}
	calls := rec.snapshot()
	if len(calls) != 2 {
		t.Fatalf("expected 2 download POSTs, got %d", len(calls))
	}
	if calls[0].Path != "/api/v1/manga/downloads/pica/1" || calls[1].Path != "/api/v1/manga/downloads/pica/2" {
		t.Fatalf("unexpected chapter paths: %s, %s", calls[0].Path, calls[1].Path)
	}

	c = run("keeper_manga_download", map[string]any{"job_id": "dl_123_456"})
	expect(c, http.MethodGet, "/api/v1/manga/download-jobs/dl_123_456", nil)

	// Invalid arguments must fail before any HTTP request.
	rec.reset()
	if _, err := callTool(ctx, cli, "keeper_manga_search", map[string]any{}); err == nil {
		t.Fatal("expected an error when source is missing")
	}
	if _, err := callTool(ctx, cli, "keeper_manga_download", map[string]any{"source": "pica", "comic_id": "77"}); err == nil {
		t.Fatal("expected an error when no chapter_id/chapters is given")
	}
	if left := rec.snapshot(); len(left) != 0 {
		t.Fatalf("expected no HTTP calls for invalid args, got %d", len(left))
	}
}
