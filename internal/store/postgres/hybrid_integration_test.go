package postgres

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"

	"brainy/internal/memory"
)

// TestBM25AndSessionEpisodes covers the two store calls the hybrid search path
// adds: the IDF-weighted lexical channel and the per-session turn lookup.
func TestBM25AndSessionEpisodes(t *testing.T) {
	t.Setenv("LANG", "C")
	t.Setenv("LC_ALL", "C")
	ctx := context.Background()
	port := randomPort(417)
	root := t.TempDir()
	postgres := embeddedpostgres.NewDatabase(
		embeddedpostgres.DefaultConfig().
			Port(port).
			Username("brainy").
			Password("brainy").
			Database("brainy").
			Version(embeddedpostgres.V17).
			RuntimePath(filepath.Join(root, "runtime")).
			DataPath(filepath.Join(root, "data")).
			BinariesPath(filepath.Join(root, "binaries")),
	)
	if err := postgres.Start(); err != nil {
		t.Fatalf("embedded postgres unavailable: %v", err)
	}
	defer func() { _ = postgres.Stop() }()

	store, err := New(ctx, dsn(port))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.ApplyMigrations(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	mk := func(id, subject, content, session string, turn bool) memory.MemoryRecord {
		rec := memory.MemoryRecord{
			MemoryID:          id,
			TenantID:          "t1",
			SubjectID:         subject,
			Kind:              memory.KindFact,
			Content:           content,
			SourceText:        content,
			SourceType:        "conversation",
			DedupeKey:         memory.DedupeKey("t1", subject, id, content),
			Status:            memory.StatusActive,
			Confidence:        0.9,
			ExtractionVersion: "test",
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if session != "" {
			rec.Metadata = map[string]any{"session_id": session}
		}
		if turn {
			rec.Primitive = memory.PrimitiveEpisode
		}
		return rec
	}
	recs := []memory.MemoryRecord{
		// "ana" is in every memory of the subject, so it carries almost no weight.
		mk("m_rare", "u1", "Ana adopted a greyhound.", "s1", true),
		mk("m_common1", "u1", "Ana likes tea.", "s1", true),
		mk("m_common2", "u1", "Ana walks to work.", "s2", true),
		mk("m_common3", "u1", "Ana reads at night.", "", false),
		mk("m_fact_s1", "u1", "Ana owns a dog.", "s1", false),
		// Same rare word, different subject: must never leak across subjects.
		mk("m_other_subject", "u2", "Ben adopted a greyhound too.", "s1", true),
	}
	for _, r := range recs {
		if _, err := store.UpsertMemory(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	got, scores, err := store.SearchMemoriesBM25(ctx, "t1", "u1", []string{"%ana%", "%greyhound%"}, 10, false)
	if err != nil {
		t.Fatalf("SearchMemoriesBM25: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("every u1 memory matches at least one term; got %d", len(got))
	}
	if got[0].MemoryID != "m_rare" {
		t.Fatalf("the memory holding the rare term must rank first, got %s", got[0].MemoryID)
	}
	if scores["m_rare"] <= scores["m_common1"] {
		t.Fatalf("rare-term score %v should exceed common-term score %v", scores["m_rare"], scores["m_common1"])
	}
	for _, r := range got {
		if r.SubjectID != "u1" {
			t.Fatalf("lexical search leaked subject %s", r.SubjectID)
		}
	}

	if none, _, err := store.SearchMemoriesBM25(ctx, "t1", "u1", []string{"%zzzunknown%"}, 10, false); err != nil || len(none) != 0 {
		t.Fatalf("an unmatched term returns nothing: %d %v", len(none), err)
	}
	if limited, _, err := store.SearchMemoriesBM25(ctx, "t1", "u1", []string{"%ana%"}, 2, false); err != nil || len(limited) != 2 {
		t.Fatalf("limit not applied: %d %v", len(limited), err)
	}

	// A superseded memory leaves the current view and stays in the historical one.
	if err := store.MarkSuperseded(ctx, "t1", "u1", "m_rare"); err != nil {
		t.Fatal(err)
	}
	current, _, err := store.SearchMemoriesBM25(ctx, "t1", "u1", []string{"%greyhound%"}, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(current) != 0 {
		t.Fatalf("superseded memory visible in the current view: %+v", current)
	}
	historical, _, err := store.SearchMemoriesBM25(ctx, "t1", "u1", []string{"%greyhound%"}, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(historical) != 1 || historical[0].MemoryID != "m_rare" {
		t.Fatalf("historical view should still find the superseded memory: %+v", historical)
	}

	turns, err := store.ListSessionEpisodes(ctx, "t1", "u1", []string{"s1"}, 100)
	if err != nil {
		t.Fatalf("ListSessionEpisodes: %v", err)
	}
	ids := map[string]bool{}
	for _, r := range turns {
		ids[r.MemoryID] = true
	}
	// Only episodes of that session and subject: not the s1 fact, not s2, not u2.
	if len(ids) != 2 || !ids["m_rare"] || !ids["m_common1"] {
		t.Fatalf("unexpected session episodes: %v", ids)
	}
	if empty, err := store.ListSessionEpisodes(ctx, "t1", "u1", nil, 100); err != nil || len(empty) != 0 {
		t.Fatalf("no sessions means no rows: %d %v", len(empty), err)
	}
}
