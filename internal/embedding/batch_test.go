package embedding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestProviderEmbedderBatchSingleRequestAndOrdering(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode batch request: %v", err)
		}
		if len(req.Input) != 3 {
			t.Errorf("expected 3 inputs in batch, got %d", len(req.Input))
		}
		// Return out-of-order indexes to verify alignment by item.Index.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 2, "embedding": []float64{3.0, 0.0}},
				{"index": 0, "embedding": []float64{1.0, 0.0}},
				{"index": 1, "embedding": []float64{2.0, 0.0}},
			},
		})
	}))
	defer server.Close()

	emb := NewProviderEmbedder(ProviderConfig{
		BaseURL: server.URL,
		APIKey:  "test",
		Model:   "bge-base-en-v1.5",
		Strict:  true,
	}, server.Client())

	vecs, err := EmbedBatch(context.Background(), emb, []string{"first", "second", "third"})
	if err != nil {
		t.Fatalf("EmbedBatch failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 batched HTTP call, got %d", calls.Load())
	}
	if len(vecs) != 3 || vecs[0][0] != 1.0 || vecs[1][0] != 2.0 || vecs[2][0] != 3.0 {
		t.Fatalf("unexpected batch vector alignment: %#v", vecs)
	}
}
