# LoCoMo S0 dual-lane — Phases 1–4 fresh-ingest live run — 2026-12-06

Fresh-ingest, fail-closed LoCoMo S0 stratified 180 benchmark on `dev` SHA `8e28aec`
(Phases 1–4 retrieval, runtime, platform, and worker concurrency fixes).

**Not** full LoCoMo n=1540, **not** a Mem0 same-pin, and **not** a SOTA claim.

| Field | Value |
| --- | --- |
| Tenant prefix | `s0-p14-live` (fresh ingest, 10 convs, 1,571/1,571 jobs completed, 0 failed) |
| Dataset SHA | `79fa87e90f04081343b8c8debecb80a9a6842b76a7aa537dc9fdf651ea698ff4` |
| Sample | stratified 180, seed 1, categories 1–4 (adversarial excluded) |
| Product SHA | `8e28aec2d617f37d16371aa6d9ca05707c438413` (`dev`; includes `67f86f7`, `951858a`, `36e8fd6`, `8e28aec`) |
| Database / ANN | PostgreSQL 18.6 + `pgvector 0.8.1` + `pg_trgm 1.6`, `embedding_vec_768` active (19,851 vectors, 0 mixed dims) |
| Embedder | OpenAI `text-embedding-3-small` @ 768 dims (`BRAINY_EMBEDDING_STRICT=true`, 0 fallbacks) |
| Extractor | OpenAI `gpt-4o-mini` (`BRAINY_EXTRACTION_STRICT=true`, 0 fallbacks) |
| Answerer / Judge | OpenAI `gpt-4o-mini`, judge temp `0.0`, `mem0ai/memory-benchmarks@UnifiedResult-1.0` |
| Recall LLM | `BRAINY_RECALL_LLM=1` |

## Scores

| Lane | Overall | Single-hop (98) | Multi-hop (33) | Temporal (38) | Open-domain (11) | Search p50 / p95 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| **industry-search** (`/memories/search`, top-k 200) | **123/180 (68.3%)** | **71/98 (72.4%)** | **17/33 (51.5%)** | **30/38 (78.9%)** | **5/11 (45.5%)** | 4999 / 8741 ms |
| **product-recall** (`/recall`, top-k 30, hybrid on) | **105/180 (58.3%)** | **71/98 (72.4%)** | **6/33 (18.2%)** | **24/38 (63.2%)** | **4/11 (36.4%)** | 3698 / 6469 ms |

*Latency note:* local p50/p95 in this harness includes live OpenAI query-embedding + synthesis round-trips from an unoptimized dev VM; it is a harness observation, **not** a production SLO.

## Comparison vs prior fail-closed S0 baselines (same seed-1 180)

| Pin | Tenant / Stack | Industry search (top-k 200) | Product `/recall` (top-k 30) |
| --- | --- | ---: | ---: |
| Integrity S0 (2026-08-19) | `integrity-s0-1` (BGE-768 + gpt-oss-120b) | 62/180 (34.4%) | 32/180 (17.8%) |
| `diag-mh-135` industry (2026-08-22) | `diag-mh-135` (skip-ingest) | 62/180 (34.4%) | 19/180 (reader off) → 152/180 (P84 skip-ingest) |
| **Phases 1–4 fresh ingest (2026-12-06)** | **`s0-p14-live` (`text-embedding-3-small @768` + `gpt-4o-mini`)** | **123/180 (68.3%)** | **105/180 (58.3%)** |

Key observation: `industry-search` doubled (`62/180 → 123/180`, **+33.9 pp**) directly from Phase 1 retrieval & harness fixes (`pgvector` per-subject scan, disjunctive OR-FTS, N+1 removal, top-k / context-packing parity). On a fresh `gpt-4o-mini` tenant, `product-recall` jumped `32/180 → 105/180` (+40.5 pp vs `integrity-s0-1`), while remaining **below** the skip-ingest `diag-mh-135` P84 ceiling (`152/180`) and trailing `industry-search` on multi-hop (`6/33` vs `17/33`), confirming that skip-ingest leftover-covering rules do not generalize across extractors and that reader synthesis + multi-hop grounding remain the primary product gap.

## Failure ledger

| Primary bucket | Industry search (57 misses) | Product `/recall` (75 misses) |
| --- | ---: | ---: |
| `READER_MISS` | **23** | **32** |
| `PROOF_MISS` | 16 | 15 |
| `RETRIEVAL_MISS` | 10 | 17 |
| `WRITE_MISS` | 8 | 11 |

On `industry-search`, `RETRIEVAL_MISS` dropped from `35` (`diag-mh-135`) / `18` (`integrity-s0-1`) to **`10`**; `READER_MISS` (`23`) is now the largest failure mode. On `product-recall`, `multi-hop:READER_MISS` (`14`) and `single-hop:READER_MISS` (`12`) dominate the 75 misses.

## Merge gates (same stack & SHA `8e28aec`)

- **OpMem v0 (`evals/run_opmem.py`):** **13/13 (100%)** (vs Verbatim 10/13, 0 infra errors)
- **Marketing Vertical (`evals/run_vertical_eval.py`):** **17/17 (100%)**
- **Marketing MVP (`evals/run_marketing_mvp_benchmark.py`):** `passed: true`

## What this is not

- Not full public LoCoMo n=1540 (last full `/recall` pin remains **11.4%**, `1b5ab3e`).
- Not a frozen Mem0 same-pin (do not mix 123/180 or 105/180 with Mem0's published 92.5% or stale 11/30).
- Not a SOTA claim.

Run IDs: `locomo-s0-p14-live-industry-search-s1-5c8f1b`, `locomo-s0-p14-live-product-recall-s1-f24cb4`.
Retrieval A/B on the same tenant: [embedding-ab-phase14-20261206.md](./embedding-ab-phase14-20261206.md).
