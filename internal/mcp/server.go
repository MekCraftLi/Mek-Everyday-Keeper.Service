package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/client"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ServeStdio runs a standard MCP (Model Context Protocol) JSON-RPC 2.0 server over stdin/stdout,
// wrapping Everyday Keeper's HTTP API as Agent-callable Tools.
func ServeStdio(ctx context.Context, cli *client.Client, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			continue
		}

		// JSON-RPC notifications have no ID and expect no response.
		if req.ID == nil && req.Method == "notifications/initialized" {
			continue
		}

		resp := handleRPC(ctx, cli, req)
		if req.ID != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func handleRPC(ctx context.Context, cli *client.Client, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    version.ServiceName,
					"version": version.Version,
				},
			},
		}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolDefinitions()},
		}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params"},
			}
		}
		text, err := callTool(ctx, cli, params.Name, params.Arguments)
		if err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]string{{"type": "text", "text": err.Error()}},
				},
			}
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]string{{"type": "text", "text": text}},
			},
		}
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "keeper_status",
			"description": "Get Everyday Keeper service health and stored record counts.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "keeper_query_summary",
			"description": "Query aggregated active duration grouped by process, domain, project, or hour.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from":     map[string]any{"type": "string", "description": "Start time (e.g. 'today', '2026-12-02', RFC3339, or UTC ms)"},
					"to":       map[string]any{"type": "string", "description": "End time (e.g. 'now', RFC3339, or UTC ms)"},
					"group_by": map[string]any{"type": "string", "enum": []string{"process", "domain", "project", "hour"}},
				},
			},
		},
		{
			"name":        "keeper_query_timeline",
			"description": "Query denoised merged activity timeline blocks (ideal for Agent daily reviews).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from":             map[string]any{"type": "string"},
					"to":               map[string]any{"type": "string"},
					"merge_gap_sec":    map[string]any{"type": "integer"},
					"min_duration_sec": map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "keeper_query_assets",
			"description": "List screenshots, photos, videos or files with optional OCR/AI annotations.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":             map[string]any{"type": "string"},
					"from":             map[string]any{"type": "string"},
					"to":               map[string]any{"type": "string"},
					"limit":            map[string]any{"type": "integer"},
					"with_annotations": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "keeper_journal_add",
			"description": "Create a Markdown journal entry (supports keeper://asset/<id> and keeper://app/<name> references).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"body_md"},
				"properties": map[string]any{
					"title":   map[string]any{"type": "string"},
					"body_md": map[string]any{"type": "string"},
					"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			"name":        "keeper_annotate",
			"description": "Attach an OCR, caption, summary, or category annotation to an asset, event, session, or day.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"target_type", "target_id", "kind", "content"},
				"properties": map[string]any{
					"target_type": map[string]any{"type": "string"},
					"target_id":   map[string]any{"type": "string"},
					"kind":        map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "keeper_manga_sources",
			"description": "List the available manga sources (id, name, capabilities). Call this first to discover valid `source` values.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "keeper_manga_categories",
			"description": "List local manga library categories with item counts, or create one when create_name is given.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"create_name": map[string]any{"type": "string", "description": "Create a new category with this name instead of listing"},
				},
			},
		},
		{
			"name":        "keeper_manga_search",
			"description": "Search or browse comics on a source. mode=keyword uses query; tag/author/filter hit the source filter endpoint; leaderboard uses period (H24|D7|D30); random ignores query args.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"source"},
				"properties": map[string]any{
					"source":   map[string]any{"type": "string", "description": "Source id, e.g. pica or jm"},
					"mode":     map[string]any{"type": "string", "enum": []string{"keyword", "tag", "author", "filter", "leaderboard", "random"}, "description": "Defaults to keyword"},
					"query":    map[string]any{"type": "string", "description": "Search keyword, tag, or author depending on mode"},
					"category": map[string]any{"type": "string", "description": "Category (filter mode) or tag fallback"},
					"sort":     map[string]any{"type": "string", "description": "Sort order (o), e.g. mr / mv / mp / tf"},
					"period":   map[string]any{"type": "string", "description": "Leaderboard period: H24, D7, D30"},
					"page":     map[string]any{"type": "integer", "description": "1-based page number"},
				},
			},
		},
		{
			"name":        "keeper_manga_detail",
			"description": "Get comic detail (metadata, tags and chapter list with download flags) from a source.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"source", "comic_id"},
				"properties": map[string]any{
					"source":   map[string]any{"type": "string"},
					"comic_id": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "keeper_manga_library_list",
			"description": "List locally saved manga favorites with optional category, source and text filters.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"category": map[string]any{"type": "string", "description": "Category id, e.g. cat_uncategorized"},
					"source":   map[string]any{"type": "string"},
					"query":    map[string]any{"type": "string", "description": "Title/author text search"},
					"page":     map[string]any{"type": "integer"},
					"limit":    map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "keeper_manga_library_save",
			"description": "Save a comic into the local library (POST favorites), or only rewrite its categories when categories_only is true (PUT .../categories).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"source", "comic_id"},
				"properties": map[string]any{
					"source":                   map[string]any{"type": "string"},
					"comic_id":                 map[string]any{"type": "string"},
					"title":                    map[string]any{"type": "string"},
					"author":                   map[string]any{"type": "string"},
					"tags":                     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"cover_url":                map[string]any{"type": "string"},
					"category_ids":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"keep_existing_categories": map[string]any{"type": "boolean", "description": "Preserve already-curated categories on update"},
					"categories_only":          map[string]any{"type": "boolean", "description": "Only update categories of an existing favorite"},
				},
			},
		},
		{
			"name":        "keeper_manga_library_sync",
			"description": "Sync remote account favorites into the local library. incremental stops after N already-known comics; full walks up to max_pages.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"source"},
				"properties": map[string]any{
					"source":           map[string]any{"type": "string"},
					"mode":             map[string]any{"type": "string", "enum": []string{"incremental", "full"}, "description": "Defaults to incremental"},
					"start_page":       map[string]any{"type": "integer"},
					"max_pages":        map[string]any{"type": "integer", "description": "Defaults to 15 (pica incremental) / 25"},
					"stop_after_known": map[string]any{"type": "integer", "description": "Watermark; defaults to 10 in incremental mode"},
				},
			},
		},
		{
			"name":        "keeper_manga_download",
			"description": "Start offline chapter download(s) with source + comic_id + chapter_id/chapters, or poll an existing job when job_id is given.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source":     map[string]any{"type": "string"},
					"comic_id":   map[string]any{"type": "string"},
					"chapter_id": map[string]any{"type": "string", "description": "Single chapter id to download"},
					"chapters":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Multiple chapter ids"},
					"title":      map[string]any{"type": "string", "description": "Comic title stored with the download"},
					"cover_url":  map[string]any{"type": "string"},
					"job_id":     map[string]any{"type": "string", "description": "Poll this download job instead of starting one"},
				},
			},
		},
		{
			"name":        "mek_fleet_overview",
			"description": "Return the unified MEK Fleet overview: all nodes (with paths/constraints/live metrics), multi-node services, .mek domains, 3-tier storage quotas, toolchains, cross-device projects, and watchdog status.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_fleet_nodes",
			"description": "List all registered Linux/router/Windows/Android/IoT/external nodes with hardware specs, standardized paths, constraints (e.g., lab3090 zero-touch, mr3000d flash protection), and live telemetry.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_fleet_services",
			"description": "List all registered multi-node services (always-on, on-demand, infra, deprecated) with live active state, ports, web URLs, and paths.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_fleet_service_logs",
			"description": "Fetch recent logs for a managed service by service ID.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":    map[string]any{"type": "string", "description": "Service ID from services.toml"},
					"lines": map[string]any{"type": "integer", "description": "Number of tail lines (10-500, default 80)"},
				},
			},
		},
		{
			"name":        "mek_fleet_domains",
			"description": "List all unified .mek semantic domain records and hub IP.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_fleet_projects",
			"description": "List cross-device development projects with source paths per node, linked toolchains, target hardware nodes, services, and storage namespaces.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_fleet_toolchains",
			"description": "List registered cross-compile toolchains, EDA suites, container compilers, and language runtimes with bin_dir/activate_cmd/run_prefix.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_fleet_manifest",
			"description": "Read the auto-generated global environment handbook (/srv/mek/MANIFEST.md) containing all fleet specs, paths, shared services, and hard red lines.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_storage_overview",
			"description": "Inspect the unified 3-Tier Public Storage Gateway (Tier 0 Hub SSD, Tier 1 NAS /mnt/nas/mek-archive, Tier 2 BaiduPCS /MekInfra) live capacity, rules, and backup jobs.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "mek_storage_list",
			"description": "List stored objects in a validated namespace on Tier 0 (SSD), Tier 1 (NAS), or Tier 2 (BaiduPCS).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"namespace"},
				"properties": map[string]any{
					"tier":      map[string]any{"type": "integer", "enum": []int{0, 1, 2}, "description": "0=SSD, 1=NAS, 2=BaiduPCS"},
					"namespace": map[string]any{"type": "string", "description": "Validated namespace ID (e.g. keeper, routers, minecraft)"},
				},
			},
		},
		{
			"name":        "mek_storage_put",
			"description": "Upload a local file to the MEK unified 3-tier storage gateway (Tier 0 SSD, Tier 1 NAS /mnt/nas/mek-archive/namespaces/<ns>, or Tier 2 BaiduPCS /MekInfra/namespaces/<ns>) with SHA256 verification.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"tier", "namespace", "source_path"},
				"properties": map[string]any{
					"tier":        map[string]any{"type": "integer", "enum": []int{0, 1, 2}},
					"namespace":   map[string]any{"type": "string"},
					"source_path": map[string]any{"type": "string", "description": "Absolute local file path to store"},
					"name":        map[string]any{"type": "string", "description": "Optional object name (defaults to file basename)"},
				},
			},
		},
		{
			"name":        "mek_storage_fetch",
			"description": "Download/restore an object from Tier 0/1/2 of the MEK unified storage gateway to a local destination path with SHA256 verification.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"tier", "namespace", "name", "dest_path"},
				"properties": map[string]any{
					"tier":      map[string]any{"type": "integer", "enum": []int{0, 1, 2}},
					"namespace": map[string]any{"type": "string"},
					"name":      map[string]any{"type": "string"},
					"dest_path": map[string]any{"type": "string", "description": "Absolute local destination path"},
				},
			},
		},
	}
}

// toolCallTimeout bounds one MCP tool call. Manga sync fans out over many proxied upstream
// requests (a 15-page PicACG pass is rate limited to ~1.1s per request), so 25s was too tight.
const toolCallTimeout = 60 * time.Second

func callTool(ctx context.Context, cli *client.Client, name string, args map[string]any) (string, error) {
	tCtx, cancel := context.WithTimeout(ctx, toolCallTimeout)
	defer cancel()

	strArg := func(k string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return ""
	}
	intArg := func(k string) string {
		if v, ok := args[k].(float64); ok {
			return strconv.FormatInt(int64(v), 10)
		}
		return ""
	}
	optInt := func(k string) (int, bool) {
		if v, ok := args[k].(float64); ok {
			return int(v), true
		}
		return 0, false
	}
	boolArg := func(k string) bool {
		v, _ := args[k].(bool)
		return v
	}
	stringList := func(k string) []string {
		raw, ok := args[k].([]any)
		if !ok {
			return nil
		}
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}

	switch name {
	case "keeper_status":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/status", nil, nil)
		return string(b), err
	case "keeper_query_summary":
		q := url.Values{}
		if v := strArg("from"); v != "" {
			q.Set("from", v)
		}
		if v := strArg("to"); v != "" {
			q.Set("to", v)
		}
		if v := strArg("group_by"); v != "" {
			q.Set("group_by", v)
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/query/summary", q, nil)
		return string(b), err
	case "keeper_query_timeline":
		q := url.Values{}
		if v := strArg("from"); v != "" {
			q.Set("from", v)
		}
		if v := strArg("to"); v != "" {
			q.Set("to", v)
		}
		if v := intArg("merge_gap_sec"); v != "" {
			q.Set("merge_gap_sec", v)
		}
		if v := intArg("min_duration_sec"); v != "" {
			q.Set("min_duration_sec", v)
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/query/timeline", q, nil)
		return string(b), err
	case "keeper_query_assets":
		q := url.Values{}
		if v := strArg("kind"); v != "" {
			q.Set("kind", v)
		}
		if v := strArg("from"); v != "" {
			q.Set("from", v)
		}
		if v := strArg("to"); v != "" {
			q.Set("to", v)
		}
		if v := intArg("limit"); v != "" {
			q.Set("limit", v)
		}
		if v, ok := args["with_annotations"].(bool); ok && v {
			q.Set("with_annotations", "true")
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/query/assets", q, nil)
		return string(b), err
	case "keeper_journal_add":
		b, _, err := cli.DoJSON(tCtx, http.MethodPost, "/api/v1/journal", nil, args)
		return string(b), err
	case "keeper_annotate":
		payload := map[string]any{
			"target_type": strArg("target_type"),
			"target_id":   strArg("target_id"),
			"kind":        strArg("kind"),
			"content":     strArg("content"),
			"created_by":  "agent",
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodPost, "/api/v1/annotations", nil, payload)
		return string(b), err
	case "keeper_manga_sources":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/manga/sources", nil, nil)
		return string(b), err
	case "keeper_manga_categories":
		if name := strings.TrimSpace(strArg("create_name")); name != "" {
			b, _, err := cli.DoJSON(tCtx, http.MethodPost, "/api/v1/manga/library/categories", nil, map[string]any{"name": name})
			return string(b), err
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/manga/library/categories", nil, nil)
		return string(b), err
	case "keeper_manga_search":
		src := strings.TrimSpace(strArg("source"))
		if src == "" {
			return "", fmt.Errorf("source is required")
		}
		srcPath := "/api/v1/manga/sources/" + url.PathEscape(src)
		mode := strings.ToLower(strings.TrimSpace(strArg("mode")))
		if mode == "" {
			mode = "keyword"
		}
		sortOrder := strings.TrimSpace(strArg("sort"))
		q := url.Values{}
		var path string
		switch mode {
		case "keyword":
			keyword := strings.TrimSpace(strArg("query"))
			if keyword == "" {
				return "", fmt.Errorf("query is required when mode=keyword")
			}
			path = srcPath + "/search"
			q.Set("q", keyword)
			if sortOrder != "" {
				q.Set("o", sortOrder)
			}
		case "tag", "author", "filter":
			path = srcPath + "/filter"
			key, label := "t", "query (tag)"
			value := strings.TrimSpace(strArg("query"))
			switch mode {
			case "author":
				key, label = "a", "query (author)"
			case "filter":
				key, label = "c", "category"
				if c := strings.TrimSpace(strArg("category")); c != "" {
					value = c
				}
			default:
				if value == "" {
					value = strings.TrimSpace(strArg("category"))
				}
			}
			if value == "" {
				return "", fmt.Errorf("%s is required when mode=%s", label, mode)
			}
			q.Set(key, value)
			if sortOrder != "" {
				q.Set("o", sortOrder)
			}
		case "leaderboard":
			path = srcPath + "/leaderboard"
			tt := strings.TrimSpace(strArg("period"))
			if tt == "" {
				tt = sortOrder
			}
			if tt != "" {
				q.Set("tt", tt)
			}
		case "random":
			path = srcPath + "/random"
		default:
			return "", fmt.Errorf(`mode must be one of "keyword", "tag", "author", "filter", "leaderboard", "random"`)
		}
		if page := intArg("page"); page != "" && mode != "leaderboard" && mode != "random" {
			q.Set("page", page)
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, path, q, nil)
		return string(b), err
	case "keeper_manga_detail":
		src := strings.TrimSpace(strArg("source"))
		comicID := strings.TrimSpace(strArg("comic_id"))
		if src == "" || comicID == "" {
			return "", fmt.Errorf("source and comic_id are required")
		}
		path := "/api/v1/manga/sources/" + url.PathEscape(src) + "/comics/" + url.PathEscape(comicID)
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, path, nil, nil)
		return string(b), err
	case "keeper_manga_library_list":
		q := url.Values{}
		if v := strings.TrimSpace(strArg("category")); v != "" {
			q.Set("category", v)
		}
		if v := strings.TrimSpace(strArg("source")); v != "" {
			q.Set("source", v)
		}
		if v := strings.TrimSpace(strArg("query")); v != "" {
			q.Set("q", v)
		}
		if v := intArg("page"); v != "" {
			q.Set("page", v)
		}
		if v := intArg("limit"); v != "" {
			q.Set("limit", v)
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/manga/library/favorites", q, nil)
		return string(b), err
	case "keeper_manga_library_save":
		src := strings.TrimSpace(strArg("source"))
		comicID := strings.TrimSpace(strArg("comic_id"))
		if src == "" || comicID == "" {
			return "", fmt.Errorf("source and comic_id are required")
		}
		categoryIDs := stringList("category_ids")
		if boolArg("categories_only") {
			path := "/api/v1/manga/library/favorites/" + url.PathEscape(src) + "/" + url.PathEscape(comicID) + "/categories"
			b, _, err := cli.DoJSON(tCtx, http.MethodPut, path, nil, map[string]any{"category_ids": categoryIDs})
			return string(b), err
		}
		payload := map[string]any{
			"source_id":                src,
			"comic_id":                 comicID,
			"title":                    strArg("title"),
			"author":                   strArg("author"),
			"cover_url":                strArg("cover_url"),
			"category_ids":             categoryIDs,
			"keep_existing_categories": boolArg("keep_existing_categories"),
		}
		if tags := stringList("tags"); len(tags) > 0 {
			payload["tags"] = tags
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodPost, "/api/v1/manga/library/favorites", nil, payload)
		return string(b), err
	case "keeper_manga_library_sync":
		src := strings.TrimSpace(strArg("source"))
		if src == "" {
			return "", fmt.Errorf("source is required")
		}
		payload := map[string]any{}
		if mode := strings.ToLower(strings.TrimSpace(strArg("mode"))); mode != "" {
			payload["mode"] = mode
		}
		if v, ok := optInt("start_page"); ok {
			payload["start_page"] = v
		}
		if v, ok := optInt("max_pages"); ok {
			payload["max_pages"] = v
		}
		if v, ok := optInt("stop_after_known"); ok {
			payload["stop_after_known"] = v
		}
		path := "/api/v1/manga/library/sync/" + url.PathEscape(src)
		b, _, err := cli.DoJSON(tCtx, http.MethodPost, path, nil, payload)
		return string(b), err
	case "keeper_manga_download":
		if jobID := strings.TrimSpace(strArg("job_id")); jobID != "" {
			b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/manga/download-jobs/"+url.PathEscape(jobID), nil, nil)
			return string(b), err
		}
		src := strings.TrimSpace(strArg("source"))
		comicID := strings.TrimSpace(strArg("comic_id"))
		if src == "" || comicID == "" {
			return "", fmt.Errorf("source and comic_id are required to start a download (or pass job_id to poll a job)")
		}
		chapters := stringList("chapters")
		if chapterID := strings.TrimSpace(strArg("chapter_id")); chapterID != "" {
			chapters = append([]string{chapterID}, chapters...)
		}
		if len(chapters) == 0 {
			return "", fmt.Errorf("chapter_id or chapters is required to start a download (or pass job_id to poll a job)")
		}
		title := strings.TrimSpace(strArg("title"))
		coverURL := strings.TrimSpace(strArg("cover_url"))
		jobs := make([]string, 0, len(chapters))
		for _, chapterID := range chapters {
			path := "/api/v1/manga/downloads/" + url.PathEscape(src) + "/" + url.PathEscape(chapterID)
			payload := map[string]any{"comic_id": comicID}
			if title != "" {
				payload["comic_title"] = title
			}
			if coverURL != "" {
				payload["cover_url"] = coverURL
			}
			b, _, err := cli.DoJSON(tCtx, http.MethodPost, path, nil, payload)
			if err != nil {
				return "", err
			}
			jobs = append(jobs, string(b))
		}
		if len(jobs) == 1 {
			return jobs[0], nil
		}
		return "[" + strings.Join(jobs, ",") + "]", nil
	case "mek_fleet_overview":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/overview", nil, nil)
		return string(b), err
	case "mek_fleet_nodes":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/nodes", nil, nil)
		return string(b), err
	case "mek_fleet_services":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/services", nil, nil)
		return string(b), err
	case "mek_fleet_service_logs":
		id := strings.TrimSpace(strArg("id"))
		if id == "" {
			return "", fmt.Errorf("id is required")
		}
		q := url.Values{}
		if v := intArg("lines"); v != "" {
			q.Set("lines", v)
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/services/"+url.PathEscape(id)+"/logs", q, nil)
		return string(b), err
	case "mek_fleet_domains":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/domains", nil, nil)
		return string(b), err
	case "mek_fleet_projects":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/projects", nil, nil)
		return string(b), err
	case "mek_fleet_toolchains":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/toolchains", nil, nil)
		return string(b), err
	case "mek_fleet_manifest":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/fleet/manifest", nil, nil)
		return string(b), err
	case "mek_storage_overview":
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/storage/overview", nil, nil)
		return string(b), err
	case "mek_storage_list":
		ns := strings.TrimSpace(strArg("namespace"))
		if ns == "" {
			return "", fmt.Errorf("namespace is required")
		}
		tier := "0"
		if v := intArg("tier"); v != "" {
			tier = v
		}
		q := url.Values{"tier": {tier}, "namespace": {ns}}
		b, _, err := cli.DoJSON(tCtx, http.MethodGet, "/api/v1/storage/list", q, nil)
		return string(b), err
	case "mek_storage_put":
		tier, _ := optInt("tier")
		ns := strings.TrimSpace(strArg("namespace"))
		src := strings.TrimSpace(strArg("source_path"))
		if ns == "" || src == "" {
			return "", fmt.Errorf("namespace and source_path are required")
		}
		name := strings.TrimSpace(strArg("name"))
		if name == "" {
			parts := strings.Split(src, "/")
			name = parts[len(parts)-1]
		}
		payload := map[string]any{
			"tier":          tier,
			"namespace":     ns,
			"source_path":   src,
			"name":          name,
			"verify_sha256": true,
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodPost, "/api/v1/storage/put", nil, payload)
		return string(b), err
	case "mek_storage_fetch":
		tier, _ := optInt("tier")
		ns := strings.TrimSpace(strArg("namespace"))
		name := strings.TrimSpace(strArg("name"))
		dest := strings.TrimSpace(strArg("dest_path"))
		if ns == "" || name == "" || dest == "" {
			return "", fmt.Errorf("namespace, name and dest_path are required")
		}
		payload := map[string]any{
			"tier":      tier,
			"namespace": ns,
			"name":      name,
			"dest_path": dest,
		}
		b, _, err := cli.DoJSON(tCtx, http.MethodPost, "/api/v1/storage/fetch", nil, payload)
		return string(b), err
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}
