package memory

import (
	"context"
	"sort"
	"strings"

	"brainy/internal/embedding"
)

// ContextualExtractor wraps an Extractor and injects recent conversation /
// related memory context (lexical + semantic) into the ingest request for
// provider compile and accurate UPDATE target_memory_id resolution.
type ContextualExtractor struct {
	inner    Extractor
	store    Store
	embedder embedding.Embedder
	limit    int
}

func NewContextualExtractor(inner Extractor, store Store) *ContextualExtractor {
	if inner == nil {
		inner = NewDeterministicExtractor()
	}
	return &ContextualExtractor{inner: inner, store: store, limit: 12}
}

func (c *ContextualExtractor) WithEmbedder(embedder embedding.Embedder) *ContextualExtractor {
	c.embedder = embedder
	return c
}

func (c *ContextualExtractor) Identity() ExtractorIdentity {
	if ident, ok := c.inner.(interface{ Identity() ExtractorIdentity }); ok {
		return ident.Identity()
	}
	return ExtractorIdentity{Name: "contextual", Provider: "contextual"}
}

func (c *ContextualExtractor) Stats() ExtractorStats {
	if s, ok := c.inner.(interface{ Stats() ExtractorStats }); ok {
		return s.Stats()
	}
	return ExtractorStats{}
}

func ExtractorIdentityOf(e Extractor) ExtractorIdentity {
	if e == nil {
		return ExtractorIdentity{Name: "none", Provider: "none"}
	}
	if ident, ok := e.(interface{ Identity() ExtractorIdentity }); ok {
		return ident.Identity()
	}
	return ExtractorIdentity{Name: "unknown", Provider: "unknown"}
}

func ExtractorStatsOf(e Extractor) ExtractorStats {
	if e == nil {
		return ExtractorStats{}
	}
	if s, ok := e.(interface{ Stats() ExtractorStats }); ok {
		return s.Stats()
	}
	return ExtractorStats{}
}

func (c *ContextualExtractor) Extract(ctx context.Context, req IngestRequest) ([]ExtractedMemory, error) {
	enriched := req
	if c.store != nil {
		ctxBlock := c.buildContextBlock(ctx, req)
		if ctxBlock != "" {
			if enriched.Metadata == nil {
				enriched.Metadata = map[string]any{}
			}
			// Copy metadata map so we do not mutate the queued payload permanently
			// beyond the extract call (idempotent re-runs stay stable).
			meta := make(map[string]any, len(enriched.Metadata)+1)
			for k, v := range enriched.Metadata {
				meta[k] = v
			}
			meta["extract_context"] = ctxBlock
			enriched.Metadata = meta
		}
	}
	return c.inner.Extract(ctx, enriched)
}

func (c *ContextualExtractor) buildContextBlock(ctx context.Context, req IngestRequest) string {
	limit := c.limit
	if limit <= 0 {
		limit = 12
	}
	var b strings.Builder
	seenIDs := make(map[string]struct{}, limit+16)

	// Recent active memories (bounded query when supported to avoid full scans).
	var recent []MemoryRecord
	var recentErr error
	if limited, ok := c.store.(LimitedSubjectLister); ok {
		recent, recentErr = limited.ListMemoriesLimited(ctx, req.TenantID, req.SubjectID, false, limit*2)
	} else {
		recent, recentErr = c.store.ListActiveMemories(ctx, req.TenantID, req.SubjectID)
	}
	if recentErr == nil && len(recent) > 0 {
		b.WriteString("Recent memories:\n")
		n := 0
		for _, mem := range recent {
			if n >= limit {
				break
			}
			content := strings.TrimSpace(mem.Content)
			if content == "" || strings.HasSuffix(content, "?") {
				continue
			}
			writeContextMemoryLine(&b, mem.MemoryID, content)
			if mem.MemoryID != "" {
				seenIDs[mem.MemoryID] = struct{}{}
			}
			n++
		}
	}

	rawParts := make([]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		if t := strings.TrimSpace(m.Content); t != "" {
			rawParts = append(rawParts, t)
		}
	}
	rawText := strings.Join(rawParts, " ")

	// Collect related existing memories from both lexical and semantic channels
	// with [memory_id] tags so the extractor can emit accurate UPDATE targets
	// across long multi-session histories (e.g. knowledge-update).
	related := make([]MemoryRecord, 0, 12)
	appendUnique := func(rec MemoryRecord) {
		content := strings.TrimSpace(rec.Content)
		if content == "" || strings.HasSuffix(content, "?") {
			return
		}
		if rec.MemoryID != "" {
			if _, ok := seenIDs[rec.MemoryID]; ok {
				return
			}
			seenIDs[rec.MemoryID] = struct{}{}
		}
		related = append(related, rec)
	}

	// Semantic lookup when embedder + vector searcher are configured.
	if c.embedder != nil && rawText != "" {
		if searcher, ok := c.store.(embeddingSearcher); ok {
			if vec, err := c.embedder.Embed(ctx, truncateRunes(rawText, 1200)); err == nil && len(vec) > 0 {
				if scores, err := searcher.SearchByEmbedding(ctx, req.TenantID, req.SubjectID, vec, 12); err == nil && len(scores) > 0 {
					type hit struct {
						id    string
						score float64
					}
					hits := make([]hit, 0, len(scores))
					for id, sc := range scores {
						if _, dup := seenIDs[id]; dup {
							continue
						}
						hits = append(hits, hit{id: id, score: sc})
					}
					sort.Slice(hits, func(i, j int) bool {
						if hits[i].score == hits[j].score {
							return hits[i].id < hits[j].id
						}
						return hits[i].score > hits[j].score
					})
					if len(hits) > 8 {
						hits = hits[:8]
					}
					ids := make([]string, len(hits))
					for i, h := range hits {
						ids[i] = h.id
					}
					var fetched map[string]MemoryRecord
					if batch, ok := c.store.(BatchMemoryGetter); ok {
						fetched, _ = batch.GetMemoriesByIDs(ctx, req.TenantID, req.SubjectID, ids)
					}
					for _, id := range ids {
						if fetched != nil {
							if rec, ok := fetched[id]; ok {
								appendUnique(rec)
								continue
							}
						}
						if rec, err := c.store.GetMemory(ctx, req.TenantID, req.SubjectID, id); err == nil {
							appendUnique(rec)
						}
					}
				}
			}
		}
	}

	// Lexical lookup on content-bearing tokens from the new messages.
	toks := contentBearingTokens(tokenize(rawText))
	if len(toks) > 0 {
		patterns := make([]string, 0, len(toks))
		for _, tok := range toks {
			patterns = append(patterns, "%"+tok+"%")
		}
		if hits, err := c.store.SearchActiveMemories(ctx, req.TenantID, req.SubjectID, patterns, 8); err == nil {
			for _, h := range hits {
				appendUnique(h)
				if len(related) >= 12 {
					break
				}
			}
		}
	}

	if len(related) > 0 {
		b.WriteString("Related existing memories:\n")
		for _, h := range related {
			writeContextMemoryLine(&b, h.MemoryID, strings.TrimSpace(h.Content))
		}
	}
	return strings.TrimSpace(b.String())
}

func writeContextMemoryLine(b *strings.Builder, memoryID, content string) {
	b.WriteString("- ")
	if id := strings.TrimSpace(memoryID); id != "" {
		b.WriteString("[")
		b.WriteString(id)
		b.WriteString("] ")
	}
	b.WriteString(truncateRunes(content, 180))
	b.WriteString("\n")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
