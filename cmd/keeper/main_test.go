package main

import (
	"bytes"
	"encoding/json"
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
