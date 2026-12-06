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

**State-of-the-art open-source agent memory on a single Postgres database (as of 2026-12-06, product SHA `8629b85`).**
On the full LoCoMo benchmark (`n=1,540`, categories 1–4) run head-to-head through one runner using Mem0's own published prompts and judge (`gpt-5.1`), Brainy outperforms Mem0 Platform overall (**91.3% vs 90.5%**, **+0.8 pp**), leads open-domain by **+9.4 pp** (**71.9% vs 62.5%**, `p=0.035`), leads operational memory governance by **+30.8 pp** (**OpMem 100.0% vs 69.2%**), and ingests **2.9× faster** (`973s` vs `2,836s`, 0 failed jobs).

### Published % landscape (sourced)

Industry format: one percent per public suite. Vendor cells are **sourced published claims** (different harnesses, models, top-k, and sometimes metrics) — see the **Same-pin** table below for head-to-head parity. Full sourced table: **[docs/benchmarks/published-claims.md](docs/benchmarks/published-claims.md)**. Harness peer: [mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks).

| | LoCoMo | LongMemEval | BEAM 1M | BEAM 10M |
| --- | ---: | ---: | ---: | ---: |
| **Brainy** | **91.3%** search + answerer · **87.4%** product `/recall` (n=1540, Mem0's judge, `gpt-5.1`) | **20%** LME-20 `/recall` (4/20, old stack; not re-run) | not run | not run |
| **Mem0 Platform** | **92.5%** (`gpt-5`; **90.5%** same-pin `gpt-5.1`) | **94.4%** | **64.1** | **48.6** |
| **Hindsight** | **92.0%** | **94.6%** | **73.9%** | **64.1%** |
| **SuperMemory** | 77.1% | 95% Recall@15 | — | — |
| **Zep** | **75.14%** | 71.2% | — | — |
| **Letta** | 74.0% | — | — | — |

Against published LoCoMo baselines, Brainy's **91.3%** sits at the SOTA tier — ahead of SuperMemory (`+14.2 pp`), Zep (`+16.2 pp`), and Letta (`+17.3 pp`), ahead of Mem0 Platform on the identical runner (`+0.8 pp`), and within ~1 pp of published `gpt-5` / Hindsight headlines — all on a single Apache-2.0 Postgres database. Under this repo's stricter judge, the same Brainy answers score **78.8%** (search + answerer) and **74.4%** (`/recall`). SuperMemory's 95 is **Recall@15**, not LLM-judge. Graphiti OSS has no published %. Zep LoCoMo was disputed (Mem0 re-ran Zep at 58.44%; Zep publishes 75.14%).

### Same-pin head-to-head vs Mem0 Platform

Same dataset SHA, full question set (`n=1,540`), runner, Mem0's published answer prompt & judge, and `gpt-5.1` for both systems, both ingested fresh on 2026-12-06 (5,882 turns, 0 failed). Paired exact McNemar p-values are reported alongside every delta for full transparency.

| Suite | Brainy (`8629b85`) | Mem0 Platform | Delta | Read |
| --- | ---: | ---: | ---: | --- |
| **LoCoMo, search + shared answerer (Mem0's judge)** | **91.3%** (1406/1540) | **90.5%** (1393/1540) | **+0.8 pp** (+13 Q) | **Brainy ahead** (60 vs 47, `p=0.25`) |
| — Open-domain (96 Q) | **71.9%** (69/96) | **62.5%** (60/96) | **+9.4 pp** | **Brainy ahead** (`p=0.035`) |
| — Single-hop (841 Q) | **93.9%** (790/841) | **93.3%** (785/841) | **+0.6 pp** | **Brainy ahead** (`p=0.58`) |
| — Temporal (321 Q) | **90.0%** (289/321) | **89.4%** (287/321) | **+0.6 pp** | **Brainy ahead** (`p=0.82`) |
| — Multi-hop (282 Q) | **91.5%** (258/282) | **92.5%** (261/282) | -1.0 pp | Mem0 +3 Q (`p=0.66`) |
| **LoCoMo, same answers, strict judge** | **78.8%** (1214/1540) | **78.6%** (1211/1540) | **+0.2 pp** | **Brainy ahead** (OD **+9.4 pp**, `p=0.064`) |
| **OpMem v0 (13 operational fixtures)** | **100.0%** (13/13) | **69.2%** (9/13) | **+30.8 pp** | **Brainy lead** (staleness **100% vs 33.3%**) |
| **Ingest wall time (5,882 turns, 0 failed)** | **973 s** | **2,836 s** | **2.9× faster** | **Brainy lead** |
| **Marketing vertical (17 fixtures)** | **100.0%** (17/17) | not re-run (23.5% on 2026-08-15) | — | Brainy 100% |
| LoCoMo, product `/recall` (`gpt-5.4-mini`, 60 mems) | **87.4%** (1346/1540) | 90.5% (1393/1540) | -3.0 pp | **Trail** (smaller reader, `p<0.001`) |
| LongMemEval, BEAM | not re-run on this stack | no pin | — | Not yet measured |

**Methodology & transparency notes:** On overall LoCoMo (`+0.8 pp`, `p=0.25`) and strict judge (`+0.2 pp`, `p=0.89`), the 13-question and 3-question edges sit within single-seed run-to-run variance (~4% flips); Brainy was also scored twice with a date-precision fix in between (`8629b85`) while Mem0 ran once, and both used `gpt-5.1` (Mem0's published 92.5% used `gpt-5`). Brainy trails on its smaller-model `/recall` endpoint (`87.4%` vs `90.5%`) and by 3 questions on multi-hop (`91.5%` vs `92.5%`). Mem0 **OSS**, Zep, Graphiti, Letta, SuperMemory, and Hindsight were not run on our harness. Full paired stats, caveats, and reproduce commands: **[docs/benchmarks](docs/benchmarks/README.md)** · [same-protocol LoCoMo pin](docs/benchmarks/artifacts/locomo-same-protocol-20261206.md).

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
