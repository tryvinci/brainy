package memory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// hybridFakeStore gives the hybrid path a lexical channel, a dense channel,
// batch fetch and session turns over a fixed set of records.
type hybridFakeStore struct {
	*memoryStoreFake
	lexical    []string
	dense      map[string]float64
	bm25Calls  int
	sessionErr error
}

func (h *hybridFakeStore) SearchMemoriesBM25(_ context.Context, _, _ string, _ []string, _ int, _ bool) ([]MemoryRecord, map[string]float64, error) {
	h.bm25Calls++
	out := make([]MemoryRecord, 0, len(h.lexical))
	for _, id := range h.lexical {
		out = append(out, h.records[id])
	}
	return out, nil, nil
}

func (h *hybridFakeStore) SearchByEmbedding(_ context.Context, _, _ string, _ []float32, _ int) (map[string]float64, error) {
	return h.dense, nil
}

func (h *hybridFakeStore) GetMemoriesByIDs(_ context.Context, _, _ string, ids []string) (map[string]MemoryRecord, error) {
	out := make(map[string]MemoryRecord, len(ids))
	for _, id := range ids {
		if rec, ok := h.records[id]; ok {
			out[id] = rec
		}
	}
	return out, nil
}

func (h *hybridFakeStore) ListSessionEpisodes(_ context.Context, _, _ string, sessionIDs []string, _ int) ([]MemoryRecord, error) {
	if h.sessionErr != nil {
		return nil, h.sessionErr
	}
	want := map[string]struct{}{}
	for _, id := range sessionIDs {
		want[id] = struct{}{}
	}
	var out []MemoryRecord
	for _, id := range h.order {
		rec := h.records[id]
		if !IsTurnEpisodeRecord(rec) {
			continue
		}
		if _, ok := want[sessionIDOf(rec)]; ok {
			out = append(out, rec)
		}
	}
	return out, nil
}

func turnRecord(id, session, content string, seq int64, when time.Time) MemoryRecord {
	return MemoryRecord{
		MemoryID:          id,
		TenantID:          "t1",
		SubjectID:         "u1",
		Kind:              KindFact,
		Primitive:         PrimitiveEpisode,
		ExtractionVersion: turnEpisodeVersion,
		Content:           content,
		Status:            StatusActive,
		LifecycleState:    LifecycleActive,
		ObservedAt:        &when,
		Metadata: map[string]any{
			"session_id":    session,
			MetadataTurnSeq: itoa64(seq),
		},
	}
}

func factRecord(id, content string, when time.Time) MemoryRecord {
	return MemoryRecord{
		MemoryID:          id,
		TenantID:          "t1",
		SubjectID:         "u1",
		Kind:              KindFact,
		ExtractionVersion: providerExtractionVersion,
		Content:           content,
		Status:            StatusActive,
		LifecycleState:    LifecycleActive,
		ObservedAt:        &when,
	}
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func resultIDs(results []SearchResult) []string {
	out := make([]string, 0, len(results))
	for _, r := range results {
		out = append(out, r.MemoryID)
	}
	return out
}

func TestTurnEpisodesKeepSpeakerAndOrder(t *testing.T) {
	req := IngestRequest{
		TenantID:  "t1",
		SubjectID: "u1",
		Metadata:  map[string]any{"session_id": "s1", "retain_conversation_episodes": true},
		Messages: []Message{
			{Role: "user", Content: "Ana: I adopted a grey cat last weekend. Her name is Miso. She hides under the sofa."},
			{Role: "assistant", Content: "Ben: That's great! What made you pick her?"},
			{Role: "user", Content: "Ana: Thanks!"},
			{Role: "assistant", Content: "the shelter said she had waited the longest"},
		},
	}
	if !shouldRetainConversationEpisodes(req) {
		t.Skip("request shape does not retain episodes in this build")
	}
	got := TurnEpisodes(req, 1000)
	if len(got) != 3 {
		t.Fatalf("want 3 turn episodes (the bare acknowledgement is dropped), got %d: %+v", len(got), got)
	}
	// The whole message survives as one memory, attributed to its speaker.
	if !strings.HasPrefix(got[0].Content, "Ana: I adopted a grey cat") || !strings.Contains(got[0].Content, "hides under the sofa") {
		t.Fatalf("first turn was split or lost its speaker: %q", got[0].Content)
	}
	// An assistant-role turn that opens with a pleasantry is still a turn.
	if got[1].Explain[MetadataSpeaker] != "Ben" {
		t.Fatalf("speaker=%v", got[1].Explain[MetadataSpeaker])
	}
	// A turn with no name prefix is attributed to its role.
	if !strings.HasPrefix(got[2].Content, "assistant: ") {
		t.Fatalf("unprefixed turn not attributed: %q", got[2].Content)
	}
	if got[0].Explain[MetadataTurnSeq] != "1000" || got[1].Explain[MetadataTurnSeq] != "1001" || got[2].Explain[MetadataTurnSeq] != "1003" {
		t.Fatalf("turn_seq does not follow message order: %v %v %v", got[0].Explain[MetadataTurnSeq], got[1].Explain[MetadataTurnSeq], got[2].Explain[MetadataTurnSeq])
	}
	for _, m := range got {
		if !isTurnEpisode(m) {
			t.Fatalf("not marked as a turn episode: %+v", m.Explain)
		}
	}
}

func TestSplitSpeakerPrefix(t *testing.T) {
	cases := []struct{ in, speaker, body string }{
		{"Ana: I went hiking", "Ana", "I went hiking"},
		{"Mary Ann Lee: hello there", "Mary Ann Lee", "hello there"},
		{"note: remember the milk", "", "note: remember the milk"},
		{"See http://example.com for details", "", "See http://example.com for details"},
		{"no prefix here", "", "no prefix here"},
	}
	for _, c := range cases {
		speaker, body := splitSpeakerPrefix(c.in)
		if speaker != c.speaker || body != c.body {
			t.Errorf("splitSpeakerPrefix(%q) = (%q, %q), want (%q, %q)", c.in, speaker, body, c.speaker, c.body)
		}
	}
}

func TestEpisodeModeDefaults(t *testing.T) {
	t.Setenv("BRAINY_EPISODE_MODE", "")
	if EpisodeMode(true) != EpisodeModeTurn {
		t.Fatalf("a configured provider should default to turn episodes")
	}
	if EpisodeMode(false) != EpisodeModeSentence {
		t.Fatalf("the deterministic path should keep the sentence baseline")
	}
	t.Setenv("BRAINY_EPISODE_MODE", "sentence")
	if EpisodeMode(true) != EpisodeModeSentence {
		t.Fatalf("BRAINY_EPISODE_MODE=sentence must override the default")
	}
}

func TestBuildMemoryRecordTurnEpisode(t *testing.T) {
	req := IngestRequest{TenantID: "t1", SubjectID: "u1", Metadata: map[string]any{"session_id": "s1"}}
	extracted := ExtractedMemory{
		Kind:       KindFact,
		Content:    "Ana: I adopted a grey cat last weekend.",
		SourceText: "Ana: I adopted a grey cat last weekend.",
		Confidence: 0.9,
		Explain: map[string]any{
			"rule":          turnEpisodeRule,
			"primitive":     PrimitiveEpisode,
			MetadataSpeaker: "Ana",
			MetadataTurnSeq: "4242",
		},
	}
	rec, err := BuildMemoryRecord("mem_1", time.Now().UTC(), req, extracted, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !IsTurnEpisodeRecord(rec) || rec.Primitive != PrimitiveEpisode {
		t.Fatalf("record not stored as a turn episode: version=%q primitive=%q", rec.ExtractionVersion, rec.Primitive)
	}
	if seq, ok := turnSeqOf(rec); !ok || seq != 4242 {
		t.Fatalf("turn_seq not readable from metadata: %v %v", seq, ok)
	}
	if rec.Metadata[MetadataSpeaker] != "Ana" {
		t.Fatalf("speaker metadata=%v", rec.Metadata[MetadataSpeaker])
	}
	// The same words in another session are a different turn.
	other := req
	other.Metadata = map[string]any{"session_id": "s2"}
	rec2, err := BuildMemoryRecord("mem_2", time.Now().UTC(), other, extracted, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec.DedupeKey == rec2.DedupeKey {
		t.Fatalf("turns in different sessions must not dedupe into one record")
	}
}

func TestFlexStringAcceptsLists(t *testing.T) {
	var got struct {
		Value flexString `json:"value"`
	}
	if err := json.Unmarshal([]byte(`{"value":["Italy","Turkey", 3, null]}`), &got); err != nil {
		t.Fatalf("a list value must not fail the extraction: %v", err)
	}
	if got.Value != "Italy, Turkey, 3" {
		t.Fatalf("value=%q", got.Value)
	}
	if err := json.Unmarshal([]byte(`{"value":{"city":"Pune"}}`), &got); err != nil {
		t.Fatalf("an object value must not fail the extraction: %v", err)
	}
	if !strings.Contains(string(got.Value), "Pune") {
		t.Fatalf("value=%q", got.Value)
	}
}

func TestSearchHybridFusesBothChannels(t *testing.T) {
	day := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	store := &hybridFakeStore{
		memoryStoreFake: newMemoryStoreFake(
			factRecord("both", "Ana adopted a grey cat named Miso.", day),
			factRecord("lex_only", "Ana's cat carrier is blue.", day),
			factRecord("dense_only", "Ana has a pet that hides under the sofa.", day),
			factRecord("neither", "Ben plays chess on Fridays.", day),
		),
		lexical: []string{"lex_only", "both"},
		dense:   map[string]float64{"dense_only": 0.9, "both": 0.8},
	}
	svc := NewServiceWithPacks(store, nil)
	resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "what is Ana's cat called?", SearchOptions{Mode: SearchModeHybrid, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	ids := resultIDs(resp.Results)
	if len(ids) != 3 || ids[0] != "both" {
		t.Fatalf("a memory found by both channels must rank first; got %v", ids)
	}
	for _, id := range ids {
		if id == "neither" {
			t.Fatalf("a memory neither channel returned must not appear: %v", ids)
		}
	}
	if resp.Results[0].Explain["dense_rank"] != 2 || resp.Results[0].Explain["lexical_rank"] != 2 {
		t.Fatalf("explain should carry both ranks: %+v", resp.Results[0].Explain)
	}
	if resp.Trace == nil || resp.Trace.TimingsMS == nil {
		t.Fatalf("hybrid search should report stage timings")
	}
	if store.bm25Calls != 1 {
		t.Fatalf("bm25Calls=%d", store.bm25Calls)
	}
}

func TestSearchHybridHidesSupersededUnlessAsked(t *testing.T) {
	day := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	old := factRecord("old", "Ana lives in Pune.", day)
	old.LifecycleState = LifecycleSuperseded
	store := &hybridFakeStore{
		memoryStoreFake: newMemoryStoreFake(old, factRecord("new", "Ana lives in Goa.", day.Add(24*time.Hour))),
		lexical:         []string{"old", "new"},
		dense:           map[string]float64{"old": 0.9, "new": 0.8},
	}
	svc := NewServiceWithPacks(store, nil)
	resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "where does Ana live", SearchOptions{Mode: SearchModeHybrid})
	if err != nil {
		t.Fatal(err)
	}
	if ids := resultIDs(resp.Results); len(ids) != 1 || ids[0] != "new" {
		t.Fatalf("current view must hide the superseded fact; got %v", ids)
	}
	resp, err = svc.SearchOpt(context.Background(), "t1", "u1", "", "", "where does Ana live", SearchOptions{Mode: SearchModeHybrid, IncludeHistorical: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("historical view must include the superseded fact; got %v", resultIDs(resp.Results))
	}
}

func TestSearchHybridAddsNeighborTurns(t *testing.T) {
	day := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	store := &hybridFakeStore{
		memoryStoreFake: newMemoryStoreFake(
			turnRecord("q", "s1", "Ben: What made you pick that cat?", 10, day),
			turnRecord("a", "s1", "Ana: She reminded me of my grandmother's.", 11, day),
			turnRecord("far", "s1", "Ben: Anyway, how is work?", 30, day),
			turnRecord("other", "s2", "Ana: I started a pottery class.", 5, day),
		),
		lexical: []string{"q"},
		dense:   map[string]float64{"q": 0.9},
	}
	svc := NewServiceWithPacks(store, nil)
	resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "why did Ana pick that cat", SearchOptions{Mode: SearchModeHybrid, Limit: 8})
	if err != nil {
		t.Fatal(err)
	}
	ids := resultIDs(resp.Results)
	if len(ids) < 2 || ids[0] != "q" {
		t.Fatalf("the matched turn must stay first; got %v", ids)
	}
	var answer *SearchResult
	for i := range resp.Results {
		if resp.Results[i].MemoryID == "a" {
			answer = &resp.Results[i]
		}
		if resp.Results[i].MemoryID == "other" {
			t.Fatalf("a turn from another session is not a neighbor: %v", ids)
		}
	}
	if answer == nil {
		t.Fatalf("the turn after the matched question must be brought in; got %v", ids)
	}
	if answer.Explain["neighbor_turn"] != true {
		t.Fatalf("neighbor not labelled: %+v", answer.Explain)
	}
	// Neighbors never take more than a quarter of the result budget.
	neighbors := 0
	for _, r := range resp.Results {
		if r.Explain["neighbor_turn"] == true {
			neighbors++
		}
	}
	if neighbors > 2 {
		t.Fatalf("neighbors=%d exceeds limit/4", neighbors)
	}
}

func TestQueryEmbedCacheEvictsOldest(t *testing.T) {
	c := newQueryEmbedCache(2)
	c.put("a", []float32{1})
	c.put("b", []float32{2})
	c.put("c", []float32{3})
	if _, ok := c.get("a"); ok {
		t.Fatalf("oldest entry should be evicted")
	}
	if v, ok := c.get("c"); !ok || v[0] != 3 {
		t.Fatalf("newest entry missing")
	}
	var nilCache *queryEmbedCache
	nilCache.put("x", []float32{1})
	if _, ok := nilCache.get("x"); ok {
		t.Fatalf("nil cache must be a no-op")
	}
}

func TestFormatReaderContextIsChronological(t *testing.T) {
	d1 := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	d2 := time.Date(2025, 4, 2, 10, 0, 0, 0, time.UTC)
	results := []SearchResult{
		{MemoryID: "late", Content: "Ana: I moved to Goa.", ObservedAt: &d2},
		{MemoryID: "undated", Content: "Ana likes tea."},
		{MemoryID: "early2", Content: "Ana: It is near the river.", ObservedAt: &d1},
		{MemoryID: "early1", Content: "Ana: I live in Pune.", ObservedAt: &d1},
	}
	records := map[string]MemoryRecord{
		"early1": turnRecord("early1", "s1", "", 1, d1),
		"early2": turnRecord("early2", "s1", "", 2, d1),
	}
	block, ids := formatReaderContext(results, records, 0)
	lines := strings.Split(strings.TrimSpace(block), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines=%d\n%s", len(lines), block)
	}
	wantOrder := []string{"I live in Pune", "near the river", "moved to Goa", "likes tea"}
	for i, want := range wantOrder {
		if !strings.Contains(lines[i], want) {
			t.Fatalf("line %d = %q, want it to contain %q", i, lines[i], want)
		}
	}
	if !strings.Contains(lines[0], "(Saturday, 1 March 2025)") || !strings.Contains(lines[3], "(undated)") {
		t.Fatalf("dates not rendered: %q / %q", lines[0], lines[3])
	}
	if ids["m1"] != "early1" || ids["m3"] != "late" {
		t.Fatalf("short ids do not map back to memory ids: %v", ids)
	}
	// A budget cuts whole lines from the end, never mid-line.
	short, shortIDs := formatReaderContext(results, records, len(lines[0])+len(lines[1])+2)
	if strings.Count(short, "\n") != 2 || len(shortIDs) != 2 {
		t.Fatalf("budgeted context should keep exactly two whole lines:\n%s", short)
	}
}

func readerTestService(t *testing.T, handler http.HandlerFunc) (*Service, *hybridFakeStore) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	for _, key := range []string{"BRAINY_READER_BASE_URL", "BRAINY_READER_API_KEY", "BRAINY_READER_MODEL", "BRAINY_READER_REASONING_EFFORT", "BRAINY_RECALL_MODE"} {
		t.Setenv(key, "")
	}
	d1 := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	d2 := time.Date(2025, 4, 2, 10, 0, 0, 0, time.UTC)
	store := &hybridFakeStore{
		memoryStoreFake: newMemoryStoreFake(
			factRecord("pune", "Ana lives in Pune.", d1),
			factRecord("goa", "Ana moved to Goa.", d2),
		),
		lexical: []string{"goa", "pune"},
		dense:   map[string]float64{"goa": 0.9, "pune": 0.8},
	}
	svc := NewServiceWithPacks(store, nil).WithReader(ReaderConfig{BaseURL: server.URL, Model: "test-reader", APIKey: "k"})
	return svc, store
}

func completionJSON(content string) []byte {
	b, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}}},
	})
	return b
}

func TestRecallWithReaderAnswersFromRetrievedMemories(t *testing.T) {
	var sawUser, sawAuth string
	svc, _ := readerTestService(t, func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &payload)
		if len(payload.Messages) == 2 {
			sawUser = payload.Messages[1].Content
		}
		_, _ = w.Write(completionJSON(`{"reasoning":"m2 is later than m1","answer":"Goa","supporting_memory_ids":["m2","[m9]"],"abstain":false}`))
	})
	resp, err := svc.Recall(context.Background(), RecallRequest{TenantID: "t1", SubjectID: "u1", Query: "Where does Ana live now?", Synthesis: RecallModeReader})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Answer != "Goa" || resp.AnswerStatus != AnswerSupported || resp.Abstained {
		t.Fatalf("answer=%q status=%q abstained=%v", resp.Answer, resp.AnswerStatus, resp.Abstained)
	}
	if sawAuth != "Bearer k" {
		t.Fatalf("auth header=%q", sawAuth)
	}
	// The model sees the memories oldest first, with dates, then the question.
	pune, goa := strings.Index(sawUser, "Pune"), strings.Index(sawUser, "Goa")
	if pune < 0 || goa < 0 || pune > goa || !strings.Contains(sawUser, "Question: Where does Ana live now?") {
		t.Fatalf("reader prompt not chronological or missing the question:\n%s", sawUser)
	}
	supporting, _ := resp.Explain["supporting_memory_ids"].([]string)
	if len(supporting) != 1 || supporting[0] != "goa" {
		t.Fatalf("supporting ids must map back to real memory ids and drop unknown ones: %v", resp.Explain["supporting_memory_ids"])
	}
	if len(resp.Memories) != 2 || resp.ContextBlock == "" {
		t.Fatalf("recall must return the retrieved memories and the context it read")
	}
}

func TestRecallWithReaderAbstains(t *testing.T) {
	svc, _ := readerTestService(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(completionJSON(`{"reasoning":"nothing about pets","answer":"","supporting_memory_ids":[],"abstain":true}`))
	})
	resp, err := svc.Recall(context.Background(), RecallRequest{TenantID: "t1", SubjectID: "u1", Query: "What is Ana's dog called?", Synthesis: RecallModeReader})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Abstained || resp.Answer != "" || resp.AnswerStatus != AnswerNotFound {
		t.Fatalf("an abstaining reader must not produce an answer: %+v", resp)
	}
}

func TestRecallWithReaderSurvivesModelFailure(t *testing.T) {
	calls := 0
	svc, _ := readerTestService(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
	})
	resp, err := svc.Recall(context.Background(), RecallRequest{TenantID: "t1", SubjectID: "u1", Query: "Where does Ana live now?", Synthesis: RecallModeReader})
	if err != nil {
		t.Fatalf("a reader failure must not fail the request: %v", err)
	}
	if calls != 1 {
		t.Fatalf("a 4xx must not be retried; calls=%d", calls)
	}
	if resp.Answer != "" || resp.AnswerStatus != AnswerInsufficient || resp.Explain["reader_error"] == nil {
		t.Fatalf("failure should be reported, not answered: %+v", resp)
	}
	if len(resp.Memories) != 2 || resp.ContextBlock == "" {
		t.Fatalf("retrieval results must still be returned so the caller can answer itself")
	}
}

func TestRecallReaderContextModeSkipsTheModel(t *testing.T) {
	calls := 0
	svc, _ := readerTestService(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write(completionJSON(`{"answer":"x"}`))
	})
	resp, err := svc.Recall(context.Background(), RecallRequest{TenantID: "t1", SubjectID: "u1", Query: "Where does Ana live now?", Synthesis: RecallModeReader, Mode: "context"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 || resp.Answer != "" || resp.ContextBlock == "" {
		t.Fatalf("mode=context returns the context block without a model call (calls=%d)", calls)
	}
}

func TestUsesCompletionTokenLimit(t *testing.T) {
	for model, want := range map[string]bool{"gpt-5.4-mini": true, "o3": true, "gpt-4.1-mini": false, "llama-3.3-70b": false} {
		if got := usesCompletionTokenLimit(model); got != want {
			t.Errorf("usesCompletionTokenLimit(%q)=%v want %v", model, got, want)
		}
	}
}

func TestReaderHandlesOnlyAnswerAndContext(t *testing.T) {
	if !readerHandles(RecallRequest{}) || !readerHandles(RecallRequest{Mode: "answer"}) || !readerHandles(RecallRequest{Mode: "Context"}) {
		t.Fatalf("reader should serve answer and context recall")
	}
	if readerHandles(RecallRequest{Mode: "enumerate"}) {
		t.Fatalf("enumerate keeps the structured path")
	}
	if readerHandles(RecallRequest{AsOf: "2025-01-01"}) {
		t.Fatalf("as_of keeps the structured path")
	}
}

func TestRecallModeEnvSelectsReader(t *testing.T) {
	calls := 0
	svc, _ := readerTestService(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write(completionJSON(`{"answer":"Goa","supporting_memory_ids":["m2"],"abstain":false}`))
	})
	t.Setenv("BRAINY_RECALL_MODE", "reader")
	resp, err := svc.Recall(context.Background(), RecallRequest{TenantID: "t1", SubjectID: "u1", Query: "Where does Ana live now?"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || resp.Answer != "Goa" || resp.Explain["synthesis"] != RecallModeReader {
		t.Fatalf("BRAINY_RECALL_MODE=reader should make the reader the default: calls=%d resp=%+v", calls, resp)
	}
	// An explicit synthesis value still wins over the server default.
	resp, err = svc.Recall(context.Background(), RecallRequest{TenantID: "t1", SubjectID: "u1", Query: "Where does Ana live now?", Synthesis: "structured"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || resp.Explain["synthesis"] == RecallModeReader {
		t.Fatalf("synthesis=structured must not call the reader (calls=%d)", calls)
	}
}

func TestSearchHybridPrefersNewerRestatement(t *testing.T) {
	old := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	newer := old.Add(48 * time.Hour)
	store := &hybridFakeStore{
		memoryStoreFake: newMemoryStoreFake(
			factRecord("code_old", "The door code is 1111.", old),
			factRecord("code_new", "The door code is 2222.", newer),
			factRecord("unrelated", "The door is painted a very dark shade of green.", newer.Add(time.Hour)),
		),
		// Relevance alone puts the stale value first.
		lexical: []string{"code_old", "code_new", "unrelated"},
		dense:   map[string]float64{"code_old": 0.9, "code_new": 0.89, "unrelated": 0.5},
	}
	svc := NewServiceWithPacks(store, nil)
	resp, err := svc.SearchOpt(context.Background(), "t1", "u1", "", "", "door code", SearchOptions{Mode: SearchModeHybrid})
	if err != nil {
		t.Fatal(err)
	}
	ids := resultIDs(resp.Results)
	if len(ids) != 3 || ids[0] != "code_new" || ids[1] != "code_old" || ids[2] != "unrelated" {
		t.Fatalf("the newer restatement must rank first and the older stay visible; got %v", ids)
	}
	if resp.Results[0].Score <= resp.Results[1].Score {
		t.Fatalf("scores must follow the returned order: %v %v", resp.Results[0].Score, resp.Results[1].Score)
	}
}

func TestIsRestatement(t *testing.T) {
	set := func(words ...string) map[string]struct{} {
		out := map[string]struct{}{}
		for _, w := range words {
			out[w] = struct{}{}
		}
		return out
	}
	if !isRestatement(set("i", "prefer", "email", "updates"), set("i", "prefer", "sms", "updates")) {
		t.Fatalf("same statement with a new value is a restatement")
	}
	if !isRestatement(set("prefers", "email", "updates"), set("prefers", "sms", "updates")) {
		t.Fatalf("a three-word statement with a new value is a restatement")
	}
	if isRestatement(set("ana", "likes", "tea"), set("ana", "likes", "tea")) {
		t.Fatalf("identical statements are duplicates, not updates")
	}
	if isRestatement(set("ana", "likes", "tea"), set("ben", "plays", "chess", "on", "fridays")) {
		t.Fatalf("unrelated statements are not restatements")
	}
}

func TestSearchModeForKeepsPackRanking(t *testing.T) {
	t.Setenv("BRAINY_SEARCH_MODE", "hybrid")
	if SearchModeFor("", "", "") != SearchModeHybrid || SearchModeFor("", VerticalCore, "") != SearchModeHybrid {
		t.Fatalf("server default should apply to general memory")
	}
	if SearchModeFor("", "marketing", "") != SearchModeLegacy {
		t.Fatalf("a vertical pack keeps its own scorer under the server default")
	}
	if SearchModeFor("", "", "segment:smb") != SearchModeLegacy {
		t.Fatalf("a scoped request keeps the pack scorer under the server default")
	}
	if SearchModeFor("hybrid", "marketing", "") != SearchModeHybrid {
		t.Fatalf("an explicit mode always wins")
	}
	if SearchModeFor("legacy", "", "") != SearchModeLegacy {
		t.Fatalf("an explicit legacy mode always wins")
	}
	t.Setenv("BRAINY_SEARCH_MODE", "")
	if SearchModeFor("", "", "") != SearchModeLegacy {
		t.Fatalf("legacy stays the default when the server sets no mode")
	}
}

func TestServiceClockAdvances(t *testing.T) {
	svc := NewServiceWithPacks(newMemoryStoreFake(), nil)
	first := svc.now()
	time.Sleep(2 * time.Millisecond)
	if second := svc.now(); !second.After(first) {
		t.Fatalf("service clock is frozen: %v then %v", first, second)
	}
}

func TestEnrichRelativeEventTimePrecisionMatchesPhrase(t *testing.T) {
	// Wednesday 13 September 2023.
	at := time.Date(2023, 9, 13, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		in       string
		contains []string
		absent   []string
	}{
		{
			name:     "last weekend is the real weekend, not seven days back",
			in:       "Ana: we went biking last weekend",
			contains: []string{"9 September 2023", "10 September 2023", "the weekend before 13 September 2023"},
			absent:   []string{"6 September 2023", "the week before"},
		},
		{
			name:     "next weekend is not next week",
			in:       "Ana: we are camping next weekend",
			contains: []string{"16 September 2023", "17 September 2023", "the weekend after 13 September 2023"},
			absent:   []string{"20 September 2023", "the week after"},
		},
		{
			name:     "last week is a span",
			in:       "Ana: I joined a gym last week",
			contains: []string{"around 6 September 2023", "the week before 13 September 2023"},
			absent:   []string{"(6 September 2023"},
		},
		{
			name:     "two weeks ago is not the week before",
			in:       "Ana: I started two weeks ago",
			contains: []string{"around 30 August 2023", "two weeks before 13 September 2023"},
			absent:   []string{"the week before"},
		},
		{
			name:     "a few days ago is approximate",
			in:       "Ana: I saw her a few days ago",
			contains: []string{"around 10 September 2023", "a few days before 13 September 2023"},
			absent:   []string{"(10 September 2023"},
		},
		{
			name:     "last month names the month",
			in:       "Ana: I moved last month",
			contains: []string{"(August 2023", "the month before 13 September 2023"},
			absent:   []string{"13 August 2023"},
		},
		{
			name:     "last year names the year",
			in:       "Ana: I graduated last year",
			contains: []string{"(2022", "the year before 13 September 2023"},
			absent:   []string{"13 September 2022"},
		},
		{
			name:     "yesterday stays an exact day",
			in:       "Ana: I ran a race yesterday",
			contains: []string{"(12 September 2023", "the day before 13 September 2023"},
			absent:   []string{"around"},
		},
		{
			name:     "a named weekday stays an exact day",
			in:       "Ana: I had the interview last Friday",
			contains: []string{"(8 September 2023", "the Friday before 13 September 2023"},
			absent:   []string{"around"},
		},
	}
	for _, c := range cases {
		got := EnrichRelativeEventTime(c.in, at)
		for _, want := range c.contains {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q should contain %q", c.name, got, want)
			}
		}
		for _, bad := range c.absent {
			if strings.Contains(got, bad) {
				t.Errorf("%s: %q should not contain %q", c.name, got, bad)
			}
		}
	}
	// An absolute date already in the text is left alone.
	if got := EnrichRelativeEventTime("Ana moved in August 2023, last month", at); strings.Contains(got, "(") {
		t.Errorf("should not annotate when the resolved month is already stated: %q", got)
	}
}
