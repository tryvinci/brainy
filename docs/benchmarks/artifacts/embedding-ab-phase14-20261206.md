# Embedding A/B — Phases 1–4 retrieval lift (2026-12-06)

Gold-object `recall@k` / `MRR` from `/memories/search?limit=200` (**retrieval metric, not QA accuracy**).
Fresh fail-closed tenant `s0-p14-live` (1,571/1,571 extraction jobs completed, 19,851 vectors @ 768 dims, 0 fallbacks).
Dataset SHA `79fa87e90f04081343b8c8debecb80a9a6842b76a7aa537dc9fdf651ea698ff4`, stratified 180, seed 1.
Product SHA: `8e28aec2d617f37d16371aa6d9ca05707c438413` (`dev`).

## Before vs After (same embedder: OpenAI `text-embedding-3-small @768`)

| Arm / Pin | r@10 | r@30 | r@100 | r@200 | MRR | dense/q | lex/q | tok/q |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| OpenAI small @768 (2026-08-20, `integrity-s0-1`) | 0.333 | 0.400 | 0.517 | 0.544 | 0.197 | 4.1 | 117.1 | 1349 |
| **OpenAI small @768 (2026-12-06, Phases 1–4, `s0-p14-live`)** | **0.583** | **0.656** | **0.744** | **0.794** | **0.417** | **76.0** | **99.5** | **1852** |
| **Delta** | **+25.0 pp** | **+25.6 pp** | **+22.7 pp** | **+25.0 pp** | **+0.220 (2.12×)** | **+71.9 (18.5×)** | -17.6 | +503 |

## Runtime verification

- `signatures.api = signatures.worker = openai-compatible|text-embedding-3-small|768` (`match: true`)
- `ann.has_pgvector = true`, `ann.has_embedding_vec_768 = true`, `ann.active = true`, `mixed_dimensions = false`
- `dim_histogram = {"768": 19851}`, `model_histogram = {"text-embedding-3-small": 19851}`

## Mechanism

1. **Per-subject exact cosine scan (`<= 5000` vectors) + `hnsw.iterative_scan` (`> 5000`)** in `internal/store/postgres/embedding.go` eliminated global HNSW `ef_search=40` post-filter starvation (which previously capped dense admission at ~4.1 candidates/query across a multi-subject table).
2. **Disjunctive OR-FTS ranked by `ts_rank_cd`** in `internal/store/postgres/store.go` replaced all-terms-AND `plainto_tsquery` (which silently fell back to unranked ILIKE on long natural-language questions) and removed the 200× N+1 per-ID fetch.
3. **Deterministic dense-hit admission + `overfetch` (`50–200`)** in `internal/memory/hybrid.go` / `service.go` raised mean dense admission from `4.1 → 76.0` candidates/query (`18.5×`), pushing `r@10` from `0.333 → 0.583`, `r@200` from `0.544 → 0.794`, and `MRR` from `0.197 → 0.417` (`2.12×`).

Paired QA pin on the same tenant: [locomo-s0-phase14-20261206.md](./locomo-s0-phase14-20261206.md).
Prior baseline: [embedding-ab-20260820.md](./embedding-ab-20260820.md).
