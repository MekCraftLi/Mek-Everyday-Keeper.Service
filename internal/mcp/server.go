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
	}
}

func callTool(ctx context.Context, cli *client.Client, name string, args map[string]any) (string, error) {
	tCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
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
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}
