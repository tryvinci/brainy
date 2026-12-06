package memory

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Hybrid search is the plain retrieval path: one dense ranking, one lexical
// ranking, fused by reciprocal rank. It has no query-shape detectors, no
// category rules and no per-benchmark admits. What it returns depends only on
// the query text and the stored memories, so a number measured on it transfers
// to traffic that looks nothing like the benchmark.

const (
	// SearchModeHybrid selects dense + lexical reciprocal-rank fusion.
	SearchModeHybrid = "hybrid"
	// SearchModeLegacy selects the original multi-signal scorer.
	SearchModeLegacy = "legacy"

	hybridRRFK          = 60.0
	hybridMaxLimit      = 200
	hybridMaxPool       = 400
	hybridDefaultLimit  = 30
	hybridNeighborSeeds = 40
)

// BM25Searcher is an IDF-weighted lexical channel.
type BM25Searcher interface {
	SearchMemoriesBM25(ctx context.Context, tenantID, subjectID string, patterns []string, limit int, includeSuperseded bool) ([]MemoryRecord, map[string]float64, error)
}

// SessionEpisodeLister returns the verbatim turns of whole sessions.
type SessionEpisodeLister interface {
	ListSessionEpisodes(ctx context.Context, tenantID, subjectID string, sessionIDs []string, limit int) ([]MemoryRecord, error)
}

// DefaultSearchMode resolves BRAINY_SEARCH_MODE (hybrid | legacy).
func DefaultSearchMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BRAINY_SEARCH_MODE"))) {
	case SearchModeHybrid:
		return SearchModeHybrid
	default:
		return SearchModeLegacy
	}
}

// ResolveSearchMode applies a per-request mode over the configured default.
func ResolveSearchMode(requested string) string {
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case SearchModeHybrid:
		return SearchModeHybrid
	case SearchModeLegacy:
		return SearchModeLegacy
	default:
		return DefaultSearchMode()
	}
}

// SearchModeFor picks the search path for one request. An explicit mode always
// wins. The server default (BRAINY_SEARCH_MODE=hybrid) applies to general
// memory only: a vertical pack or a scope carries its own ranking policy
// (lifecycle order, scoped preferences, outcome-weighted beliefs), which the
// pack scorer implements and rank fusion does not.
func SearchModeFor(requested, vertical, scope string) string {
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case SearchModeHybrid:
		return SearchModeHybrid
	case SearchModeLegacy:
		return SearchModeLegacy
	}
	if !isGeneralMemoryRequest(vertical, scope) {
		return SearchModeLegacy
	}
	return DefaultSearchMode()
}

func isGeneralMemoryRequest(vertical, scope string) bool {
	v := strings.ToLower(strings.TrimSpace(vertical))
	return (v == "" || v == VerticalCore) && strings.TrimSpace(scope) == ""
}

type hybridCandidate struct {
	record    MemoryRecord
	score     float64
	denseRank int
	lexRank   int
	neighbor  bool
}

func (s *Service) searchHybrid(ctx context.Context, tenantID, subjectID, vertical, scope, query string, opts SearchOptions) (SearchResponse, error) {
	if tenantID == "" || subjectID == "" || strings.TrimSpace(query) == "" {
		return SearchResponse{}, errors.New("tenant_id, subject_id, and q are required")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = hybridDefaultLimit
	}
	if limit > hybridMaxLimit {
		limit = hybridMaxLimit
	}
	pool := limit * 2
	if pool < 100 {
		pool = 100
	}
	if pool > hybridMaxPool {
		pool = hybridMaxPool
	}
	includeSuperseded := opts.IncludeHistorical
	trace := &SearchTrace{CandidateOverfetch: pool, Intents: []string{"mode:" + SearchModeHybrid}, TimingsMS: map[string]int64{}}
	started := time.Now()

	queryTokens := tokenize(query)
	patterns := make([]string, 0, len(queryTokens))
	for _, t := range queryTokens {
		if _, stop := hybridStopwords[t]; stop {
			continue
		}
		patterns = append(patterns, "%"+t+"%")
	}
	if len(patterns) == 0 {
		for _, t := range queryTokens {
			patterns = append(patterns, "%"+t+"%")
		}
	}

	type lexOut struct {
		records []MemoryRecord
		err     error
		ms      int64
	}
	lexCh := make(chan lexOut, 1)
	go func() {
		var out lexOut
		lexStart := time.Now()
		defer func() {
			out.ms = time.Since(lexStart).Milliseconds()
			lexCh <- out
		}()
		if bm, ok := s.store.(BM25Searcher); ok {
			out.records, _, out.err = bm.SearchMemoriesBM25(ctx, tenantID, subjectID, patterns, pool, includeSuperseded)
			if out.err == nil && len(out.records) > 0 {
				return
			}
		}
		if ranked, ok := s.store.(RankedSearcher); ok {
			out.records, _, out.err = ranked.SearchMemoriesRanked(ctx, tenantID, subjectID, patterns, pool, includeSuperseded)
		} else {
			out.records, out.err = s.store.SearchMemories(ctx, tenantID, subjectID, patterns, pool, includeSuperseded)
		}
	}()

	denseScores := map[string]float64{}
	embedStart := time.Now()
	vec, embedErr := s.embedQuery(ctx, query)
	trace.TimingsMS["embed"] = time.Since(embedStart).Milliseconds()
	denseStart := time.Now()
	if embedErr == nil && len(vec) > 0 {
		if searcher, ok := s.store.(embeddingSearcher); ok {
			if scores, err := searcher.SearchByEmbedding(ctx, tenantID, subjectID, vec, pool); err == nil {
				denseScores = scores
			}
		}
		if len(denseScores) == 0 {
			denseScores = s.embeddingScores(ctx, tenantID, subjectID, vec, pool)
		}
	}
	trace.TimingsMS["dense"] = time.Since(denseStart).Milliseconds()
	lex := <-lexCh
	if lex.err != nil {
		return SearchResponse{}, lex.err
	}
	trace.LexicalHits = len(lex.records)
	trace.TimingsMS["lexical"] = lex.ms

	cands := make(map[string]*hybridCandidate, len(lex.records)+len(denseScores))
	for i, rec := range lex.records {
		cands[rec.MemoryID] = &hybridCandidate{record: rec, lexRank: i + 1}
	}

	type denseHit struct {
		id    string
		score float64
	}
	dense := make([]denseHit, 0, len(denseScores))
	for id, sc := range denseScores {
		dense = append(dense, denseHit{id: id, score: sc})
	}
	sort.Slice(dense, func(i, j int) bool {
		if dense[i].score == dense[j].score {
			return dense[i].id < dense[j].id
		}
		return dense[i].score > dense[j].score
	})
	if len(dense) > pool {
		dense = dense[:pool]
	}
	missing := make([]string, 0, len(dense))
	for _, h := range dense {
		if _, ok := cands[h.id]; !ok {
			missing = append(missing, h.id)
		}
	}
	fetchStart := time.Now()
	fetched := s.fetchMemoriesByIDs(ctx, tenantID, subjectID, missing)
	trace.TimingsMS["fetch"] = time.Since(fetchStart).Milliseconds()
	for i, h := range dense {
		c, ok := cands[h.id]
		if !ok {
			rec, found := fetched[h.id]
			if !found {
				continue
			}
			c = &hybridCandidate{record: rec}
			cands[h.id] = c
			trace.DenseAdmitted++
		}
		c.denseRank = i + 1
	}

	ranked := make([]*hybridCandidate, 0, len(cands))
	for _, c := range cands {
		if !hybridVisible(c.record, vertical, scope, includeSuperseded) {
			continue
		}
		if c.denseRank > 0 {
			c.score += 1.0 / (hybridRRFK + float64(c.denseRank))
		}
		if c.lexRank > 0 {
			c.score += 1.0 / (hybridRRFK + float64(c.lexRank))
		}
		ranked = append(ranked, c)
	}
	sortHybrid(ranked)

	if s.reranker != nil && len(ranked) > 1 {
		wrapped := make([]rankedSearchResult, len(ranked))
		for i, c := range ranked {
			wrapped[i] = rankedSearchResult{result: SearchResult{MemoryID: c.record.MemoryID, Content: c.record.Content, Score: c.score}}
		}
		if s.applyCrossEncoderRerank(ctx, query, wrapped, limit) {
			trace.Reranked = true
			for _, w := range wrapped {
				if c, ok := cands[w.result.MemoryID]; ok {
					c.score = w.result.Score
				}
			}
			sortHybrid(ranked)
		}
	}

	if n := preferNewerRestatements(ranked); n > 0 {
		trace.Intents = append(trace.Intents, "restatement_reorder")
	}

	neighborStart := time.Now()
	ranked = s.withNeighborTurns(ctx, tenantID, subjectID, ranked, limit, includeSuperseded, vertical, scope, trace)
	trace.TimingsMS["neighbors"] = time.Since(neighborStart).Milliseconds()
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	results := make([]SearchResult, 0, len(ranked))
	for _, c := range ranked {
		explain := map[string]any{"mode": SearchModeHybrid}
		if c.denseRank > 0 {
			explain["dense_rank"] = c.denseRank
		}
		if c.lexRank > 0 {
			explain["lexical_rank"] = c.lexRank
		}
		if c.neighbor {
			explain["neighbor_turn"] = true
		}
		if c.record.Primitive != "" {
			explain["primitive"] = c.record.Primitive
		}
		if sid := sessionIDOf(c.record); sid != "" {
			explain["session_id"] = sid
		}
		if c.record.LifecycleState != "" && c.record.LifecycleState != LifecycleActive {
			explain["lifecycle_state"] = c.record.LifecycleState
		}
		results = append(results, SearchResult{
			MemoryID:   c.record.MemoryID,
			Kind:       c.record.Kind,
			Content:    c.record.Content,
			Score:      c.score,
			ObservedAt: c.record.ObservedAt,
			Explain:    explain,
		})
	}
	trace.TimingsMS["total"] = time.Since(started).Milliseconds()
	return SearchResponse{Results: results, Trace: trace}, nil
}

func sortHybrid(ranked []*hybridCandidate) {
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score == ranked[j].score {
			return ranked[i].record.MemoryID < ranked[j].record.MemoryID
		}
		return ranked[i].score > ranked[j].score
	})
}

const (
	// restatementWindow bounds the pairwise comparison to the head of the list.
	restatementWindow = 50
	// restatementMaxTokens keeps the rule to fact-sized statements.
	restatementMaxTokens  = 24
	restatementMinShared  = 2
	restatementMinJaccard = 0.5
)

// preferNewerRestatements puts the newer of two near-identical statements
// first. "The door code is 1111" and "The door code is 2222" are equally
// relevant to "door code"; relevance cannot order them, time can. The newer
// memory takes the better position and the older one stays in the results, so
// history is still visible. It returns the number of swaps.
func preferNewerRestatements(ranked []*hybridCandidate) int {
	n := len(ranked)
	if n > restatementWindow {
		n = restatementWindow
	}
	if n < 2 {
		return 0
	}
	sets := make([]map[string]struct{}, n)
	for i := 0; i < n; i++ {
		tokens := tokenize(ranked[i].record.Content)
		if len(tokens) == 0 || len(tokens) > restatementMaxTokens {
			continue
		}
		set := make(map[string]struct{}, len(tokens))
		for _, t := range tokens {
			set[t] = struct{}{}
		}
		sets[i] = set
	}
	swaps := 0
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if sets[i] == nil || sets[j] == nil {
				continue
			}
			if ranked[i].record.Kind != ranked[j].record.Kind {
				continue
			}
			if !isRestatement(sets[i], sets[j]) || !recordNewer(ranked[j].record, ranked[i].record) {
				continue
			}
			ranked[i].score, ranked[j].score = ranked[j].score, ranked[i].score
			ranked[i], ranked[j] = ranked[j], ranked[i]
			sets[i], sets[j] = sets[j], sets[i]
			swaps++
		}
	}
	return swaps
}

func isRestatement(a, b map[string]struct{}) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	shared := 0
	for t := range a {
		if _, ok := b[t]; ok {
			shared++
		}
	}
	if shared < restatementMinShared || shared == len(a) && len(a) == len(b) {
		// Identical token sets are duplicates, not an update.
		return false
	}
	union := len(a) + len(b) - shared
	return float64(shared)/float64(union) >= restatementMinJaccard
}

// recordNewer reports whether a was said after b. A hand-corrected memory is
// never treated as older than an uncorrected one.
func recordNewer(a, b MemoryRecord) bool {
	if (a.CorrectedAt != nil) != (b.CorrectedAt != nil) {
		return a.CorrectedAt != nil
	}
	at, bt := recordTime(a), recordTime(b)
	if !at.Equal(bt) {
		return at.After(bt)
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	as, aok := turnSeqOf(a)
	bs, bok := turnSeqOf(b)
	return aok && bok && as > bs
}

func recordTime(r MemoryRecord) time.Time {
	if r.ObservedAt != nil && !r.ObservedAt.IsZero() {
		return r.ObservedAt.UTC()
	}
	return r.CreatedAt.UTC()
}

func hybridVisible(record MemoryRecord, vertical, scope string, includeSuperseded bool) bool {
	if record.MemoryID == "" {
		return false
	}
	if record.Status != "" && record.Status != StatusActive {
		return false
	}
	if includeSuperseded {
		if record.LifecycleState == LifecycleArchived || record.LifecycleState == LifecycleSuppressed {
			return false
		}
	} else if !IsLifecycleSearchVisible(record.LifecycleState) {
		return false
	}
	if vertical != "" && vertical != VerticalCore && record.Vertical != vertical && record.Vertical != VerticalCore {
		return false
	}
	if scope = strings.TrimSpace(scope); scope != "" && record.Scope != "" && record.Scope != scope {
		return false
	}
	return true
}

// withNeighborTurns lets a retrieved turn bring the turn before and after it.
// In dialogue the question and its answer are separate turns: "What made you
// pick it?" matches the query while the answer ("It reminded me of my
// grandmother") shares no words with it. Neighbors take at most a quarter of
// the result budget and rank just below the turn that pulled them in.
func (s *Service) withNeighborTurns(ctx context.Context, tenantID, subjectID string, ranked []*hybridCandidate, limit int, includeSuperseded bool, vertical, scope string, trace *SearchTrace) []*hybridCandidate {
	lister, ok := s.store.(SessionEpisodeLister)
	if !ok || len(ranked) == 0 {
		return ranked
	}
	budget := limit / 4
	if budget <= 0 {
		return ranked
	}
	seeds := ranked
	if len(seeds) > hybridNeighborSeeds {
		seeds = seeds[:hybridNeighborSeeds]
	}
	sessions := make([]string, 0, 8)
	seenSession := map[string]struct{}{}
	for _, c := range seeds {
		if !IsTurnEpisodeRecord(c.record) {
			continue
		}
		sid := sessionIDOf(c.record)
		if sid == "" {
			continue
		}
		if _, ok := seenSession[sid]; ok {
			continue
		}
		seenSession[sid] = struct{}{}
		sessions = append(sessions, sid)
	}
	if len(sessions) == 0 {
		return ranked
	}
	turns, err := lister.ListSessionEpisodes(ctx, tenantID, subjectID, sessions, 4000)
	if err != nil || len(turns) == 0 {
		return ranked
	}
	bySession := map[string][]MemoryRecord{}
	for _, t := range turns {
		if _, ok := turnSeqOf(t); !ok {
			continue
		}
		bySession[sessionIDOf(t)] = append(bySession[sessionIDOf(t)], t)
	}
	for sid := range bySession {
		list := bySession[sid]
		sort.Slice(list, func(i, j int) bool {
			a, _ := turnSeqOf(list[i])
			b, _ := turnSeqOf(list[j])
			return a < b
		})
	}
	present := make(map[string]struct{}, len(ranked))
	for _, c := range ranked {
		present[c.record.MemoryID] = struct{}{}
	}
	added := 0
	extra := make([]*hybridCandidate, 0, budget)
	for _, c := range seeds {
		if added >= budget {
			break
		}
		if !IsTurnEpisodeRecord(c.record) {
			continue
		}
		list := bySession[sessionIDOf(c.record)]
		idx := -1
		for i := range list {
			if list[i].MemoryID == c.record.MemoryID {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		for _, j := range []int{idx + 1, idx - 1} {
			if j < 0 || j >= len(list) || added >= budget {
				continue
			}
			n := list[j]
			if _, ok := present[n.MemoryID]; ok {
				continue
			}
			if !hybridVisible(n, vertical, scope, includeSuperseded) {
				continue
			}
			present[n.MemoryID] = struct{}{}
			extra = append(extra, &hybridCandidate{record: n, score: c.score * 0.999, neighbor: true})
			added++
		}
	}
	if added == 0 {
		return ranked
	}
	if trace != nil {
		trace.SessionWindowAdmitted = added
	}
	// Keep the head of the fused ranking intact and make room at the tail.
	keep := limit - added
	if keep < 0 {
		keep = 0
	}
	if len(ranked) > keep {
		ranked = ranked[:keep]
	}
	ranked = append(ranked, extra...)
	sortHybrid(ranked)
	return ranked
}

// hybridStopwords are function words dropped from the lexical query. The dense
// channel still sees the full question.
var hybridStopwords = func() map[string]struct{} {
	words := strings.Fields(`a an the and or but if then of in on at to for from by with about as into over after before
	is are was were be been being am do does did done doing have has had having will would can could should may might must
	i me my mine we us our you your he him his she her they them their it its this that these those there here
	what which who whom whose when where why how not no yes so than too very just also any some each both either
	s t ve re ll d m`)
	out := make(map[string]struct{}, len(words))
	for _, w := range words {
		out[w] = struct{}{}
	}
	return out
}()

const queryEmbedCacheSize = 4096

// queryEmbedCache remembers query vectors. With a hosted embedding model the
// embedding round trip is most of a search's latency, and agents repeat
// queries (retries, the same question on the next turn, /recall after
// /memories/search). Entries are keyed by the exact query text; the embedder
// is fixed for the life of the process, so they never go stale.
type queryEmbedCache struct {
	mu    sync.Mutex
	max   int
	items map[string][]float32
	order []string
}

func newQueryEmbedCache(max int) *queryEmbedCache {
	return &queryEmbedCache{max: max, items: make(map[string][]float32, 64)}
}

func (c *queryEmbedCache) get(key string) ([]float32, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.items[key]
	return v, ok
}

func (c *queryEmbedCache) put(key string, vec []float32) {
	if c == nil || c.max <= 0 || len(vec) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[key]; ok {
		return
	}
	for len(c.order) >= c.max {
		delete(c.items, c.order[0])
		c.order = c.order[1:]
	}
	c.items[key] = vec
	c.order = append(c.order, key)
}

// embedQuery embeds a search query through the cache.
func (s *Service) embedQuery(ctx context.Context, query string) ([]float32, error) {
	key := strings.TrimSpace(query)
	if vec, ok := s.queryEmbeds.get(key); ok {
		return vec, nil
	}
	vec, err := s.embed(ctx, query)
	if err != nil {
		return nil, err
	}
	s.queryEmbeds.put(key, vec)
	return vec, nil
}
