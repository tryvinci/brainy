package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// RerankScore maps a candidate document index to its cross-encoder relevance score.
type RerankScore struct {
	Index int     `json:"index"`
	Score float64 `json:"relevance_score"`
}

// Reranker re-scores retrieved candidate memories against the user query using
// a cross-encoder or neural reranker (e.g. BGE-reranker, Cohere, Jina, TEI).
type Reranker interface {
	Rerank(ctx context.Context, query string, documents []string, topN int) ([]RerankScore, error)
}

// RerankerConfig configures an HTTP cross-encoder /rerank endpoint.
type RerankerConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

func (c RerankerConfig) Configured() bool {
	return strings.TrimSpace(c.BaseURL) != ""
}

// HTTPReranker calls a standard Cohere/Jina/TEI/vLLM-compatible /rerank endpoint.
type HTTPReranker struct {
	client *http.Client
	cfg    RerankerConfig
}

func NewHTTPReranker(cfg RerankerConfig, client *http.Client) *HTTPReranker {
	if client == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	return &HTTPReranker{client: client, cfg: cfg}
}

func (r *HTTPReranker) Rerank(ctx context.Context, query string, documents []string, topN int) ([]RerankScore, error) {
	if !r.cfg.Configured() || len(documents) == 0 {
		return nil, nil
	}
	if topN <= 0 || topN > len(documents) {
		topN = len(documents)
	}
	payload := map[string]any{
		"query":     query,
		"documents": documents,
		"top_n":     topN,
	}
	if m := strings.TrimSpace(r.cfg.Model); m != "" {
		payload["model"] = m
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(strings.TrimSpace(r.cfg.BaseURL), "/")
	if !strings.HasSuffix(endpoint, "/rerank") {
		endpoint += "/rerank"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(r.cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank request: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("rerank read: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("rerank status %d: %s", resp.StatusCode, truncateRunes(string(respBody), 200))
	}
	return parseRerankResponse(respBody, len(documents))
}

func parseRerankResponse(respBody []byte, docCount int) ([]RerankScore, error) {
	type rawItem struct {
		Index          int      `json:"index"`
		RelevanceScore *float64 `json:"relevance_score"`
		Score          *float64 `json:"score"`
	}
	var envelope struct {
		Results []rawItem `json:"results"`
		Data    []rawItem `json:"data"`
	}
	var items []rawItem
	if err := json.Unmarshal(respBody, &envelope); err == nil && (len(envelope.Results) > 0 || len(envelope.Data) > 0) {
		items = envelope.Results
		if len(items) == 0 {
			items = envelope.Data
		}
	} else {
		// TEI returns a bare JSON array: [{"index":0,"score":0.95}, ...]
		if err := json.Unmarshal(respBody, &items); err != nil {
			return nil, fmt.Errorf("rerank decode: %w", err)
		}
	}
	out := make([]RerankScore, 0, len(items))
	for _, it := range items {
		if it.Index < 0 || it.Index >= docCount {
			continue
		}
		sc := 0.0
		if it.RelevanceScore != nil {
			sc = *it.RelevanceScore
		} else if it.Score != nil {
			sc = *it.Score
		}
		out = append(out, RerankScore{Index: it.Index, Score: sc})
	}
	return out, nil
}

func (s *Service) applyCrossEncoderRerank(ctx context.Context, query string, ranked []rankedSearchResult, limit int) bool {
	if s == nil || s.reranker == nil || len(ranked) <= 1 {
		return false
	}
	window := limit * 2
	if window < 60 {
		window = 60
	}
	if window > 120 {
		window = 120
	}
	if window > len(ranked) {
		window = len(ranked)
	}
	docs := make([]string, window)
	maxBase := 0.0
	for i := 0; i < window; i++ {
		docs[i] = ranked[i].result.Content
		if ranked[i].result.Score > maxBase {
			maxBase = ranked[i].result.Score
		}
	}
	scores, err := s.reranker.Rerank(ctx, query, docs, window)
	if err != nil || len(scores) == 0 {
		return false
	}
	byIdx := make(map[int]float64, len(scores))
	for _, sc := range scores {
		if sc.Index >= 0 && sc.Index < window {
			byIdx[sc.Index] = sc.Score
		}
	}
	if len(byIdx) == 0 {
		return false
	}
	for i := 0; i < window; i++ {
		rr, ok := byIdx[i]
		if !ok {
			continue
		}
		baseNorm := 0.0
		if maxBase > 0 {
			baseNorm = ranked[i].result.Score / maxBase
		}
		// Blend cross-encoder relevance (primary) with normalized retrieval score
		// (tie-break + lifecycle/governance multipliers).
		blended := 0.70*rr + 0.30*baseNorm
		if maxBase > 0 {
			ranked[i].result.Score = maxBase * (0.25 + 0.75*blended)
		} else {
			ranked[i].result.Score = blended
		}
		if ranked[i].result.Explain == nil {
			ranked[i].result.Explain = map[string]any{}
		}
		ranked[i].result.Explain["rerank_score"] = rr
		ranked[i].result.Explain["reranked"] = true
	}
	sort.SliceStable(ranked[:window], func(i, j int) bool {
		if ranked[i].result.Score == ranked[j].result.Score {
			if ranked[i].eventTime.Equal(ranked[j].eventTime) {
				return ranked[i].result.MemoryID > ranked[j].result.MemoryID
			}
			return ranked[i].eventTime.After(ranked[j].eventTime)
		}
		return ranked[i].result.Score > ranked[j].result.Score
	})
	return true
}

func sessionWindowEnvEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BRAINY_EXPAND_SESSION_WINDOW"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// expandTopSessionWindows admits bounded sibling memories from the top hits'
// sessions so multi-session & open-domain synthesis preserves local context
// without dumping full transcripts into top-k.
func (s *Service) expandTopSessionWindows(ctx context.Context, tenantID, subjectID string, includeSuperseded bool, candidates map[string]MemoryRecord, ranked *[]rankedSearchResult) int {
	if s == nil || s.store == nil || ranked == nil || len(*ranked) == 0 {
		return 0
	}
	lister, ok := s.store.(SessionMemoryLister)
	if !ok {
		return 0
	}
	items := *ranked
	seenIDs := make(map[string]struct{}, len(items)+16)
	for _, it := range items {
		seenIDs[it.result.MemoryID] = struct{}{}
	}
	topSeeds := 10
	if len(items) < topSeeds {
		topSeeds = len(items)
	}
	sessionIDs := make([]string, 0, 5)
	seenSess := map[string]struct{}{}
	for i := 0; i < topSeeds; i++ {
		sid := ""
		if rec, ok := candidates[items[i].result.MemoryID]; ok {
			sid = metadataString(rec.Metadata, "session_id")
		}
		if sid == "" && items[i].result.Explain != nil {
			sid, _ = items[i].result.Explain["session_id"].(string)
		}
		sid = strings.TrimSpace(sid)
		if sid == "" {
			continue
		}
		if _, dup := seenSess[sid]; dup {
			continue
		}
		seenSess[sid] = struct{}{}
		sessionIDs = append(sessionIDs, sid)
		if len(sessionIDs) >= 5 {
			break
		}
	}
	if len(sessionIDs) == 0 {
		return 0
	}
	siblings, err := lister.ListMemoriesBySessionIDs(ctx, tenantID, subjectID, sessionIDs, includeSuperseded, 6)
	if err != nil || len(siblings) == 0 {
		return 0
	}
	tailScore := items[len(items)-1].result.Score * 0.85
	if tailScore <= 0 {
		tailScore = 0.25
	}
	added := 0
	for _, rec := range siblings {
		if added >= 16 {
			break
		}
		if _, dup := seenIDs[rec.MemoryID]; dup {
			continue
		}
		if rec.Status != "" && rec.Status != StatusActive {
			continue
		}
		if !includeSuperseded && !IsLifecycleSearchVisible(rec.LifecycleState) {
			continue
		}
		if strings.TrimSpace(rec.Content) == "" || strings.HasSuffix(strings.TrimSpace(rec.Content), "?") {
			continue
		}
		seenIDs[rec.MemoryID] = struct{}{}
		exp := map[string]any{"ranking_basis": "session_window_expansion"}
		copyRecordSemantics(exp, rec)
		items = append(items, rankedSearchResult{
			result: SearchResult{
				MemoryID:   rec.MemoryID,
				Kind:       rec.Kind,
				Content:    rec.Content,
				Score:      tailScore,
				ObservedAt: rec.ObservedAt,
				Explain:    exp,
			},
			eventTime: EventTime(rec),
		})
		added++
	}
	*ranked = items
	return added
}
