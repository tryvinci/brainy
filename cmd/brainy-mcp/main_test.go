package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPInitializeListAndToolCall(t *testing.T) {
	var seenAuth, seenPath, seenLimit string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenPath = r.URL.Path
		seenLimit = r.URL.Query().Get("limit")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{"memory_id": "mem_1", "content": "Prefers concise replies"}},
		})
	}))
	defer backend.Close()

	srv := newMCPServer(mcpConfig{
		BaseURL:        backend.URL,
		APIKey:         "bk_live_test",
		DefaultTenant:  "acme",
		DefaultSubject: "user-1",
		Client:         backend.Client(),
	})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"brainy_search","arguments":{"query":"tone","limit":25}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("serve failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses (notification omitted), got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion"`) {
		t.Fatalf("expected initialize response, got %s", lines[0])
	}
	if !strings.Contains(lines[1], `"brainy_recall"`) || !strings.Contains(lines[1], `"brainy_supersede"`) {
		t.Fatalf("expected brainy tools in tools/list, got %s", lines[1])
	}
	if !strings.Contains(lines[2], `Prefers concise replies`) {
		t.Fatalf("expected search result in tools/call, got %s", lines[2])
	}
	if seenAuth != "Bearer bk_live_test" || seenPath != "/memories/search" || seenLimit != "25" {
		t.Fatalf("unexpected backend call: auth=%q path=%q limit=%q", seenAuth, seenPath, seenLimit)
	}
}
