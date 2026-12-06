package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	mcpProtocolVersion = "2024-11-05"
	serverName         = "brainy-mcp"
	serverVersion      = "0.2.0"
)

type mcpConfig struct {
	BaseURL        string
	APIKey         string
	DefaultTenant  string
	DefaultSubject string
	Client         *http.Client
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpServer struct {
	cfg mcpConfig
}

func newMCPServer(cfg mcpConfig) *mcpServer {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = "http://127.0.0.1:8080"
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 60 * time.Second}
	}
	return &mcpServer{cfg: cfg}
}

func main() {
	srv := newMCPServer(mcpConfig{
		BaseURL:        envOr("BRAINY_BASE_URL", "http://127.0.0.1:8080"),
		APIKey:         strings.TrimSpace(os.Getenv("BRAINY_API_KEY")),
		DefaultTenant:  strings.TrimSpace(os.Getenv("BRAINY_TENANT_ID")),
		DefaultSubject: strings.TrimSpace(os.Getenv("BRAINY_SUBJECT_ID")),
	})
	if err := srv.serve(context.Background(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "brainy-mcp error: %v\n", err)
		os.Exit(1)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func (s *mcpServer) serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		resp := s.handle(ctx, req)
		if resp == nil {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *mcpServer) handle(ctx context.Context, req rpcRequest) *rpcResponse {
	// Notifications have no ID and expect no response.
	if len(req.ID) == 0 && strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}
	switch req.Method {
	case "initialize":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{
					"name":    serverName,
					"version": serverVersion,
				},
			},
		}
	case "ping":
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return &rpcResponse{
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
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
			}
		}
		text, isErr := s.callTool(ctx, params.Name, params.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": text},
				},
				"isError": isErr,
			},
		}
	default:
		if len(req.ID) == 0 {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func (s *mcpServer) callTool(ctx context.Context, name string, args map[string]any) (string, bool) {
	if args == nil {
		args = map[string]any{}
	}
	tenant := firstStr(strArg(args, "tenant_id"), s.cfg.DefaultTenant)
	subject := firstStr(strArg(args, "subject_id"), s.cfg.DefaultSubject)

	switch name {
	case "brainy_ingest":
		path := "/ingest"
		if boolArg(args, "async") {
			path = "/ingest/async"
		}
		payload := map[string]any{
			"tenant_id":   tenant,
			"subject_id":  subject,
			"source_type": firstStr(strArg(args, "source_type"), "conversation"),
		}
		if v := strArg(args, "vertical"); v != "" {
			payload["vertical"] = v
		}
		if msgs, ok := args["messages"]; ok {
			payload["messages"] = msgs
		} else if content := strArg(args, "content"); content != "" {
			payload["messages"] = []map[string]string{{"role": firstStr(strArg(args, "role"), "user"), "content": content}}
		}
		if meta, ok := args["metadata"].(map[string]any); ok {
			payload["metadata"] = meta
		}
		return s.doJSON(ctx, http.MethodPost, path, nil, payload)

	case "brainy_search":
		q := url.Values{}
		q.Set("tenant_id", tenant)
		q.Set("subject_id", subject)
		q.Set("q", strArg(args, "query"))
		if v := strArg(args, "vertical"); v != "" {
			q.Set("vertical", v)
		}
		if limit := intArg(args, "limit"); limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		if boolArg(args, "include_historical") {
			q.Set("include_historical", "true")
		}
		if v := strArg(args, "search_mode"); v != "" {
			q.Set("mode", v)
		}
		return s.doJSON(ctx, http.MethodGet, "/memories/search", q, nil)

	case "brainy_recall":
		payload := map[string]any{
			"tenant_id":  tenant,
			"subject_id": subject,
			"q":          strArg(args, "query"),
			"mode":       firstStr(strArg(args, "mode"), "answer"),
		}
		if v := strArg(args, "vertical"); v != "" {
			payload["vertical"] = v
		}
		if v := strArg(args, "synthesis"); v != "" {
			payload["synthesis"] = v
		}
		if v := strArg(args, "view"); v != "" {
			payload["view"] = v
		}
		if v := strArg(args, "as_of"); v != "" {
			payload["as_of"] = v
		}
		if topK := intArg(args, "top_k"); topK > 0 {
			payload["top_k"] = topK
		}
		if boolArg(args, "expand_session_window") {
			payload["expand_session_window"] = true
		}
		return s.doJSON(ctx, http.MethodPost, "/recall", nil, payload)

	case "brainy_correct":
		id := strArg(args, "memory_id")
		q := url.Values{"tenant_id": {tenant}, "subject_id": {subject}}
		payload := map[string]any{
			"content": strArg(args, "content"),
		}
		if src := strArg(args, "source_text"); src != "" {
			payload["source_text"] = src
		}
		if rsn := strArg(args, "reason"); rsn != "" {
			payload["reason"] = rsn
		}
		return s.doJSON(ctx, http.MethodPost, "/memories/"+url.PathEscape(id)+"/correct", q, payload)

	case "brainy_suppress":
		id := strArg(args, "memory_id")
		q := url.Values{"tenant_id": {tenant}, "subject_id": {subject}}
		return s.doJSON(ctx, http.MethodPost, "/memories/"+url.PathEscape(id)+"/suppress", q, nil)

	case "brainy_supersede":
		id := strArg(args, "memory_id")
		q := url.Values{"tenant_id": {tenant}, "subject_id": {subject}}
		payload := map[string]any{
			"content": strArg(args, "content"),
		}
		if src := strArg(args, "source_text"); src != "" {
			payload["source_text"] = src
		}
		return s.doJSON(ctx, http.MethodPost, "/memories/"+url.PathEscape(id)+"/supersede", q, payload)

	default:
		return "unknown tool: " + name, true
	}
}

func (s *mcpServer) doJSON(ctx context.Context, method, path string, query url.Values, payload any) (string, bool) {
	endpoint := s.cfg.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return "marshal error: " + err.Error(), true
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return "request error: " + err.Error(), true
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	}
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return "http error: " + err.Error(), true
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "read error: " + err.Error(), true
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("brainy HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))), true
	}
	return strings.TrimSpace(string(respBody)), false
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "brainy_ingest",
			"description": "Ingest conversation turns or facts into Brainy memory (sync or async).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tenant_id":   map[string]any{"type": "string"},
					"subject_id":  map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string", "description": "Single message text to remember"},
					"role":        map[string]any{"type": "string", "description": "user or assistant (default user)"},
					"messages":    map[string]any{"type": "array", "description": "Optional multi-message array [{role, content}]"},
					"source_type": map[string]any{"type": "string", "description": "Default conversation"},
					"vertical":    map[string]any{"type": "string"},
					"async":       map[string]any{"type": "boolean"},
					"metadata":    map[string]any{"type": "object"},
				},
			},
		},
		{
			"name":        "brainy_search",
			"description": "Hybrid dense + lexical + entity search over Brainy memories.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"tenant_id":          map[string]any{"type": "string"},
					"subject_id":         map[string]any{"type": "string"},
					"query":              map[string]any{"type": "string"},
					"vertical":           map[string]any{"type": "string"},
					"limit":              map[string]any{"type": "integer"},
					"include_historical": map[string]any{"type": "boolean"},
					"search_mode":        map[string]any{"type": "string", "enum": []string{"hybrid", "legacy"}, "description": "hybrid = dense + BM25 rank fusion with neighbor turns. Defaults to the server setting."},
				},
			},
		},
		{
			"name":        "brainy_recall",
			"description": "Structured or grounded LLM-synthesized memory recall with provenance and bitemporal views.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"tenant_id":             map[string]any{"type": "string"},
					"subject_id":            map[string]any{"type": "string"},
					"query":                 map[string]any{"type": "string"},
					"mode":                  map[string]any{"type": "string", "enum": []string{"context", "enumerate", "answer"}},
					"synthesis":             map[string]any{"type": "string", "enum": []string{"auto", "structured", "llm", "reader"}, "description": "reader = hybrid retrieval plus one grounded model call over dated, speaker-attributed memories. Defaults to the server setting."},
					"view":                  map[string]any{"type": "string", "enum": []string{"current", "historical", "all"}},
					"as_of":                 map[string]any{"type": "string"},
					"top_k":                 map[string]any{"type": "integer"},
					"vertical":              map[string]any{"type": "string"},
					"expand_session_window": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "brainy_correct",
			"description": "Correct an existing Brainy memory in place with audit history.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"memory_id", "content"},
				"properties": map[string]any{
					"tenant_id":   map[string]any{"type": "string"},
					"subject_id":  map[string]any{"type": "string"},
					"memory_id":   map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"source_text": map[string]any{"type": "string"},
					"reason":      map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "brainy_suppress",
			"description": "Suppress (forget) a memory so it is excluded from default search and recall.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"memory_id"},
				"properties": map[string]any{
					"tenant_id":  map[string]any{"type": "string"},
					"subject_id": map[string]any{"type": "string"},
					"memory_id":  map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "brainy_supersede",
			"description": "Supersede a memory with a newer revision while keeping bitemporal lineage.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"memory_id", "content"},
				"properties": map[string]any{
					"tenant_id":   map[string]any{"type": "string"},
					"subject_id":  map[string]any{"type": "string"},
					"memory_id":   map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"source_text": map[string]any{"type": "string"},
				},
			},
		},
	}
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func boolArg(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func intArg(args map[string]any, key string) int {
	v, ok := args[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return 0
	}
}

func firstStr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
