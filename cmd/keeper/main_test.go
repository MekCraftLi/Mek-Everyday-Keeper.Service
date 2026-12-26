package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/api"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestCLIEndToEndBlackbox(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Server.AuthToken = "cli-test-token"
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

	execCLI := func(args ...string) (int, string, string) {
		full := append([]string{"--url", ts.URL, "--token", cfg.Server.AuthToken}, args...)
		var out, errBuf bytes.Buffer
		code := run(full, &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	// 1. status --json
	code, out, errOut := execCLI("status", "--json")
	if code != 0 {
		t.Fatalf("status failed (%d): %s", code, errOut)
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(out), &st); err != nil || st["status"] != "ok" {
		t.Fatalf("invalid status json: %s", out)
	}

	// 2. session start -> stop
	code, _, errOut = execCLI("session", "start", "CLI Focus", "--project", "keeper", "--tags", "dev,cli", "--json")
	if code != 0 {
		t.Fatalf("session start failed: %s", errOut)
	}
	code, _, errOut = execCLI("session", "stop", "--note", "finished", "--json")
	if code != 0 {
		t.Fatalf("session stop failed: %s", errOut)
	}

	// 3. journal add -> query links
	code, out, errOut = execCLI("journal", "add", "--title", "Daily Log", "--body", "Worked on keeper://app/Code.exe", "--json")
	if code != 0 {
		t.Fatalf("journal add failed: %s", errOut)
	}
	code, out, errOut = execCLI("query", "links", "app", "Code.exe", "--json")
	if code != 0 || !bytes.Contains([]byte(out), []byte("journal")) {
		t.Fatalf("query links failed (%d): out=%s err=%s", code, out, errOut)
	}

	// 4. invalid command returns exit code 1
	code, _, _ = execCLI("nonexistent")
	if code == 0 {
		t.Fatal("expected non-zero exit code for unknown command")
	}
}

// mangaCLI runs the keeper CLI against a mock server and returns stdout/stderr.
func mangaCLI(t *testing.T, url string, args ...string) (int, string, string) {
	t.Helper()
	full := append([]string{"--url", url, "--token", "manga-test-token"}, args...)
	var out, errBuf bytes.Buffer
	code := run(full, &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestMangaCLISourcesJSON(t *testing.T) {
	var gotPath, gotMethod string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		if r.Header.Get("Authorization") != "Bearer manga-test-token" {
			t.Errorf("missing auth header: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"sources":[{"id":"pica","name":"PicACG","logged_in":true}],"record_db":"x"}`)
	}))
	defer ts.Close()

	code, out, errOut := mangaCLI(t, ts.URL, "manga", "sources", "--json")
	if code != 0 {
		t.Fatalf("manga sources failed (%d): %s", code, errOut)
	}
	if gotMethod != http.MethodGet || gotPath != "/api/v1/manga/sources" {
		t.Fatalf("wrong request: %s %s", gotMethod, gotPath)
	}
	var resp struct {
		Sources []struct {
			ID string `json:"id"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, out)
	}
	if len(resp.Sources) != 1 || resp.Sources[0].ID != "pica" {
		t.Fatalf("unexpected sources payload: %s", out)
	}
}

func TestMangaCLISearch(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/api/v1/manga/sources/pica/search" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("q") != "hello" || q.Get("o") != "tf" || q.Get("page") != "2" {
			t.Errorf("query = %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"source_id":"pica","items":[{"id":"1","title":"Hello","author":"A"}],"total":1,"page":2,"pages":3}`)
	}))
	defer ts.Close()

	code, out, errOut := mangaCLI(t, ts.URL, "manga", "search",
		"--source", "pica", "--mode", "keyword", "--query", "hello", "--sort", "tf", "--page", "2")
	if code != 0 {
		t.Fatalf("manga search failed (%d): %s", code, errOut)
	}
	if !bytes.Contains([]byte(out), []byte("Hello")) {
		t.Fatalf("missing title in text output: %s", out)
	}
	if !bytes.Contains([]byte(out), []byte("page 2/3")) {
		t.Fatalf("missing pagination in text output: %s", out)
	}
}

func TestMangaCLISync(t *testing.T) {
	var body map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/v1/manga/library/sync/jm" {
			t.Errorf("path = %s", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("invalid body: %v (%s)", err, raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"source_id":"jm","mode":"full","imported":3,"new_imported":2,"stopped_reason":"end_of_remote"}`)
	}))
	defer ts.Close()

	code, _, errOut := mangaCLI(t, ts.URL, "manga", "sync",
		"--source", "jm", "--mode", "full", "--start-page", "2", "--max-pages", "5", "--stop-after-known", "3", "--json")
	if code != 0 {
		t.Fatalf("manga sync failed (%d): %s", code, errOut)
	}
	want := map[string]any{
		"mode":             "full",
		"start_page":       float64(2),
		"max_pages":        float64(5),
		"stop_after_known": float64(3),
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("body[%q] = %v, want %v", k, body[k], v)
		}
	}
}

func TestMangaCLICategorize(t *testing.T) {
	var body map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("method = %s, want PUT", r.Method)
		}
		if r.URL.Path != "/api/v1/manga/library/favorites/pica/123/categories" {
			t.Errorf("path = %s", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("invalid body: %v (%s)", err, raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"item":{"id":"pica:123","title":"Hello","category_names":["纯爱","星语"]}}`)
	}))
	defer ts.Close()

	code, _, errOut := mangaCLI(t, ts.URL, "manga", "categorize",
		"--source", "pica", "--id", "123", "--categories", "cat_pure_love,cat_star_talk", "--json")
	if code != 0 {
		t.Fatalf("manga categorize failed (%d): %s", code, errOut)
	}
	ids, ok := body["category_ids"].([]any)
	if !ok || len(ids) != 2 || ids[0] != "cat_pure_love" || ids[1] != "cat_star_talk" {
		t.Fatalf("unexpected category_ids payload: %v", body["category_ids"])
	}
}
