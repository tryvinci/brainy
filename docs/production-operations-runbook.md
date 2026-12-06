# Production Operations Runbook

Operational guide for running Brainy in staging and production (single Postgres + Go API + async extraction worker).

## 1. Environment & Retrieval Configuration

### Core Postgres & pgvector
- `BRAINY_DATABASE_URL`: Postgres 17+ connection URL (`pg_trgm` required; `pgvector` ≥ 0.8 recommended).
- Migrations (`v1..v24`) auto-apply on API startup.
- For subjects with `≤ 5,000` vectors, `SearchByEmbedding` runs an exact scoped scan over `(tenant_id, subject_id)` for 100% recall with zero global-HNSW post-filtering loss. For larger subjects, it raises `hnsw.ef_search` and enables `hnsw.iterative_scan = relaxed_order` on pgvector 0.8+.
- Enable GIN FTS index creation on dedicated instances with `BRAINY_ENSURE_FTS_INDEX=1`.

### Embeddings, Extraction & Reranking
- **Embeddings:** set `BRAINY_EMBEDDING_BASE_URL`, `BRAINY_EMBEDDING_API_KEY`, `BRAINY_EMBEDDING_MODEL` (768-d recommended for pgvector ANN). The worker batches up to 64 memories per `/embeddings` request.
- **Extraction:** set `BRAINY_PROVIDER_BASE_URL`, `BRAINY_PROVIDER_API_KEY`, `BRAINY_PROVIDER_MODEL`. Default `BRAINY_WORKER_CONCURRENCY=4` (tune to `4..16` based on provider rate limits).
- **Conversational bitemporal updates:** set `BRAINY_CONVERSATIONAL_SUPERSESSION=true` (or pass `metadata.supersede_updates: true` per request) to mark LLM `UPDATE` targets as `superseded` while retaining them in historical views.
- **Cross-encoder reranker (optional):** set `BRAINY_RERANK_BASE_URL`, `BRAINY_RERANK_API_KEY`, `BRAINY_RERANK_MODEL` (supports Cohere, Jina, TEI, and vLLM `/rerank` endpoints).
- **Session-window expansion (optional):** set `BRAINY_EXPAND_SESSION_WINDOW=true` or pass `expand_session_window: true` on `POST /recall`.
- **Recall synthesis:** callers can pass `"synthesis": "auto" | "structured" | "llm"` on `POST /recall`. Set `BRAINY_LEFTOVER_COVERING=false` for pure representation + hybrid-retrieval + LLM-synthesis A/B ablations.

## 2. API Key Management & Rotation

Static keys (`BRAINY_API_KEYS="tenant:secret,..."`) and DB-backed keys (`api_keys` table, SHA-256 hashed) are both accepted.

Set `BRAINY_ADMIN_API_KEY` on the API service to enable zero-downtime key management:

```bash
# Issue a new tenant API key (plaintext secret is returned once)
curl -s -X POST "$BRAINY_BASE_URL/admin/keys" \
  -H "Authorization: Bearer $BRAINY_ADMIN_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"tenant_id":"partner-a","label":"prod-primary"}'

# List keys (metadata only — hashes and secrets are never returned)
curl -s "$BRAINY_BASE_URL/admin/keys?tenant_id=partner-a" \
  -H "Authorization: Bearer $BRAINY_ADMIN_API_KEY"

# Rotate a key (revokes old key and returns a new key for the same tenant)
curl -s -X POST "$BRAINY_BASE_URL/admin/keys/$KEY_ID/rotate" \
  -H "Authorization: Bearer $BRAINY_ADMIN_API_KEY"

# Revoke a compromised key immediately
curl -s -X POST "$BRAINY_BASE_URL/admin/keys/$KEY_ID/revoke" \
  -H "Authorization: Bearer $BRAINY_ADMIN_API_KEY"
```

## 3. Backups & Point-in-Time Recovery (PITR)

Recommended SLO targets for GA: **RPO ≤ 5 minutes**, **RTO ≤ 30 minutes**.

1. Enable continuous WAL archiving (`archive_mode = on`) or managed Postgres PITR (Render Postgres Pro / Neon / RDS / Cloud SQL).
2. Take a daily logical snapshot (`pg_dump --format=custom --no-owner "$BRAINY_DATABASE_URL" > brainy-$(date -u +%F).dump`) to encrypted object storage with 30-day retention.
3. Verify restore monthly into a scratch database and run `curl /healthz` + `GET /runtime` (confirm `ann.active=true` and `signatures.match=true`).

## 4. MCP Server & SDK Integration

Build and run the zero-dependency Go MCP server (`cmd/brainy-mcp`):

```bash
go build -o ./bin/brainy-mcp ./cmd/brainy-mcp
```

Example MCP client config:

```json
{
  "mcpServers": {
    "brainy": {
      "command": "/path/to/brainy-mcp",
      "env": {
        "BRAINY_BASE_URL": "http://127.0.0.1:8080",
        "BRAINY_API_KEY": "bk_live_...",
        "BRAINY_TENANT_ID": "acme",
        "BRAINY_SUBJECT_ID": "user-1"
      }
    }
  }
}
```

Official zero-dependency SDKs live in [sdk/python](../sdk/python/README.md) and [sdk/typescript](../sdk/typescript/README.md).

## 5. S6 Qualification Freeze Recipe

Before updating benchmark claims, run a fresh-ingest dual-lane qualification against a live Postgres+pgvector instance (never skip-ingest on an old tenant):

```bash
# 1. Regression gates (must stay 13/13 and 17/17)
python3 evals/run_opmem.py --systems brainy,verbatim --base-url "$BRAINY_BASE_URL"
python3 evals/run_vertical_eval.py --base-url "$BRAINY_BASE_URL"

# 2. Stratified S0 dual-lane baseline (fresh tenant, fail-closed)
cd evals
python3 -m public.locomo.run_s0 --base-url "$BRAINY_BASE_URL" --stratified 180 --seed 1 --fail-closed

# 3. Full LoCoMo n=1540 freeze + LongMemEval-S + BEAM (S6)
python3 -m public.locomo.run_smoke --base-url "$BRAINY_BASE_URL" --conversations 10 --eval-lane industry-search --fail-closed
python3 -m public.locomo.run_smoke --base-url "$BRAINY_BASE_URL" --conversations 10 --eval-lane product-recall --fail-closed
python3 -m public.longmemeval.run --base-url "$BRAINY_BASE_URL" --limit 20 --product-recall --publish
```
