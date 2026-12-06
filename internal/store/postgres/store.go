package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"brainy/internal/memory"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool     *pgxpool.Pool
	jobLease time.Duration
	annReady atomic.Int32 // 0 unknown, 1 ready, -1 unavailable
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	return &Store{pool: pool, jobLease: 30 * time.Second}, nil
}

func NewWithPool(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, jobLease: 30 * time.Second}
}

func NewWithPoolAndLease(pool *pgxpool.Pool, jobLease time.Duration) *Store {
	return &Store{pool: pool, jobLease: jobLease}
}

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func decodeExplain(data []byte) map[string]any {
	if len(data) == 0 {
		return nil
	}

	var explain map[string]any
	_ = json.Unmarshal(data, &explain)
	return explain
}

func decodeMetadata(data []byte) map[string]any {
	if len(data) == 0 {
		return map[string]any{}
	}
	var metadata map[string]any
	if err := json.Unmarshal(data, &metadata); err != nil || metadata == nil {
		return map[string]any{}
	}
	return metadata
}

func metadataEqual(left, right map[string]any) bool {
	leftJSON, err := json.Marshal(left)
	if err != nil {
		return false
	}
	rightJSON, err := json.Marshal(right)
	if err != nil {
		return false
	}
	return string(leftJSON) == string(rightJSON)
}

const memoryRecordSelectCols = `
memory_id, tenant_id, subject_id, kind, content, source_text, source_type, dedupe_key,
status, confidence, extraction_version, explain, created_at, updated_at, corrected_at,
vertical, primitive, label, scope, metadata, lifecycle_state, observed_at,
supersedes_id, superseded_at`

func scanMemoryRow(row pgx.Row) (memory.MemoryRecord, error) {
	var record memory.MemoryRecord
	var rawExplain, rawMetadata []byte
	var correctedAt, observedAt, supersededAt *time.Time
	err := row.Scan(
		&record.MemoryID,
		&record.TenantID,
		&record.SubjectID,
		&record.Kind,
		&record.Content,
		&record.SourceText,
		&record.SourceType,
		&record.DedupeKey,
		&record.Status,
		&record.Confidence,
		&record.ExtractionVersion,
		&rawExplain,
		&record.CreatedAt,
		&record.UpdatedAt,
		&correctedAt,
		&record.Vertical,
		&record.Primitive,
		&record.Label,
		&record.Scope,
		&rawMetadata,
		&record.LifecycleState,
		&observedAt,
		&record.SupersedesID,
		&supersededAt,
	)
	if err != nil {
		return memory.MemoryRecord{}, err
	}
	return hydrateMemoryRecord(record, rawExplain, rawMetadata, correctedAt, observedAt, supersededAt), nil
}

func scanMemoryRowWithRank(row pgx.Row) (memory.MemoryRecord, float64, error) {
	var record memory.MemoryRecord
	var rawExplain, rawMetadata []byte
	var correctedAt, observedAt, supersededAt *time.Time
	var rank float64
	err := row.Scan(
		&record.MemoryID,
		&record.TenantID,
		&record.SubjectID,
		&record.Kind,
		&record.Content,
		&record.SourceText,
		&record.SourceType,
		&record.DedupeKey,
		&record.Status,
		&record.Confidence,
		&record.ExtractionVersion,
		&rawExplain,
		&record.CreatedAt,
		&record.UpdatedAt,
		&correctedAt,
		&record.Vertical,
		&record.Primitive,
		&record.Label,
		&record.Scope,
		&rawMetadata,
		&record.LifecycleState,
		&observedAt,
		&record.SupersedesID,
		&supersededAt,
		&rank,
	)
	if err != nil {
		return memory.MemoryRecord{}, 0, err
	}
	return hydrateMemoryRecord(record, rawExplain, rawMetadata, correctedAt, observedAt, supersededAt), rank, nil
}

func hydrateMemoryRecord(record memory.MemoryRecord, rawExplain, rawMetadata []byte, correctedAt, observedAt, supersededAt *time.Time) memory.MemoryRecord {
	record.Explain = decodeExplain(rawExplain)
	record.Metadata = decodeMetadata(rawMetadata)
	record.CorrectedAt = correctedAt
	// Event time is reported in UTC. A server in another zone would otherwise
	// serialize an evening session as the next calendar day.
	if observedAt != nil {
		utc := observedAt.UTC()
		observedAt = &utc
	}
	record.ObservedAt = observedAt
	record.SupersededAt = supersededAt
	if record.Vertical == "" {
		record.Vertical = memory.VerticalCore
	}
	if record.LifecycleState == "" {
		record.LifecycleState = memory.LifecycleActive
	}
	return record
}

func (s *Store) UpsertMemory(ctx context.Context, record memory.MemoryRecord) (memory.StoreUpsertResult, error) {
	record.Content = memory.SanitizeUTF8(record.Content)
	record.SourceText = memory.SanitizeUTF8(record.SourceText)
	record.Kind = memory.SanitizeUTF8(record.Kind)
	record.SourceType = memory.SanitizeUTF8(record.SourceType)
	record.DedupeKey = memory.SanitizeUTF8(record.DedupeKey)
	record.Vertical = memory.SanitizeUTF8(record.Vertical)
	record.Primitive = memory.SanitizeUTF8(record.Primitive)
	record.Label = memory.SanitizeUTF8(record.Label)
	record.Scope = memory.SanitizeUTF8(record.Scope)
	record.ExtractionVersion = memory.SanitizeUTF8(record.ExtractionVersion)
	explain, err := json.Marshal(record.Explain)
	if err != nil {
		return memory.StoreUpsertResult{}, err
	}
	metadata, err := json.Marshal(record.Metadata)
	if err != nil {
		return memory.StoreUpsertResult{}, err
	}
	if record.Vertical == "" {
		record.Vertical = memory.VerticalCore
	}
	if record.LifecycleState == "" {
		record.LifecycleState = memory.LifecycleActive
	}
	if record.Metadata == nil {
		record.Metadata = map[string]any{}
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return memory.StoreUpsertResult{}, err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	insertRow := tx.QueryRow(ctx, `
INSERT INTO memory_records (
    memory_id, tenant_id, subject_id, kind, content, source_text, source_type, dedupe_key,
    status, confidence, extraction_version, explain, created_at, updated_at,
    vertical, primitive, label, scope, metadata, lifecycle_state, observed_at,
    supersedes_id, superseded_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8,
    $9, $10, $11, $12, $13, $14,
    $15, $16, $17, $18, $19, $20, $21,
    $22, $23
)
ON CONFLICT (tenant_id, subject_id, dedupe_key) DO NOTHING
RETURNING `+memoryRecordSelectCols+`
`, record.MemoryID, record.TenantID, record.SubjectID, record.Kind, record.Content, record.SourceText, record.SourceType, record.DedupeKey, record.Status, record.Confidence, record.ExtractionVersion, explain, record.CreatedAt, record.UpdatedAt, record.Vertical, record.Primitive, record.Label, record.Scope, metadata, record.LifecycleState, record.ObservedAt, record.SupersedesID, record.SupersededAt)

	inserted, err := scanMemoryRow(insertRow)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return memory.StoreUpsertResult{}, err
		}
		return memory.StoreUpsertResult{Record: inserted, State: "created"}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return memory.StoreUpsertResult{}, err
	}

	row := tx.QueryRow(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND dedupe_key = $3
FOR UPDATE
`, record.TenantID, record.SubjectID, record.DedupeKey)
	existing, err := scanMemoryRow(row)
	if err != nil {
		return memory.StoreUpsertResult{}, err
	}

	if existing.Status == memory.StatusSuppressed {
		if err := tx.Commit(ctx); err != nil {
			return memory.StoreUpsertResult{}, err
		}
		return memory.StoreUpsertResult{Record: existing, State: "deduped"}, nil
	}

	if existing.Content == record.Content && existing.Status == memory.StatusActive {
		if metadataEqual(existing.Metadata, record.Metadata) &&
			existing.LifecycleState == record.LifecycleState &&
			existing.Label == record.Label &&
			existing.Scope == record.Scope {
			if err := tx.Commit(ctx); err != nil {
				return memory.StoreUpsertResult{}, err
			}
			return memory.StoreUpsertResult{Record: existing, State: "deduped"}, nil
		}
	}

	record.MemoryID = existing.MemoryID
	record.CreatedAt = existing.CreatedAt
	_, err = tx.Exec(ctx, `
UPDATE memory_records
SET content = $4,
    source_text = $5,
    source_type = $6,
    status = $7,
    confidence = $8,
    extraction_version = $9,
    explain = $10,
    updated_at = $11,
    vertical = $12,
    primitive = $13,
    label = $14,
    scope = $15,
    metadata = $16,
    lifecycle_state = $17,
    observed_at = $18,
    supersedes_id = $19,
    superseded_at = $20
WHERE memory_id = $1 AND tenant_id = $2 AND subject_id = $3
`, record.MemoryID, record.TenantID, record.SubjectID, record.Content, record.SourceText, record.SourceType, record.Status, record.Confidence, record.ExtractionVersion, explain, record.UpdatedAt, record.Vertical, record.Primitive, record.Label, record.Scope, metadata, record.LifecycleState, record.ObservedAt, record.SupersedesID, record.SupersededAt)
	if err != nil {
		return memory.StoreUpsertResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return memory.StoreUpsertResult{}, err
	}
	return memory.StoreUpsertResult{Record: record, State: "updated"}, nil
}

func (s *Store) ListActiveMemories(ctx context.Context, tenantID, subjectID string) ([]memory.MemoryRecord, error) {
	return s.ListMemories(ctx, tenantID, subjectID, false)
}

func (s *Store) ListMemories(ctx context.Context, tenantID, subjectID string, includeSuperseded bool) ([]memory.MemoryRecord, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if includeSuperseded {
		rows, err = s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ($4, $5)
ORDER BY updated_at DESC, memory_id ASC
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuppressed)
	} else {
		rows, err = s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ($4, $5, $6)
ORDER BY updated_at DESC, memory_id ASC
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuperseded, memory.LifecycleSuppressed)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []memory.MemoryRecord
	for rows.Next() {
		record, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

// ListMemoriesLimited is the hot-path subject corpus scan with an explicit cap
// (program Phase 1 / MEM-015). Prefer this over unbounded ListMemories.
func (s *Store) ListMemoriesLimited(ctx context.Context, tenantID, subjectID string, includeSuperseded bool, limit int) ([]memory.MemoryRecord, error) {
	if limit <= 0 {
		limit = 400
	}
	var (
		rows pgx.Rows
		err  error
	)
	if includeSuperseded {
		rows, err = s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ($4, $5)
ORDER BY updated_at DESC, memory_id ASC
LIMIT $6
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuppressed, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ($4, $5, $6)
ORDER BY updated_at DESC, memory_id ASC
LIMIT $7
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuperseded, memory.LifecycleSuppressed, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]memory.MemoryRecord, 0, limit)
	for rows.Next() {
		record, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) ListMemoriesBySessionIDs(ctx context.Context, tenantID, subjectID string, sessionIDs []string, includeSuperseded bool, perSession int) ([]memory.MemoryRecord, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	if len(sessionIDs) > 8 {
		sessionIDs = sessionIDs[:8]
	}
	// Conversational sessions exceed 80 rows; leftover covering needs the
	// late-session line that sits with the object (photo/caption) FTS hit.
	if perSession <= 0 || perSession > memory.LeftoverCoveringSessionListPer {
		perSession = memory.LeftoverCoveringSessionListPer
	}
	var (
		rows pgx.Rows
		err  error
	)
	cols := memoryRecordSelectCols
	if includeSuperseded {
		rows, err = s.pool.Query(ctx, `
SELECT `+cols+`
FROM (
  SELECT `+cols+`,
         row_number() OVER (PARTITION BY metadata->>'session_id' ORDER BY updated_at DESC, memory_id ASC) AS rn
  FROM memory_records
  WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
    AND lifecycle_state NOT IN ($4, $5)
    AND metadata->>'session_id' = ANY($6)
) q
WHERE q.rn <= $7
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuppressed, sessionIDs, perSession)
	} else {
		rows, err = s.pool.Query(ctx, `
SELECT `+cols+`
FROM (
  SELECT `+cols+`,
         row_number() OVER (PARTITION BY metadata->>'session_id' ORDER BY updated_at DESC, memory_id ASC) AS rn
  FROM memory_records
  WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
    AND lifecycle_state NOT IN ($4, $5, $6)
    AND metadata->>'session_id' = ANY($7)
) q
WHERE q.rn <= $8
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuperseded, memory.LifecycleSuppressed, sessionIDs, perSession)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []memory.MemoryRecord
	for rows.Next() {
		record, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) SearchActiveMemories(ctx context.Context, tenantID, subjectID string, patterns []string, limit int) ([]memory.MemoryRecord, error) {
	return s.SearchMemories(ctx, tenantID, subjectID, patterns, limit, false)
}

func (s *Store) SearchMemories(ctx context.Context, tenantID, subjectID string, patterns []string, limit int, includeSuperseded bool) ([]memory.MemoryRecord, error) {
	recs, _, err := s.SearchMemoriesRanked(ctx, tenantID, subjectID, patterns, limit, includeSuperseded)
	return recs, err
}

// ftsQueryFromPatterns builds a safe disjunctive OR tsquery ("tok1 | tok2")
// from ILIKE patterns. Using OR instead of plainto_tsquery (all-terms AND)
// avoids empty FTS hits on multi-word natural-language questions while letting
// ts_rank_cd rank multi-term matches highest.
func ftsQueryFromPatterns(patterns []string) string {
	terms := make([]string, 0, len(patterns))
	seen := make(map[string]struct{}, len(patterns))
	for _, p := range patterns {
		raw := strings.ToLower(strings.Trim(p, "% "))
		if raw == "" {
			continue
		}
		var buf strings.Builder
		flush := func() {
			if buf.Len() >= 2 {
				tok := buf.String()
				if _, ok := seen[tok]; !ok && len(terms) < 24 {
					seen[tok] = struct{}{}
					terms = append(terms, tok)
				}
			}
			buf.Reset()
		}
		for i := 0; i < len(raw); i++ {
			c := raw[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				buf.WriteByte(c)
			} else {
				flush()
			}
		}
		flush()
		if len(terms) >= 24 {
			break
		}
	}
	if len(terms) == 0 {
		return ""
	}
	return strings.Join(terms, " | ")
}

func (s *Store) searchMemoriesFTS(ctx context.Context, tenantID, subjectID, query string, limit int, includeSuperseded bool) ([]memory.MemoryRecord, error) {
	recs, _, err := s.searchMemoriesFTSRanked(ctx, tenantID, subjectID, query, limit, includeSuperseded)
	return recs, err
}

// SearchMemoriesRanked returns memories plus normalized FTS ranks when available.
// Returns nil ranks on ILIKE fallback so callers fall back to token coverage
// instead of zeroing the lexical channel.
func (s *Store) SearchMemoriesRanked(ctx context.Context, tenantID, subjectID string, patterns []string, limit int, includeSuperseded bool) ([]memory.MemoryRecord, map[string]float64, error) {
	if limit <= 0 {
		limit = 100
	}
	query := ftsQueryFromPatterns(patterns)
	if query != "" {
		if results, ranks, err := s.searchMemoriesFTSRanked(ctx, tenantID, subjectID, query, limit, includeSuperseded); err == nil && len(results) > 0 {
			return results, ranks, nil
		}
	}
	recs, err := s.searchMemoriesILIKE(ctx, tenantID, subjectID, patterns, limit, includeSuperseded)
	return recs, nil, err
}

func (s *Store) searchMemoriesFTSRanked(ctx context.Context, tenantID, subjectID, query string, limit int, includeSuperseded bool) ([]memory.MemoryRecord, map[string]float64, error) {
	sql := `
WITH q AS (SELECT to_tsquery('english', $4) AS tsq)
SELECT ` + memoryRecordSelectCols + `,
       ts_rank_cd(content_tsv, q.tsq, 1) AS lex_rank
FROM memory_records, q
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ('archived', 'suppressed'`
	if !includeSuperseded {
		sql += `, 'superseded'`
	}
	sql += `)
  AND content_tsv IS NOT NULL
  AND q.tsq <> ''::tsquery
  AND content_tsv @@ q.tsq
ORDER BY lex_rank DESC, updated_at DESC
LIMIT $5`
	rows, err := s.pool.Query(ctx, sql, tenantID, subjectID, memory.StatusActive, query, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := make([]memory.MemoryRecord, 0, limit)
	rawRanks := make([]float64, 0, limit)
	var maxRank float64
	for rows.Next() {
		rec, rank, err := scanMemoryRowWithRank(rows)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, rec)
		rawRanks = append(rawRanks, rank)
		if rank > maxRank {
			maxRank = rank
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(out) == 0 {
		return nil, nil, nil
	}
	ranks := make(map[string]float64, len(out))
	for i, rec := range out {
		norm := rawRanks[i]
		if maxRank > 0 {
			norm = rawRanks[i] / maxRank
		}
		ranks[rec.MemoryID] = norm
	}
	return out, ranks, nil
}

// ftsTermsFromPatterns returns the sanitized lexical terms behind an OR query.
func ftsTermsFromPatterns(patterns []string) []string {
	q := ftsQueryFromPatterns(patterns)
	if q == "" {
		return nil
	}
	return strings.Split(q, " | ")
}

// SearchMemoriesBM25 ranks a subject's memories by an IDF-weighted lexical
// score. ts_rank_cd has no inverse document frequency, so in an OR query a
// speaker name that appears in every turn weighs as much as the one rare word
// that identifies the answer. Here each matched term contributes its BM25 IDF
// (document frequency measured inside the subject), with BM25 length
// normalization. Term frequency is treated as binary: memories are a sentence
// or a turn, where tf is almost always 1.
func (s *Store) SearchMemoriesBM25(ctx context.Context, tenantID, subjectID string, patterns []string, limit int, includeSuperseded bool) ([]memory.MemoryRecord, map[string]float64, error) {
	if limit <= 0 {
		limit = 100
	}
	terms := ftsTermsFromPatterns(patterns)
	if len(terms) == 0 {
		return nil, nil, nil
	}
	lifecycle := `('archived', 'suppressed', 'superseded')`
	if includeSuperseded {
		lifecycle = `('archived', 'suppressed')`
	}
	// Subject first: the btree on (tenant_id, subject_id) bounds the scan to one
	// subject. Driving from the global GIN index instead would visit every
	// tenant's rows for a common query word before filtering.
	sql := `
WITH terms AS (
  SELECT t AS term, to_tsquery('english', t) AS tq FROM unnest($4::text[]) AS t
),
subj AS MATERIALIZED (
  SELECT m.memory_id, m.content_tsv, greatest(length(m.content), 1)::float8 AS len
  FROM memory_records m
  WHERE m.tenant_id = $1 AND m.subject_id = $2 AND m.status = $3
    AND m.lifecycle_state NOT IN ` + lifecycle + `
    AND m.content_tsv IS NOT NULL
),
hits AS MATERIALIZED (
  SELECT sc.memory_id, sc.len, t.term
  FROM subj sc JOIN terms t ON t.tq <> ''::tsquery AND sc.content_tsv @@ t.tq
),
df AS MATERIALIZED (SELECT term, count(*)::float8 AS n FROM hits GROUP BY term),
tot AS MATERIALIZED (
  SELECT greatest(count(*), 1)::float8 AS n, greatest(avg(len), 1)::float8 AS avglen FROM subj
),
scored AS (
  SELECT h.memory_id,
         sum(ln(1 + (tot.n - df.n + 0.5) / (df.n + 0.5)))
           * 2.2 / (1 + 1.2 * (0.25 + 0.75 * max(h.len) / max(tot.avglen))) AS lex_rank
  FROM hits h JOIN df USING (term) CROSS JOIN tot
  GROUP BY h.memory_id
)
SELECT ` + memoryRecordSelectCols + `, scored.lex_rank
FROM memory_records JOIN scored USING (memory_id)
ORDER BY scored.lex_rank DESC, updated_at DESC
LIMIT $5`
	rows, err := s.pool.Query(ctx, sql, tenantID, subjectID, memory.StatusActive, terms, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := make([]memory.MemoryRecord, 0, limit)
	ranks := make(map[string]float64, limit)
	for rows.Next() {
		rec, rank, err := scanMemoryRowWithRank(rows)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, rec)
		ranks[rec.MemoryID] = rank
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return out, ranks, nil
}

// ListSessionEpisodes returns the verbatim turn episodes of the given sessions
// so a retrieved turn can be read with the turns around it.
func (s *Store) ListSessionEpisodes(ctx context.Context, tenantID, subjectID string, sessionIDs []string, limit int) ([]memory.MemoryRecord, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 2000
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND primitive = 'episode'
  AND lifecycle_state NOT IN ('archived', 'suppressed')
  AND metadata->>'session_id' = ANY($4)
LIMIT $5
`, tenantID, subjectID, memory.StatusActive, sessionIDs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory.MemoryRecord
	for rows.Next() {
		record, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) searchMemoriesILIKE(ctx context.Context, tenantID, subjectID string, patterns []string, limit int, includeSuperseded bool) ([]memory.MemoryRecord, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if includeSuperseded {
		rows, err = s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ($4, $5)
  AND content ILIKE ANY($6)
ORDER BY updated_at DESC
LIMIT $7
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuppressed, patterns, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND status = $3
  AND lifecycle_state NOT IN ($4, $5, $6)
  AND content ILIKE ANY($7)
ORDER BY updated_at DESC
LIMIT $8
`, tenantID, subjectID, memory.StatusActive, memory.LifecycleArchived, memory.LifecycleSuperseded, memory.LifecycleSuppressed, patterns, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memory.MemoryRecord
	for rows.Next() {
		record, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (s *Store) GetMemory(ctx context.Context, tenantID, subjectID, memoryID string) (memory.MemoryRecord, error) {
	row := s.pool.QueryRow(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND memory_id = $3
`, tenantID, subjectID, memoryID)
	record, err := scanMemoryRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.MemoryRecord{}, memory.ErrMemoryNotFound
		}
		return memory.MemoryRecord{}, err
	}
	return record, nil
}

// GetMemoriesByIDs fetches a batch of memories in a single SQL round-trip.
func (s *Store) GetMemoriesByIDs(ctx context.Context, tenantID, subjectID string, ids []string) (map[string]memory.MemoryRecord, error) {
	if len(ids) == 0 {
		return map[string]memory.MemoryRecord{}, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND memory_id = ANY($3)
`, tenantID, subjectID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]memory.MemoryRecord, len(ids))
	for rows.Next() {
		rec, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out[rec.MemoryID] = rec
	}
	return out, rows.Err()
}

func (s *Store) MarkSuperseded(ctx context.Context, tenantID, subjectID, memoryID string) error {
	now := time.Now().UTC()
	commandTag, err := s.pool.Exec(ctx, `
UPDATE memory_records
SET lifecycle_state = $4,
    superseded_at = $5,
    updated_at = $5
WHERE tenant_id = $1 AND subject_id = $2 AND memory_id = $3
`, tenantID, subjectID, memoryID, memory.LifecycleSuperseded, now)
	if err != nil {
		return err
	}
	if commandTag.RowsAffected() == 0 {
		return memory.ErrMemoryNotFound
	}
	return nil
}

func (s *Store) SuppressMemory(ctx context.Context, tenantID, subjectID, memoryID string) error {
	commandTag, err := s.pool.Exec(ctx, `
UPDATE memory_records
SET status = $4, updated_at = $5
WHERE tenant_id = $1 AND subject_id = $2 AND memory_id = $3
`, tenantID, subjectID, memoryID, memory.StatusSuppressed, time.Now().UTC())
	if err != nil {
		return err
	}
	if commandTag.RowsAffected() == 0 {
		return memory.ErrMemoryNotFound
	}
	return nil
}

func (s *Store) CorrectMemory(ctx context.Context, tenantID, subjectID, memoryID, content, sourceText string) (memory.MemoryRecord, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return memory.MemoryRecord{}, err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var record memory.MemoryRecord
	row := tx.QueryRow(ctx, `
SELECT `+memoryRecordSelectCols+`
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND memory_id = $3
FOR UPDATE
`, tenantID, subjectID, memoryID)
	record, err = scanMemoryRow(row)
	if err != nil {
		return memory.MemoryRecord{}, err
	}

	previousContent := record.Content
	now := time.Now().UTC()
	record.Content = content
	record.SourceText = sourceText
	record.DedupeKey = memory.DedupeKey(tenantID, subjectID, record.Kind, content)
	record.Status = memory.StatusActive
	record.UpdatedAt = now
	record.CorrectedAt = &now

	var duplicateMemoryID string
	err = tx.QueryRow(ctx, `
SELECT memory_id
FROM memory_records
WHERE tenant_id = $1 AND subject_id = $2 AND dedupe_key = $3 AND memory_id <> $4
LIMIT 1
`, tenantID, subjectID, record.DedupeKey, memoryID).Scan(&duplicateMemoryID)
	if err == nil {
		return memory.MemoryRecord{}, memory.ErrMemoryConflict
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return memory.MemoryRecord{}, err
	}

	explain, err := json.Marshal(record.Explain)
	if err != nil {
		return memory.MemoryRecord{}, err
	}

	if _, err := tx.Exec(ctx, `
UPDATE memory_records
SET content = $4,
    source_text = $5,
    dedupe_key = $6,
    status = $7,
    explain = $8,
    updated_at = $9,
    corrected_at = $10
WHERE memory_id = $1 AND tenant_id = $2 AND subject_id = $3
`, record.MemoryID, record.TenantID, record.SubjectID, record.Content, record.SourceText, record.DedupeKey, record.Status, explain, record.UpdatedAt, record.CorrectedAt); err != nil {
		return memory.MemoryRecord{}, err
	}

	historyID := fmt.Sprintf("hist_%d", now.UnixNano())
	if _, err := tx.Exec(ctx, `
INSERT INTO correction_history (
    history_id, memory_id, tenant_id, subject_id, previous_content, corrected_content, source_text, corrected_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
`, historyID, memoryID, tenantID, subjectID, previousContent, content, sourceText, now); err != nil {
		return memory.MemoryRecord{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return memory.MemoryRecord{}, err
	}
	return record, nil
}

func (s *Store) EnqueueIngestJob(ctx context.Context, ingestID, jobID, idempotencyKey string, req memory.IngestRequest) (memory.EnqueueResult, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return memory.EnqueueResult{}, err
	}

	now := time.Now().UTC()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return memory.EnqueueResult{}, err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if idempotencyKey != "" {
		var existingIngestID, existingJobID string
		err := tx.QueryRow(ctx, `
SELECT ingest_id, (
    SELECT job_id FROM extraction_jobs WHERE ingest_id = raw_ingests.ingest_id LIMIT 1
)
FROM raw_ingests
WHERE idempotency_key = $1
`, idempotencyKey).Scan(&existingIngestID, &existingJobID)
		if err == nil {
			_ = tx.Rollback(ctx)
			return memory.EnqueueResult{
				IngestID:  existingIngestID,
				JobID:     existingJobID,
				Accepted:  true,
				Duplicate: true,
			}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return memory.EnqueueResult{}, err
		}
	}

	if _, err := tx.Exec(ctx, `
INSERT INTO raw_ingests (
    ingest_id, tenant_id, subject_id, source_type, payload, status, idempotency_key, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
`, ingestID, req.TenantID, req.SubjectID, req.SourceType, payload, memory.RawIngestStatusPending, idempotencyKey, now, now); err != nil {
		return memory.EnqueueResult{}, err
	}

	if _, err := tx.Exec(ctx, `
INSERT INTO extraction_jobs (
    job_id, ingest_id, status, attempts, max_attempts, lease_expires_at, created_at, updated_at
) VALUES (
    $1, $2, $3, 0, 3, NULL, $4, $5
)
`, jobID, ingestID, memory.JobStatusPending, now, now); err != nil {
		return memory.EnqueueResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return memory.EnqueueResult{}, err
	}
	return memory.EnqueueResult{
		IngestID:  ingestID,
		JobID:     jobID,
		Accepted:  true,
		Duplicate: false,
	}, nil
}

func (s *Store) ClaimNextExtractionJob(ctx context.Context) (memory.ExtractionJob, bool, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return memory.ExtractionJob{}, false, err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	now := time.Now().UTC()
	// Serialize within (tenant_id, subject_id): do not claim a later job while an
	// earlier same-subject job is still pending or held under a live lease.
	// Expired in_progress leases remain reclaimable (they match the outer WHERE).
	row := tx.QueryRow(ctx, `
SELECT j.job_id, j.ingest_id, j.attempts, j.max_attempts, j.created_at, i.payload
FROM extraction_jobs j
JOIN raw_ingests i ON i.ingest_id = j.ingest_id
WHERE (j.status = $1 OR (j.status = $2 AND j.lease_expires_at <= $3))
  AND j.attempts < j.max_attempts
  AND NOT EXISTS (
    SELECT 1
    FROM extraction_jobs j2
    JOIN raw_ingests i2 ON i2.ingest_id = j2.ingest_id
    WHERE i2.tenant_id = i.tenant_id
      AND i2.subject_id = i.subject_id
      AND j2.created_at < j.created_at
      AND (
        j2.status = $1
        OR (j2.status = $2 AND j2.lease_expires_at > $3)
      )
  )
ORDER BY j.created_at ASC
FOR UPDATE OF j SKIP LOCKED
LIMIT 1
`, memory.JobStatusPending, memory.JobStatusInProgress, now)

	var job memory.ExtractionJob
	var payload []byte
	if err := row.Scan(&job.JobID, &job.IngestID, &job.Attempts, &job.MaxAttempts, &job.CreatedAt, &payload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ExtractionJob{}, false, nil
		}
		return memory.ExtractionJob{}, false, err
	}

	if err := json.Unmarshal(payload, &job.Request); err != nil {
		return memory.ExtractionJob{}, false, err
	}

	backoff := s.jobLease * time.Duration(1<<min(job.Attempts, 6))
	leaseOwner := newLeaseOwner()
	if _, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, attempts = attempts + 1, updated_at = $3, lease_expires_at = $4,
    lease_owner = $5, last_heartbeat_at = $3
WHERE job_id = $1
`, job.JobID, memory.JobStatusInProgress, now, now.Add(backoff), leaseOwner); err != nil {
		return memory.ExtractionJob{}, false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return memory.ExtractionJob{}, false, err
	}
	job.Attempts++
	job.LeaseOwner = leaseOwner
	return job, true, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// newLeaseOwner returns a random per-claim fencing token. Cryptographically
// random so a reclaimed lease cannot be forged by guessing the owner.
func newLeaseOwner() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Fall back to a timestamp+sequence token rather than blocking a claim.
		return fmt.Sprintf("lo_%d", time.Now().UTC().UnixNano())
	}
	return "lo_" + hex.EncodeToString(b[:])
}

func (s *Store) CompleteExtractionJob(ctx context.Context, jobID, ingestID string) error {
	now := time.Now().UTC()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, updated_at = $3, processed_at = $3, lease_expires_at = NULL
WHERE job_id = $1
`, jobID, memory.JobStatusCompleted, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE raw_ingests
SET status = $2, updated_at = $3, processed_at = $3
WHERE ingest_id = $1
`, ingestID, memory.RawIngestStatusProcessed, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) FailExtractionJob(ctx context.Context, jobID, ingestID, reason string) error {
	now := time.Now().UTC()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var attempts, maxAttempts int
	err = tx.QueryRow(ctx, `
SELECT attempts, max_attempts FROM extraction_jobs WHERE job_id = $1
`, jobID).Scan(&attempts, &maxAttempts)
	if err != nil {
		return err
	}

	if attempts >= maxAttempts {
		deadLetterID := fmt.Sprintf("dl_%d", now.UnixNano())
		if _, err := tx.Exec(ctx, `
INSERT INTO dead_letter_jobs (
    dead_letter_id, job_id, ingest_id, failure_reason, attempts, created_at, dead_lettered_at
) VALUES ($1, $2, $3, $4, $5, $6, $6)
`, deadLetterID, jobID, ingestID, reason, attempts, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, failure_reason = $3, updated_at = $4, lease_expires_at = NULL
WHERE job_id = $1
`, jobID, memory.JobStatusFailed, reason, now); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, failure_reason = $3, updated_at = $4, lease_expires_at = NULL
WHERE job_id = $1
`, jobID, memory.JobStatusPending, reason, now); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `
UPDATE raw_ingests
SET status = $2, updated_at = $3
WHERE ingest_id = $1
`, ingestID, memory.RawIngestStatusFailed, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// HeartbeatExtractionJob renews the lease of an in-progress job, but only for
// the owner that currently holds it. A reclaimed job (owner changed) or an
// already-terminal job is left untouched.
func (s *Store) HeartbeatExtractionJob(ctx context.Context, jobID, leaseOwner string) error {
	now := time.Now().UTC()
	tag, err := s.pool.Exec(ctx, `
UPDATE extraction_jobs
SET lease_expires_at = $3, last_heartbeat_at = $4, updated_at = $4
WHERE job_id = $1 AND lease_owner = $2 AND status = $5
`, jobID, leaseOwner, now.Add(s.jobLease), now, memory.JobStatusInProgress)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return memory.ErrLeaseLost
	}
	return nil
}

// CompleteExtractionJobFenced marks a job completed only when the caller still
// owns the lease. If the lease was reclaimed, it returns ErrLeaseLost and the
// worker must not treat its results as committed.
func (s *Store) CompleteExtractionJobFenced(ctx context.Context, jobID, ingestID, leaseOwner string) error {
	now := time.Now().UTC()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	tag, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, updated_at = $3, processed_at = $3, lease_expires_at = NULL, lease_owner = NULL
WHERE job_id = $1 AND lease_owner = $4 AND status = $5
`, jobID, memory.JobStatusCompleted, now, leaseOwner, memory.JobStatusInProgress)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return memory.ErrLeaseLost
	}
	if _, err := tx.Exec(ctx, `
UPDATE raw_ingests
SET status = $2, updated_at = $3, processed_at = $3
WHERE ingest_id = $1
`, ingestID, memory.RawIngestStatusProcessed, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FailExtractionJobFenced fails or re-queues a job only when the caller still
// owns the lease. If the lease was reclaimed, it returns ErrLeaseLost and the
// old worker must not mutate job state.
func (s *Store) FailExtractionJobFenced(ctx context.Context, jobID, ingestID, leaseOwner, reason string) error {
	now := time.Now().UTC()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var attempts, maxAttempts int
	err = tx.QueryRow(ctx, `
SELECT attempts, max_attempts FROM extraction_jobs
WHERE job_id = $1 AND lease_owner = $2 AND status = $3
`, jobID, leaseOwner, memory.JobStatusInProgress).Scan(&attempts, &maxAttempts)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.ErrLeaseLost
		}
		return err
	}

	if attempts >= maxAttempts {
		deadLetterID := fmt.Sprintf("dl_%d", now.UnixNano())
		if _, err := tx.Exec(ctx, `
INSERT INTO dead_letter_jobs (
    dead_letter_id, job_id, ingest_id, failure_reason, attempts, created_at, dead_lettered_at
) VALUES ($1, $2, $3, $4, $5, $6, $6)
`, deadLetterID, jobID, ingestID, reason, attempts, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, failure_reason = $3, updated_at = $4, lease_expires_at = NULL, lease_owner = NULL
WHERE job_id = $1
`, jobID, memory.JobStatusFailed, reason, now); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `
UPDATE extraction_jobs
SET status = $2, failure_reason = $3, updated_at = $4, lease_expires_at = NULL, lease_owner = NULL
WHERE job_id = $1
`, jobID, memory.JobStatusPending, reason, now); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `
UPDATE raw_ingests
SET status = $2, updated_at = $3
WHERE ingest_id = $1
`, ingestID, memory.RawIngestStatusFailed, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) GetExtractionJob(ctx context.Context, jobID string) (memory.JobStatusInfo, bool, error) {
	var info memory.JobStatusInfo
	err := s.pool.QueryRow(ctx, `
SELECT j.job_id, j.ingest_id, j.status, COALESCE(j.failure_reason, ''), i.tenant_id, i.subject_id
FROM extraction_jobs j
JOIN raw_ingests i ON i.ingest_id = j.ingest_id
WHERE j.job_id = $1
`, jobID).Scan(&info.JobID, &info.IngestID, &info.Status, &info.Reason, &info.TenantID, &info.SubjectID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return memory.JobStatusInfo{}, false, nil
		}
		return memory.JobStatusInfo{}, false, err
	}
	return info, true, nil
}

func (s *Store) CountSubjectJobs(ctx context.Context, tenantID, subjectID string) (memory.SubjectJobCounts, error) {
	var c memory.SubjectJobCounts
	rows, err := s.pool.Query(ctx, `
SELECT j.status, COUNT(*)
FROM extraction_jobs j
JOIN raw_ingests i ON i.ingest_id = j.ingest_id
WHERE i.tenant_id = $1 AND i.subject_id = $2
GROUP BY j.status
`, tenantID, subjectID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return c, err
		}
		switch status {
		case memory.JobStatusPending:
			c.Pending = n
		case memory.JobStatusInProgress:
			c.InProgress = n
		case memory.JobStatusFailed:
			c.Failed = n
		case memory.JobStatusCompleted:
			c.Completed = n
		}
	}
	c.Open = c.Pending + c.InProgress
	return c, rows.Err()
}
