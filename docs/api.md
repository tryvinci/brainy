# HTTP API

Brainy is a JSON HTTP service (`cmd/api`). Default listen address `:8080`.
Request bodies are capped at **5 MiB** unless `BRAINY_MAX_BODY_BYTES` is set.

Errors look like:

```json
{"error":{"code":"invalid_json","message":"invalid json body"}}
```

Common codes: `invalid_json`, `bad_request`, `method_not_allowed`, `not_found`,
`unauthorized`, `forbidden`, `conflict`, `request_too_large`.

## Auth

Local Compose (`BRAINY_ENV=local`) does not require a key.

When `BRAINY_API_KEYS` is set (or `BRAINY_ENV=production` /
`BRAINY_REQUIRE_API_KEY=true`), every route except `/healthz` and `/runtime` needs:

- `Authorization: Bearer <key>`, or
- `X-API-Key: <key>`

Keys are `tenant_id:secret` pairs, comma-separated. `*` matches any tenant. A
request `tenant_id` that does not match the key’s tenant is rejected (`403`).

## Routes

| Method | Path | Body / query |
| --- | --- | --- |
| `GET` | `/healthz` | — (plain `ok`) |
| `GET` | `/runtime` | Embedder/extractor identity, fallback counters, ANN status. No secrets. |
| `GET` | `/metrics` | Prometheus text |
| `POST` | `/ingest` | [Ingest](#ingest) |
| `POST` | `/ingest/async` | Same body; `202` + `job_id` |
| `GET` | `/memories/search` | `tenant_id`, `subject_id`, `q`; optional `vertical`, `scope`, `limit`, `include_historical`, `mode` ([Search](#search)) |
| `POST` | `/recall` | [Recall](#recall) |
| `POST` | `/memories/{id}/correct?tenant_id=&subject_id=` | `{"content":"...", "source_text":"..."}` |
| `POST` | `/memories/{id}/suppress?tenant_id=&subject_id=` | empty |
| `POST` | `/memories/{id}/supersede?tenant_id=&subject_id=` | `{"content":"...", "source_text":"..."}` |
| `POST` | `/events` | Domain event (batch supersede / match) |
| `GET` | `/jobs/status` | Queue snapshot |
| `GET` | `/jobs/{id}` | One async job |

Conversation clients: [conversation-ingest.md](./conversation-ingest.md). Prefer
`POST /ingest/async` in production when a worker + provider is configured.

## Ingest

```json
{
  "tenant_id": "demo",
  "subject_id": "user-1",
  "source_type": "conversation",
  "vertical": "marketing",
  "metadata": {
    "session_id": "sess-1",
    "observed_at": "2026-08-15T12:00:00Z"
  },
  "messages": [
    {
      "role": "user",
      "content": "We never use exclamation marks in brand copy.",
      "image_urls": ["https://example.com/cover.jpg"]
    }
  ]
}
```

`image_urls` must be public `http(s)` (no loopback/private hosts). OCR runs when
`tesseract` is on `PATH` (included in the Docker image).

Sync `/ingest` is deterministic (no LLM). `/ingest/async` enqueues a job; poll
`/jobs/{id}` or run `cmd/worker` with `BRAINY_WORKER_MODE=loop`.

## Search

`GET /memories/search?tenant_id=demo&subject_id=user-1&q=...&mode=hybrid&limit=30`

`mode` selects the retrieval path. Omit it to use the server default
(`BRAINY_SEARCH_MODE`).

| `mode` | What runs |
| --- | --- |
| `hybrid` | One dense ranking (pgvector) and one lexical ranking (BM25 with document frequency measured inside the subject), fused by reciprocal rank (k=60). A matched conversation turn can bring the turn before and after it, up to a quarter of `limit`. `limit` caps at 200. |
| `legacy` | The original multi-signal scorer. |

Each hybrid result carries `explain.dense_rank`, `explain.lexical_rank`,
`explain.neighbor_turn` and `explain.session_id` where they apply. The response
`trace.timings_ms` reports `embed`, `dense`, `lexical`, `fetch`, `neighbors`
and `total` in milliseconds.

Hybrid search works best on memories written by the async worker with a
provider configured: each conversation message is stored whole as a turn
episode (speaker and order kept) next to the extracted facts. Set
`BRAINY_EPISODE_MODE=sentence` to keep the older sentence-split episodes.

## Recall

```json
{
  "tenant_id": "demo",
  "subject_id": "user-1",
  "q": "brand voice rules",
  "mode": "enumerate",
  "view": "current",
  "top_k": 30
}
```

`mode`: `context` | `enumerate` | `answer`. `view`: `current` | `historical` | `all`.

`synthesis` selects how an answer is written. Omit it to use the server default
(`BRAINY_RECALL_MODE`).

| `synthesis` | What runs |
| --- | --- |
| `reader` | Hybrid search (`top_k`, default 60, max 200), then one model call over the retrieved memories in date order. Returns `answer`, `answer_status`, `abstained`, the `memories` it read and the `context_block` it was given. `explain.supporting_memory_ids` lists the memories the answer rests on. |
| `structured` | Deterministic answer from typed memories. No model call. |
| `llm` / `auto` | Model answer over the structured evidence packet. |

Reader notes:

- `mode: "context"` returns `context_block` and `memories` with no model call,
  for callers that answer with their own model.
- If the reader model fails, the request still returns `200` with the retrieved
  memories, `answer_status: "insufficient"` and `explain.reader_error`.
- `mode: "enumerate"` and requests with `as_of` always use the structured path.
- The reader model is `BRAINY_READER_MODEL` (falls back to the provider model).
  It needs an OpenAI-compatible `/chat/completions` endpoint with JSON output.

## Environment

See [`.env.example`](../.env.example). Notable knobs:

| Variable | Default | Meaning |
| --- | --- | --- |
| `BRAINY_ENV` | — | `local` skips required API keys |
| `BRAINY_HTTP_ADDR` | `:8080` | Listen address |
| `BRAINY_DATABASE_URL` | local Postgres DSN | Migrations apply on API start |
| `BRAINY_API_KEYS` | empty | `tenant:key,...` |
| `BRAINY_WORKER_MODE` | `once` | `loop` for Compose worker |
| `BRAINY_PROVIDER_*` | empty | OpenAI-compatible extract |
| `BRAINY_EXTRACTION_STRICT` | `false` | Provider extract errors instead of baseline substitution |
| `BRAINY_EMBEDDING_*` | empty | OpenAI-compatible embeddings; else local hash |
| `BRAINY_EMBEDDING_DIMENSIONS` | `0` | Sent only for `text-embedding-3-*` |
| `BRAINY_EMBEDDING_STRICT` | `false` | Provider embed errors instead of 128-d hash |
| `BRAINY_REQUIRE_ANN` | auto | Fail boot if a hosted 768-d embedder lacks pgvector |
| `BRAINY_SEARCH_MODE` | `legacy` | `hybrid` makes dense + BM25 rank fusion the default for `/memories/search` |
| `BRAINY_RECALL_MODE` | — | `reader` makes the reader the default for `/recall` |
| `BRAINY_READER_MODEL` | provider model | Model that writes `/recall` answers. Also `BRAINY_READER_BASE_URL`, `BRAINY_READER_API_KEY`, `BRAINY_READER_REASONING_EFFORT` |
| `BRAINY_EPISODE_MODE` | `turn` with a provider, else `sentence` | `turn` stores each message whole; `sentence` splits it |
| `BRAINY_MAX_BODY_BYTES` | 5 MiB | Request body cap |
| `BRAINY_EVIDENCE_STRICT` | `false` | Fail ingest if raw evidence cannot be written |
