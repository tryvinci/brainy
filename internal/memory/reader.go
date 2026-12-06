package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The reader is the product answer path for POST /recall: hybrid retrieval,
// then one grounded model call over a dated, speaker-attributed context. It
// replaces per-question-shape answer rules with a single prompt that states
// how to read memories, so the product answers with the same machinery a
// customer would otherwise have to build on top of /memories/search.

const (
	// RecallModeReader is the synthesis value that selects the reader.
	RecallModeReader = "reader"

	readerDefaultTopK = 60
	readerMaxTopK     = hybridMaxLimit
	readerMaxContext  = 60000
)

// ReaderConfig configures the model that writes /recall answers.
type ReaderConfig struct {
	BaseURL         string
	APIKey          string
	Model           string
	ReasoningEffort string
	Timeout         time.Duration
}

func (c ReaderConfig) Configured() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// WithReader sets the /recall reader model explicitly.
func (s *Service) WithReader(cfg ReaderConfig) *Service {
	s.reader = cfg
	return s
}

// ReaderRecallEnabled resolves BRAINY_RECALL_MODE=reader, the switch that makes
// the reader the default /recall answer path.
func ReaderRecallEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("BRAINY_RECALL_MODE")), RecallModeReader)
}

func (s *Service) resolveReaderConfig() ReaderConfig {
	cfg := s.reader
	if !cfg.Configured() {
		legacy := s.resolveHybridReaderConfig()
		cfg = ReaderConfig{BaseURL: legacy.BaseURL, APIKey: legacy.APIKey, Model: legacy.Model, Timeout: legacy.Timeout}
	}
	if v := strings.TrimSpace(os.Getenv("BRAINY_READER_BASE_URL")); v != "" {
		cfg.BaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("BRAINY_READER_API_KEY")); v != "" {
		cfg.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("BRAINY_READER_MODEL")); v != "" {
		cfg.Model = v
	}
	if v := strings.TrimSpace(os.Getenv("BRAINY_READER_REASONING_EFFORT")); v != "" {
		cfg.ReasoningEffort = v
	}
	if cfg.Timeout < 90*time.Second {
		cfg.Timeout = 90 * time.Second
	}
	return cfg
}

const readerSystemPrompt = `You answer a question using a long-term memory store. The memories below are your only source of facts about the people involved.

Each memory line is "[id] (date) text". The date is when the memory was recorded. A line that starts with a name and a colon is something that person said on that date. Other lines are facts extracted from the conversation.

How to read them:
1. Read every line before answering. The line that answers the question is often far down the list, and an answer can be spread over several lines.
2. Check who each line is about. Do not give one person's fact as another person's answer.
3. Resolve relative time against the date of the line it appears in, and keep the precision of the phrase. "Yesterday" in a line dated 8 May 2023 is 7 May 2023. "Last week" is a span: answer "the week before 8 May 2023", not an invented day. "Last month" is April 2023; "last year" is 2022. A line may already carry a resolved date in brackets; "around" in it means the day is approximate. Never use today's date.
4. When several lines describe the same kind of event on different dates, list them with their dates and pick the one the question asks about.
5. For a list or a count, collect every distinct item from every line, then count the collected items.
6. Prefer the most specific supported detail: a name, a title, a number, a place.
7. When the question asks what someone would do, would like, or is likely to be, reason from what the memories show about that person and commit to the most likely answer.
8. Use only what the memories support. If they hold related information, give the best supported answer. If they hold nothing relevant, set abstain to true.

Reply with JSON only:
{"reasoning":"brief working: the lines you used and how they combine","answer":"the short direct answer","supporting_memory_ids":["id", ...],"abstain":false}`

type readerLine struct {
	id   string
	when time.Time
	seq  int64
	text string
}

// formatReaderContext renders retrieved memories oldest first. Chronological
// order lets the model follow how a fact changed, and removes the temptation
// to treat retrieval rank as correctness.
func formatReaderContext(results []SearchResult, records map[string]MemoryRecord, maxChars int) (string, map[string]string) {
	lines := make([]readerLine, 0, len(results))
	for _, r := range results {
		text := strings.TrimSpace(r.Content)
		if text == "" {
			continue
		}
		line := readerLine{text: text}
		if r.ObservedAt != nil {
			line.when = r.ObservedAt.UTC()
		}
		if rec, ok := records[r.MemoryID]; ok {
			if seq, ok := turnSeqOf(rec); ok {
				line.seq = seq
			}
		}
		line.id = r.MemoryID
		lines = append(lines, line)
	}
	sort.SliceStable(lines, func(i, j int) bool {
		a, b := lines[i], lines[j]
		if !a.when.Equal(b.when) {
			if a.when.IsZero() {
				return false
			}
			if b.when.IsZero() {
				return true
			}
			return a.when.Before(b.when)
		}
		return a.seq < b.seq
	})
	var b strings.Builder
	short := make(map[string]string, len(lines))
	for i, line := range lines {
		id := "m" + strconv.Itoa(i+1)
		date := "undated"
		if !line.when.IsZero() {
			date = line.when.Format("Monday, 2 January 2006")
		}
		entry := "[" + id + "] (" + date + ") " + line.text + "\n"
		if maxChars > 0 && b.Len()+len(entry) > maxChars {
			break
		}
		b.WriteString(entry)
		short[id] = line.id
	}
	return b.String(), short
}

type readerOutput struct {
	Reasoning  string   `json:"reasoning"`
	Answer     string   `json:"answer"`
	Supporting []string `json:"supporting_memory_ids"`
	Abstain    bool     `json:"abstain"`
}

// usesCompletionTokenLimit reports model families that reject max_tokens and a
// non-default temperature on chat completions.
func usesCompletionTokenLimit(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, prefix := range []string{"gpt-5", "o1", "o3", "o4"} {
		if strings.HasPrefix(m, prefix) {
			return true
		}
	}
	return false
}

func (s *Service) callReader(ctx context.Context, cfg ReaderConfig, system, user string) (string, error) {
	payload := map[string]any{
		"model":           cfg.Model,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
	}
	if usesCompletionTokenLimit(cfg.Model) {
		payload["max_completion_tokens"] = 8192
		if effort := strings.TrimSpace(cfg.ReasoningEffort); effort != "" {
			payload["reasoning_effort"] = effort
		}
	} else {
		payload["max_tokens"] = 2048
		payload["temperature"] = 0
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	client := s.readerClient
	if client == nil {
		client = &http.Client{Timeout: cfg.Timeout}
	}
	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("User-Agent", "brainy-reader")
		if key := strings.TrimSpace(cfg.APIKey); key != "" {
			httpReq.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := client.Do(httpReq)
		if err != nil {
			lastErr = err
		} else {
			respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()
			switch {
			case readErr != nil:
				lastErr = readErr
			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				lastErr = fmt.Errorf("reader status %d: %s", resp.StatusCode, truncate(string(respBody), 200))
			case resp.StatusCode < 200 || resp.StatusCode >= 300:
				return "", fmt.Errorf("reader status %d: %s", resp.StatusCode, truncate(string(respBody), 200))
			default:
				return completionText(respBody)
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
		}
	}
	return "", lastErr
}

// readerHandles reports whether the reader path can serve a recall request.
// Point-in-time recall (as_of) and item enumeration keep the structured path:
// both return shapes the reader does not produce.
func readerHandles(req RecallRequest) bool {
	if strings.TrimSpace(req.AsOf) != "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(req.Mode)) {
	case "", "answer", "context":
		return true
	}
	return false
}

// recallWithReader is the reader answer path for POST /recall.
func (s *Service) recallWithReader(ctx context.Context, req RecallRequest) (RecallResponse, error) {
	cfg := s.resolveReaderConfig()
	if !cfg.Configured() {
		return RecallResponse{}, errors.New("recall reader requires a configured model (BRAINY_READER_MODEL or BRAINY_PROVIDER_MODEL with a base URL)")
	}
	topK := req.TopK
	if topK <= 0 {
		topK = readerDefaultTopK
	}
	if topK > readerMaxTopK {
		topK = readerMaxTopK
	}
	hist := req.IncludeHistorical || strings.EqualFold(req.View, "historical") || strings.EqualFold(req.View, "all")
	search, err := s.searchHybrid(ctx, req.TenantID, req.SubjectID, req.Vertical, "", req.Query, SearchOptions{
		IncludeHistorical: hist,
		Limit:             topK,
	})
	if err != nil {
		return RecallResponse{}, err
	}
	out := RecallResponse{
		Mode:     "answer",
		Memories: search.Results,
		Trace:    search.Trace,
		Explain: map[string]any{
			"synthesis":    RecallModeReader,
			"search_mode":  SearchModeHybrid,
			"top_k":        topK,
			"reader_model": cfg.Model,
		},
	}
	if len(search.Results) == 0 {
		out.Abstained = true
		out.AnswerStatus = AnswerNotFound
		return out, nil
	}
	ids := make([]string, 0, len(search.Results))
	for _, r := range search.Results {
		ids = append(ids, r.MemoryID)
	}
	records := s.fetchMemoriesByIDs(ctx, req.TenantID, req.SubjectID, ids)
	maxChars := readerMaxContext
	if req.BudgetTokens > 0 && req.BudgetTokens*4 < maxChars {
		maxChars = req.BudgetTokens * 4
	}
	contextBlock, shortIDs := formatReaderContext(search.Results, records, maxChars)
	out.ContextBlock = contextBlock
	if strings.EqualFold(strings.TrimSpace(req.Mode), "context") {
		return out, nil
	}

	user := "Memories (oldest first):\n" + contextBlock + "\nQuestion: " + strings.TrimSpace(req.Query)
	started := time.Now()
	raw, err := s.callReader(ctx, cfg, readerSystemPrompt, user)
	out.Explain["reader_latency_ms"] = time.Since(started).Milliseconds()
	if err != nil {
		// Retrieval still succeeded: return the context so the caller can
		// answer with its own model instead of receiving nothing.
		out.Explain["reader_error"] = truncate(err.Error(), 200)
		out.AnswerStatus = AnswerInsufficient
		return out, nil
	}
	var parsed readerOutput
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &parsed); err != nil {
		parsed.Answer = strings.TrimSpace(softFreeformAnswer(raw))
	}
	answer := strings.TrimSpace(parsed.Answer)
	if parsed.Abstain || answer == "" {
		out.Abstained = true
		out.AnswerStatus = AnswerNotFound
		return out, nil
	}
	out.Answer = answer
	out.AnswerStatus = AnswerSupported
	supporting := make([]string, 0, len(parsed.Supporting))
	for _, id := range parsed.Supporting {
		if full, ok := shortIDs[strings.Trim(strings.TrimSpace(id), "[]")]; ok {
			supporting = append(supporting, full)
		}
	}
	if len(supporting) > 0 {
		out.Explain["supporting_memory_ids"] = supporting
	}
	if r := strings.TrimSpace(parsed.Reasoning); r != "" {
		out.Explain["reader_reasoning"] = truncate(r, 1200)
	}
	return out, nil
}
