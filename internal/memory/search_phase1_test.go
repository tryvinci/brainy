package memory

import (
	"context"
	"testing"
	"time"
)

type phase1MockStore struct {
	*memoryStoreFake
	embedLimitSeen int
	embedScores    map[string]float64
	batchCalls     int
	getMemoryCalls int
	rankedRecords  []MemoryRecord
	rankedMap      map[string]float64
	corpusLimit    int
}

func (m *phase1MockStore) SearchByEmbedding(_ context.Context, _, _ string, _ []float32, limit int) (map[string]float64, error) {
	m.embedLimitSeen = limit
	return m.embedScores, nil
}

func (m *phase1MockStore) GetMemoriesByIDs(_ context.Context, _, _ string, ids []string) (map[string]MemoryRecord, error) {
	m.batchCalls++
	out := make(map[string]MemoryRecord, len(ids))
	for _, id := range ids {
		if rec, ok := m.memoryStoreFake.records[id]; ok {
			out[id] = rec
		}
	}
	return out, nil
}

func (m *phase1MockStore) GetMemory(ctx context.Context, tenantID, subjectID, memoryID string) (MemoryRecord, error) {
	m.getMemoryCalls++
	return m.memoryStoreFake.GetMemory(ctx, tenantID, subjectID, memoryID)
}

func (m *phase1MockStore) ListMemoriesLimited(ctx context.Context, tenantID, subjectID string, includeSuperseded bool, limit int) ([]MemoryRecord, error) {
	all, err := m.memoryStoreFake.ListMemories(ctx, tenantID, subjectID, includeSuperseded)
	if err != nil {
		return nil, err
	}
	capN := limit
	if m.corpusLimit > 0 && m.corpusLimit < capN {
		capN = m.corpusLimit
	}
	if len(all) > capN {
		return all[:capN], nil
	}
	return all, nil
}

func (m *phase1MockStore) SearchMemoriesRanked(_ context.Context, _, _ string, _ []string, _ int, _ bool) ([]MemoryRecord, map[string]float64, error) {
	return m.rankedRecords, m.rankedMap, nil
}

// memoryStoreFake is a minimal in-memory Store for phase1MockStore.
type memoryStoreFake struct {
	records map[string]MemoryRecord
	order   []string
}

func newMemoryStoreFake(recs ...MemoryRecord) *memoryStoreFake {
	f := &memoryStoreFake{records: make(map[string]MemoryRecord, len(recs))}
	for _, r := range recs {
		f.records[r.MemoryID] = r
		f.order = append(f.order, r.MemoryID)
	}
	return f
}

func (f *memoryStoreFake) UpsertMemory(_ context.Context, record MemoryRecord) (StoreUpsertResult, error) {
	f.records[record.MemoryID] = record
	return StoreUpsertResult{Record: record, State: "created"}, nil
}

func (f *memoryStoreFake) GetMemory(_ context.Context, _, _, memoryID string) (MemoryRecord, error) {
	rec, ok := f.records[memoryID]
	if !ok {
		return MemoryRecord{}, ErrMemoryNotFound
	}
	return rec, nil
}

func (f *memoryStoreFake) ListActiveMemories(ctx context.Context, tenantID, subjectID string) ([]MemoryRecord, error) {
	return f.ListMemories(ctx, tenantID, subjectID, false)
}

func (f *memoryStoreFake) ListMemories(_ context.Context, _, _ string, _ bool) ([]MemoryRecord, error) {
	out := make([]MemoryRecord, 0, len(f.order))
	for _, id := range f.order {
		out = append(out, f.records[id])
	}
	return out, nil
}

func (f *memoryStoreFake) SearchActiveMemories(ctx context.Context, tenantID, subjectID string, patterns []string, limit int) ([]MemoryRecord, error) {
	return f.SearchMemories(ctx, tenantID, subjectID, patterns, limit, false)
}

func (f *memoryStoreFake) SearchMemories(_ context.Context, _, _ string, _ []string, _ int, _ bool) ([]MemoryRecord, error) {
	return nil, nil
}

func (f *memoryStoreFake) SuppressMemory(_ context.Context, _, _, _ string) error { return nil }
func (f *memoryStoreFake) MarkSuperseded(_ context.Context, _, _, _ string) error { return nil }
func (f *memoryStoreFake) CorrectMemory(_ context.Context, _, _, _, _, _ string) (MemoryRecord, error) {
	return MemoryRecord{}, nil
}
func (f *memoryStoreFake) EnqueueIngestJob(_ context.Context, _, _, _ string, _ IngestRequest) (EnqueueResult, error) {
	return EnqueueResult{}, nil
}
func (f *memoryStoreFake) ClaimNextExtractionJob(_ context.Context) (ExtractionJob, bool, error) {
	return ExtractionJob{}, false, nil
}
func (f *memoryStoreFake) CompleteExtractionJob(_ context.Context, _, _ string) error { return nil }
func (f *memoryStoreFake) FailExtractionJob(_ context.Context, _, _, _ string) error  { return nil }

func TestDenseAdmitRunsWithCorpusAndUsesOverfetchLimitAndBatchGet(t *testing.T) {
	now := time.Now().UTC()
	recentRec := MemoryRecord{
		MemoryID:       "mem_recent",
		TenantID:       "t1",
		SubjectID:      "u1",
		Kind:           KindFact,
		Content:        "Alex plays tennis on weekends.",
		Status:         StatusActive,
		LifecycleState: LifecycleActive,
		Confidence:     0.9,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	oldDenseRec := MemoryRecord{
		MemoryID:       "mem_old_dense",
		TenantID:       "t1",
		SubjectID:      "u1",
		Kind:           KindFact,
		Content:        "Alex restores vintage sailboats in Maine.",
		Status:         StatusActive,
		LifecycleState: LifecycleActive,
		Confidence:     0.9,
		CreatedAt:      now.Add(-90 * 24 * time.Hour),
		UpdatedAt:      now.Add(-90 * 24 * time.Hour),
	}

	// corpusLimit=1 ensures mem_old_dense is NOT in allMemories even when needCorpus=true.
	store := &phase1MockStore{
		memoryStoreFake: newMemoryStoreFake(recentRec, oldDenseRec),
		corpusLimit:     1,
		embedScores: map[string]float64{
			"mem_old_dense": 0.92,
		},
	}
	svc := NewService(store)

	// List query forces needCorpus=true; Limit=200 sets overfetch=200.
	resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "What hobbies does Alex enjoy?", SearchOptions{Limit: 200})
	if err != nil {
		t.Fatalf("SearchOpt failed: %v", err)
	}
	if store.embedLimitSeen != 200 {
		t.Fatalf("expected SearchByEmbedding limit=200 (overfetch), got %d", store.embedLimitSeen)
	}
	if store.batchCalls == 0 {
		t.Fatalf("expected batched GetMemoriesByIDs call, got 0")
	}
	if store.getMemoryCalls != 0 {
		t.Fatalf("expected 0 N+1 GetMemory calls when BatchMemoryGetter is supported, got %d", store.getMemoryCalls)
	}
	if resp.Trace == nil || resp.Trace.DenseAdmitted != 1 {
		t.Fatalf("expected DenseAdmitted=1 despite needCorpus=true, got trace=%+v", resp.Trace)
	}
	foundOld := false
	for _, r := range resp.Results {
		if r.MemoryID == "mem_old_dense" {
			foundOld = true
			break
		}
	}
	if !foundOld {
		t.Fatalf("expected mem_old_dense in results, got %+v", resp.Results)
	}
}

func TestEmptyLexRanksFallsBackToCoverageNotZeroBM25(t *testing.T) {
	now := time.Now().UTC()
	rec := MemoryRecord{
		MemoryID:       "mem_ilike",
		TenantID:       "t1",
		SubjectID:      "u1",
		Kind:           KindFact,
		Content:        "Jordan builds handmade ceramic pottery bowls.",
		Status:         StatusActive,
		LifecycleState: LifecycleActive,
		Confidence:     0.9,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	for name, rankMap := range map[string]map[string]float64{
		"nil_map":   nil,
		"empty_map": {},
	} {
		t.Run(name, func(t *testing.T) {
			store := &phase1MockStore{
				memoryStoreFake: newMemoryStoreFake(rec),
				rankedRecords:   []MemoryRecord{rec},
				rankedMap:       rankMap,
			}
			svc := NewService(store)
			resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "ceramic pottery", SearchOptions{Limit: 10})
			if err != nil {
				t.Fatalf("SearchOpt failed: %v", err)
			}
			if len(resp.Results) == 0 {
				t.Fatal("expected at least 1 result")
			}
			exp := resp.Results[0].Explain
			if exp["lexical_channel"] != "coverage" {
				t.Fatalf("expected lexical_channel=coverage when lexRanks empty, got %v", exp["lexical_channel"])
			}
			bm25, _ := exp["signal_bm25"].(float64)
			if bm25 <= 0 {
				t.Fatalf("expected non-zero signal_bm25 from coverage fallback, got %v (explain=%v)", bm25, exp)
			}
		})
	}
}
