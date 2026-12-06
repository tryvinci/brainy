package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"brainy/internal/embedding"
)

type atomSupersededMockStore struct {
	*memoryStoreFake
	atomIDs    []string
	superseded map[string]bool
}

func (s *atomSupersededMockStore) UpsertMemoryAtom(context.Context, string, string, string, string, string, *time.Time) error {
	return nil
}

func (s *atomSupersededMockStore) ListAtomMemoryIDs(context.Context, string, string, string, string, int) ([]string, error) {
	return s.atomIDs, nil
}

func (s *atomSupersededMockStore) MarkSuperseded(_ context.Context, _, _, memoryID string) error {
	if s.superseded == nil {
		s.superseded = map[string]bool{}
	}
	s.superseded[memoryID] = true
	return nil
}

func TestAutoSupersedePriorStateEntityScoped(t *testing.T) {
	t1 := time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2024, 3, 15, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2024, 5, 20, 0, 0, 0, 0, time.UTC)

	caseyOld := MemoryRecord{
		MemoryID:   "mem_casey_1",
		TenantID:   "t1",
		SubjectID:  "conv-1",
		Content:    "Casey works as a paramedic",
		ObservedAt: &t1,
		Metadata: map[string]any{
			"predicate":  PredicateOccupation,
			"value_norm": "paramedic",
			"subject":    "Casey",
			"entity_id":  CanonicalEntityID("t1", "conv-1", "Casey"),
		},
	}
	danaNew := MemoryRecord{
		MemoryID:   "mem_dana_1",
		TenantID:   "t1",
		SubjectID:  "conv-1",
		Content:    "Dana works as an architect",
		ObservedAt: &t2,
		Metadata: map[string]any{
			"predicate":  PredicateOccupation,
			"value_norm": "architect",
			"subject":    "Dana",
			"entity_id":  CanonicalEntityID("t1", "conv-1", "Dana"),
		},
	}
	caseyNew := MemoryRecord{
		MemoryID:   "mem_casey_2",
		TenantID:   "t1",
		SubjectID:  "conv-1",
		Content:    "Casey works as a surgeon",
		ObservedAt: &t3,
		Metadata: map[string]any{
			"predicate":  PredicateOccupation,
			"value_norm": "surgeon",
			"subject":    "Casey",
			"entity_id":  CanonicalEntityID("t1", "conv-1", "Casey"),
		},
	}

	store := &atomSupersededMockStore{
		memoryStoreFake: newMemoryStoreFake(caseyOld, danaNew, caseyNew),
		atomIDs:         []string{"mem_casey_1", "mem_dana_1"},
	}

	// Dana's occupation must NOT supersede Casey's occupation.
	if err := AutoSupersedePriorState(context.Background(), store, danaNew); err != nil {
		t.Fatal(err)
	}
	if store.superseded["mem_casey_1"] {
		t.Fatal("cross-entity supersession bug: Dana superseded Casey's occupation")
	}

	// Casey's newer occupation MUST supersede Casey's earlier occupation (and not Dana's).
	if err := AutoSupersedePriorState(context.Background(), store, caseyNew); err != nil {
		t.Fatal(err)
	}
	if !store.superseded["mem_casey_1"] {
		t.Fatal("expected Casey's older occupation to be superseded by Casey's newer occupation")
	}
	if store.superseded["mem_dana_1"] {
		t.Fatal("Casey must not supersede Dana's occupation")
	}
}

func TestWriteModeBitemporalSupersedesUpdatePreservesDelete(t *testing.T) {
	req := IngestRequest{
		SourceType: "conversation",
		Metadata:   map[string]any{"supersede_updates": true},
	}
	if got := WriteMutationModeOf(req); got != WriteModeBitemporal {
		t.Fatalf("expected WriteModeBitemporal, got %s", got)
	}

	upd := ExtractedMemory{
		Content: "Jordan drives a Toyota RAV4",
		Explain: map[string]any{
			"memory_event":     MemoryEventUpdate,
			"target_memory_id": "mem_honda",
		},
	}
	if !PrepareExtractedForPersist(&upd, WriteModeBitemporal) {
		t.Fatal("bitemporal UPDATE should persist")
	}
	if upd.Explain["supersedes_memory_id"] != "mem_honda" {
		t.Fatalf("expected supersedes_memory_id=mem_honda, got %#v", upd.Explain)
	}

	del := ExtractedMemory{
		Content: "Jordan sold the bike",
		Explain: map[string]any{
			"memory_event":     MemoryEventDelete,
			"target_memory_id": "mem_bike",
		},
	}
	if !PrepareExtractedForPersist(&del, WriteModeBitemporal) {
		t.Fatal("bitemporal DELETE must persist as ADD")
	}
	if MemoryEventOf(del) != MemoryEventAdd {
		t.Fatalf("expected ADD rewrite on DELETE, got %s", MemoryEventOf(del))
	}
}

type contextualSemanticMockStore struct {
	*phase1MockStore
	limitedCalled bool
	fullCalled    bool
}

func (s *contextualSemanticMockStore) ListMemoriesLimited(ctx context.Context, tenantID, subjectID string, includeSuperseded bool, limit int) ([]MemoryRecord, error) {
	s.limitedCalled = true
	return s.phase1MockStore.ListMemoriesLimited(ctx, tenantID, subjectID, includeSuperseded, limit)
}

func (s *contextualSemanticMockStore) ListActiveMemories(ctx context.Context, tenantID, subjectID string) ([]MemoryRecord, error) {
	s.fullCalled = true
	return s.phase1MockStore.ListActiveMemories(ctx, tenantID, subjectID)
}

func TestContextualExtractorBoundedAndSemanticRelatedWithIDs(t *testing.T) {
	now := time.Now().UTC()
	recent := MemoryRecord{MemoryID: "mem_r1", TenantID: "t1", SubjectID: "u1", Status: StatusActive, LifecycleState: LifecycleActive, Content: "User booked flights to Rome.", UpdatedAt: now}
	oldSemantic := MemoryRecord{MemoryID: "mem_old_car", TenantID: "t1", SubjectID: "u1", Status: StatusActive, LifecycleState: LifecycleActive, Content: "User drives a blue Honda Civic.", UpdatedAt: now.Add(-30 * 24 * time.Hour)}

	store := &contextualSemanticMockStore{
		phase1MockStore: &phase1MockStore{
			memoryStoreFake: newMemoryStoreFake(recent, oldSemantic),
			corpusLimit:     1,
			embedScores:     map[string]float64{"mem_old_car": 0.91},
		},
	}
	capExt := &captureExtractor{}
	ext := NewContextualExtractor(capExt, store).WithEmbedder(embedding.NewLocalEmbedder())
	_, err := ext.Extract(context.Background(), IngestRequest{
		TenantID:  "t1",
		SubjectID: "u1",
		Messages:  []Message{{Role: "user", Content: "I traded in my sedan for a new SUV today."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.limitedCalled || store.fullCalled {
		t.Fatalf("expected bounded ListMemoriesLimited (not unbounded ListActiveMemories): limited=%v full=%v", store.limitedCalled, store.fullCalled)
	}
	ctxBlock, _ := capExt.last.Metadata["extract_context"].(string)
	if !strings.Contains(ctxBlock, "[mem_old_car] User drives a blue Honda Civic.") {
		t.Fatalf("expected semantic related memory with [memory_id] tag in context block:\n%s", ctxBlock)
	}
}

type sessionWindowMockStore struct {
	*phase1MockStore
	sessionRows []MemoryRecord
}

func (s *sessionWindowMockStore) ListMemoriesBySessionIDs(_ context.Context, _, _ string, _ []string, _ bool, _ int) ([]MemoryRecord, error) {
	return s.sessionRows, nil
}

func TestCrossEncoderRerankerAndSessionWindowExpansion(t *testing.T) {
	rerankServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Documents []string `json:"documents"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		results := make([]map[string]any, len(req.Documents))
		for i, doc := range req.Documents {
			score := 0.1
			if strings.Contains(strings.ToLower(doc), "sourdough") {
				score = 0.98
			}
			results[i] = map[string]any{"index": i, "relevance_score": score}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer rerankServer.Close()

	now := time.Now().UTC()
	r1 := MemoryRecord{
		MemoryID: "mem_1", TenantID: "t1", SubjectID: "u1", Kind: KindFact,
		Content: "Jordan likes baking cakes every winter.", Status: StatusActive, LifecycleState: LifecycleActive,
		Confidence: 0.95, CreatedAt: now, UpdatedAt: now, Metadata: map[string]any{"session_id": "sess-7"},
	}
	r2 := MemoryRecord{
		MemoryID: "mem_2", TenantID: "t1", SubjectID: "u1", Kind: KindFact,
		Content: "Jordan ferments artisan sourdough loaves on Sundays.", Status: StatusActive, LifecycleState: LifecycleActive,
		Confidence: 0.70, CreatedAt: now, UpdatedAt: now, Metadata: map[string]any{"session_id": "sess-7"},
	}
	sibling := MemoryRecord{
		MemoryID: "mem_sib", TenantID: "t1", SubjectID: "u1", Kind: KindFact,
		Content: "Jordan bought a cast-iron Dutch oven for bread.", Status: StatusActive, LifecycleState: LifecycleActive,
		Confidence: 0.85, CreatedAt: now, UpdatedAt: now, Metadata: map[string]any{"session_id": "sess-7"},
	}

	store := &sessionWindowMockStore{
		phase1MockStore: &phase1MockStore{
			memoryStoreFake: newMemoryStoreFake(r1, r2),
			rankedRecords:   []MemoryRecord{r1, r2},
			rankedMap:       map[string]float64{"mem_1": 1.0, "mem_2": 0.4},
		},
		sessionRows: []MemoryRecord{sibling},
	}

	svc := NewService(store).WithReranker(NewHTTPReranker(RerankerConfig{
		BaseURL: rerankServer.URL,
		Model:   "bge-reranker-v2",
	}, rerankServer.Client()))

	resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "baking sourdough bread", SearchOptions{
		Limit:               10,
		ExpandSessionWindow: true,
	})
	if err != nil {
		t.Fatalf("SearchOpt: %v", err)
	}
	if resp.Trace == nil || !resp.Trace.Reranked {
		t.Fatalf("expected Trace.Reranked=true, got %+v", resp.Trace)
	}
	if resp.Results[0].MemoryID != "mem_2" {
		t.Fatalf("expected cross-encoder reranker to promote mem_2 to rank 0, got %s", resp.Results[0].MemoryID)
	}
	if resp.Trace.SessionWindowAdmitted != 1 {
		t.Fatalf("expected SessionWindowAdmitted=1, got %d", resp.Trace.SessionWindowAdmitted)
	}
	foundSibling := false
	for _, r := range resp.Results {
		if r.MemoryID == "mem_sib" {
			foundSibling = true
		}
	}
	if !foundSibling {
		t.Fatalf("expected sibling memory mem_sib from session window, got %+v", resp.Results)
	}
}

func TestRecallSynthesisModeAndLeftoverCoveringFlag(t *testing.T) {
	t.Setenv("BRAINY_RECALL_LLM", "")
	t.Setenv("BRAINY_LEFTOVER_COVERING", "false")
	if leftoverCoveringEnabled() {
		t.Fatal("expected BRAINY_LEFTOVER_COVERING=false to disable covering")
	}

	llmCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{
					"content": `{"answer":"Yes, likely enjoys outdoor trails","supporting_memory_ids":["mem_1"],"unresolved_targets":[],"abstain":false}`,
				}},
			},
		})
	}))
	defer server.Close()

	now := time.Now().UTC()
	rec := MemoryRecord{
		MemoryID: "mem_1", TenantID: "t1", SubjectID: "u1", Kind: KindFact,
		Content: "Alex hikes in national parks every month.", Status: StatusActive, LifecycleState: LifecycleActive,
		Confidence: 0.9, CreatedAt: now, UpdatedAt: now,
	}
	store := &phase1MockStore{
		memoryStoreFake: newMemoryStoreFake(rec),
		rankedRecords:   []MemoryRecord{rec},
		rankedMap:       map[string]float64{"mem_1": 1.0},
	}
	svc := NewService(store).WithHybridReader(HybridReaderConfig{
		BaseURL: server.URL,
		APIKey:  "test",
		Model:   "test-model",
	})

	// synthesis="structured" must NOT call LLM even when configured.
	_, err := svc.Recall(context.Background(), RecallRequest{
		TenantID: "t1", SubjectID: "u1", Query: "Would Alex enjoy a mountain trail?",
		Mode: "answer", Synthesis: "structured",
	})
	if err != nil {
		t.Fatal(err)
	}
	if llmCalls != 0 {
		t.Fatalf("expected 0 LLM calls for synthesis=structured, got %d", llmCalls)
	}

	// synthesis="llm" invokes grounded LLM synthesis even with BRAINY_RECALL_LLM unset.
	res, err := svc.Recall(context.Background(), RecallRequest{
		TenantID: "t1", SubjectID: "u1", Query: "Would Alex enjoy a mountain trail?",
		Mode: "answer", Synthesis: "llm", BudgetTokens: 4000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if llmCalls != 1 {
		t.Fatalf("expected 1 LLM call for synthesis=llm, got %d", llmCalls)
	}
	if !strings.Contains(res.Answer, "outdoor trails") {
		t.Fatalf("expected LLM synthesized answer, got %q", res.Answer)
	}
}
