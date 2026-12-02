package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
