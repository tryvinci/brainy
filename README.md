# Brainy

[![Test](https://github.com/tryvinci/brainy/actions/workflows/test.yml/badge.svg?branch=dev)](https://github.com/tryvinci/brainy/actions/workflows/test.yml)
[![Docker smoke](https://github.com/tryvinci/brainy/actions/workflows/docker-smoke.yml/badge.svg?branch=dev)](https://github.com/tryvinci/brainy/actions/workflows/docker-smoke.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/tryvinci/brainy)](https://github.com/tryvinci/brainy/blob/dev/go.mod)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

Self-hosted **memory for agents**: ingest conversations, persist facts, search,
and recall — with current-state, corrections, and YAML vertical packs.

Marketing is the first pack. The runtime is domain-agnostic: verticals are
configuration, not forked schemas.

## Why Brainy

Most memory layers stop at “embed it and hope.” Brainy is an HTTP service with
an async worker and Postgres, built so memories can be **governed**:

- **Write** — sync ingest (offline, deterministic) or async extract (optional LLM)
- **Read** — lexical + hybrid search, plus `/recall` (`context` / `enumerate` / `answer`)
- **Govern** — correct, suppress, supersede; current-state views; tenant isolation
- **Specialize** — packs under `packs/` (vocabulary, rank policy, fixtures)

## Quick start

```bash
git clone https://github.com/tryvinci/brainy.git && cd brainy
docker compose up --build -d
curl -s http://localhost:8080/healthz
```

Compose starts Postgres, the API, and the worker. `BRAINY_ENV=local` means no
API key. The image includes `tesseract-ocr` for optional `image_urls` on ingest.

```bash
curl -s -X POST http://localhost:8080/ingest \
  -H 'Content-Type: application/json' \
  -d '{"tenant_id":"demo","subject_id":"user-1","source_type":"conversation","messages":[{"role":"user","content":"We never use exclamation marks in brand copy."}]}'

curl -s 'http://localhost:8080/memories/search?tenant_id=demo&subject_id=user-1&q=brand+voice+rules'

curl -s -X POST http://localhost:8080/recall \
  -H 'Content-Type: application/json' \
  -d '{"tenant_id":"demo","subject_id":"user-1","q":"brand voice rules","mode":"enumerate"}'
```

Async ingest (worker is already looping):

```bash
curl -s -X POST http://localhost:8080/ingest/async \
  -H 'Content-Type: application/json' \
  -d '{"tenant_id":"demo","subject_id":"user-1","source_type":"conversation","messages":[{"role":"user","content":"Ship the autumn campaign on 12 September."}]}'
```

## HTTP API

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/healthz` | Liveness |
| `POST` | `/ingest` | Sync ingest (no LLM required) |
| `POST` | `/ingest/async` | Queue extract for the worker |
| `GET` | `/memories/search` | Search |
| `POST` | `/recall` | Recall (`context` / `enumerate` / `answer`) |
| `POST` | `/memories/{id}/correct` | In-place correction |
| `POST` | `/memories/{id}/suppress` | Hide from default search |
| `POST` | `/memories/{id}/supersede` | Replace with lineage |
| `POST` | `/events` | Batch domain events |
| `GET` | `/jobs/status`, `/jobs/{id}` | Async job status |
| `POST` | `/admin/keys`, `/admin/keys/{id}/rotate`, `/revoke` | DB-backed API key management (`BRAINY_ADMIN_API_KEY`) |
| `GET` | `/metrics` | Prometheus text |

SDKs & MCP: zero-dependency [Python SDK](sdk/python/README.md), [TypeScript SDK](sdk/typescript/README.md), and Go MCP server (`cmd/brainy-mcp`).

Full request shapes: [docs/api.md](docs/api.md). Conversation pattern (including
`image_urls`): [docs/conversation-ingest.md](docs/conversation-ingest.md).

When `BRAINY_API_KEYS` is set, send `Authorization: Bearer <key>` or `X-API-Key`.
Local Compose does not require a key.

## Documentation

Start at **[docs/README.md](docs/README.md)**.

| I want to… | Go here |
| --- | --- |
| Run against my own Postgres | [docs/external-postgres-runbook.md](docs/external-postgres-runbook.md) |
| Production operations, backups & key rotation | [docs/production-operations-runbook.md](docs/production-operations-runbook.md) |
| Write a vertical pack | [docs/vertical/verticalization-model.md](docs/vertical/verticalization-model.md) |
| Benchmarks vs other memory systems | [docs/benchmarks/README.md](docs/benchmarks/README.md) |
| Run evals | [evals/README.md](evals/README.md) |
| Contribute or get support | [CONTRIBUTING.md](CONTRIBUTING.md) · [SUPPORT.md](SUPPORT.md) |
| Report a vulnerability | [SECURITY.md](SECURITY.md) |

## Benchmarks

**As of 2026-12-06** on product SHA `8629b85`. Vendors publish a **percent per
suite** (LoCoMo / LongMemEval / BEAM). That is the industry scoreboard.
**Not SOTA.** Cells in the first table are **sourced claims**, not a same-pin
bake-off (n, top-k, judge, answerer, and sometimes the metric differ).

Full sourced table:
**[docs/benchmarks/published-claims.md](docs/benchmarks/published-claims.md)**.
Harness peer: [mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks).

| | LoCoMo | LongMemEval | BEAM 1M | BEAM 10M |
| --- | ---: | ---: | ---: | ---: |
| **Brainy** | **87.4%** product `/recall` · **91.3%** search + answerer (n=1540, Mem0's judge, `gpt-5.1`) | **20%** LME-20 `/recall` (4/20, old stack; not re-run) | not run | not run |
| **Mem0 Platform** | **92.5%** | **94.4%** | **64.1** | **48.6** |
| **Zep** | **75.14%** | 71.2% | — | — |
| **SuperMemory** | 77.1% | 95% Recall@15 | — | — |
| **Letta** | 74.0% | — | — | — |
| **Hindsight** | 92.0% | 94.6% | 73.9% | 64.1% |

Brainy's LoCoMo cells use Mem0's published answer prompt and judge with
`gpt-5.1`; Mem0's 92.5% used `gpt-5`. On our runner with `gpt-5.1`, Mem0
Platform measures 90.5% (next table). Under this repo's stricter judge the
same Brainy answers score 74.4% (`/recall`) and 78.8% (search + answerer).
The earlier **11.4%** full `/recall` pin (2026-08-15) was a different product
path and judge. SuperMemory's 95 is **Recall@15**, not LLM-judge. Graphiti OSS
has no published %. Zep LoCoMo was disputed (Mem0 re-ran Zep at 58.44%; Zep
publishes 75.14%).

### Same-pin

Same dataset SHA, question set (n=1540), runner, answer prompt, judge, and
models for both systems, both ingested fresh on 2026-12-06. A row is a lead or
a trail only when the paired test (exact McNemar) says so.

| Suite | Brainy (`8629b85`) | Mem0 Platform | Read |
| --- | ---: | ---: | --- |
| LoCoMo, search + shared answerer, Mem0's judge | **91.3%** (1406/1540) | **90.5%** (1393/1540) | **Tie** (p=0.25) |
| — multi-hop / temporal / open-domain | 258/282 · 289/321 · 69/96 | 261/282 · 287/321 · 60/96 | Tie · tie · leans Brainy, not claimed |
| LoCoMo, same answers, strict judge | **78.8%** (1214/1540) | **78.6%** (1211/1540) | **Tie** (p=0.89) |
| LoCoMo, product `/recall` (smaller reader, 60 memories) | **87.4%** (1346/1540) | 90.5% (1393/1540) | **Trail**, −3.0 pp (p<0.001) |
| OpMem (13 fixtures, our suite) | **13/13** | **9/13** this cycle | Lead on our own suite |
| Marketing vertical (17 fixtures) | **17/17** | not re-run (4/17 on 2026-08-15) | No current pin |
| LongMemEval, BEAM | not re-run on this stack | no pin | Not measured |

We **trail** on the product `/recall` path, and **open-domain is the lowest
category** for Brainy (71.9%). Multi-hop under the strict judge is 57.1% for
Brainy and 58.5% for Mem0. Brainy was scored twice with a fix in between, so
its second run is not blind; one seed; `gpt-5.1` instead of Mem0's `gpt-5`.

Mem0 **OSS**, Zep, Graphiti, Letta, SuperMemory and Hindsight were not run.
Method, paired statistics, caveats, and reproduce commands:
**[docs/benchmarks](docs/benchmarks/README.md)** ·
[same-protocol LoCoMo pin](docs/benchmarks/artifacts/locomo-same-protocol-20261206.md).

## Status

Developer preview (`v0.1.0`). Self-host with Docker Compose. Hosted beta needs
API keys and still lacks ToS / privacy / PITR before GA.

## Development

Requires Go 1.25+ and Postgres (`BRAINY_DATABASE_URL`). Migrations apply on API
startup (`pg_trgm` required; `pgvector` optional).

```bash
go test ./...
go run ./cmd/api
BRAINY_WORKER_MODE=loop go run ./cmd/worker
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for tests, branch policy, and PR
expectations. [AGENTS.md](AGENTS.md) is for automated coding agents.

## Community

- [Code of Conduct](CODE_OF_CONDUCT.md)
- [Contributing](CONTRIBUTING.md)
- [Support](SUPPORT.md)
- [Security policy](SECURITY.md)
- [Citation](CITATION.cff)

Bugs and features go through GitHub issue templates. Do not file public issues
for undisclosed vulnerabilities.

## License

[Apache License 2.0](LICENSE).
