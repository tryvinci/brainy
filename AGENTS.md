# AGENTS.md

Notes for automated coding agents working in this repository.

## Git identity

Maintainer and cloud agents author commits as:

```text
Siddhant Singh <s@siddhant.site>
```

```bash
git config user.name "Siddhant Singh"
git config user.email "s@siddhant.site"
```

Human contributors use their own locally configured identity — see
`CONTRIBUTING.md`. Do not rewrite someone else's commits as the maintainer
unless they asked you to author on their behalf.

## Cloud / ephemeral VM notes

Brainy is a Go vertical-memory service: an HTTP API (`cmd/api`) plus an async
extraction worker (`cmd/worker`), backed by Postgres. Standard commands live in
`README.md` and `CONTRIBUTING.md`; this section records non-obvious setup/run
caveats for cloud agent VMs.

### Tests / lint / build (no external services required)

- `go test ./...` is the authoritative suite (mirrors CI in
  `.github/workflows/test.yml`). Postgres-backed tests use
  `github.com/fergusstrange/embedded-postgres`, which downloads a self-contained
  PostgreSQL 17 on first use and caches it. The first `go test` after a cold
  cache needs network and is slow (~minutes); subsequent runs are fast.
- Lint/build: `go vet ./...`, `go build ./cmd/api ./cmd/worker`.

### Running the API / worker locally

The API and worker connect to Postgres via `BRAINY_DATABASE_URL`. Migrations
auto-apply on API startup; they require the `pg_trgm` extension. `pgvector` is
optional — the vector migration self-skips when the extension is absent and the
service falls back to `REAL[]` hash embeddings + trigram search.

If PostgreSQL is preinstalled but not running:

```bash
sudo service postgresql start
sudo -u postgres psql -c "CREATE ROLE brainy LOGIN PASSWORD 'brainy';" 2>/dev/null || true
sudo -u postgres psql -tc "SELECT 1 FROM pg_database WHERE datname='brainy'" | grep -q 1 \
  || sudo -u postgres psql -c "CREATE DATABASE brainy OWNER brainy;"
```

Then `go run ./cmd/api` (health at `http://127.0.0.1:8080/healthz`).

### Auth gotcha

When `BRAINY_API_KEYS` / `BRAINY_REQUIRE_API_KEY` are set, the API returns
`401 unauthorized` for unauthenticated requests. For local no-auth:

```bash
unset BRAINY_API_KEYS BRAINY_REQUIRE_API_KEY
export BRAINY_ENV=local
```

Otherwise authenticate with a key from `BRAINY_API_KEYS` (format `tenant_id:key`,
comma-separated; `*` matches any tenant) via `Authorization: Bearer <key>` or
`X-API-Key`.

### Embeddings / provider

`LLM_*` and `BRAINY_EMBEDDING_*` may be injected. Clearing those env vars falls
back to the offline local hash embedder — sync `/ingest` and search still work.

### Evals

Python eval harnesses under `evals/` are stdlib-only (no `pip install`) and run
against a live API, e.g.:

```bash
python3 evals/run_eval.py --base-url http://127.0.0.1:8080
python3 evals/run_vertical_eval.py --base-url http://127.0.0.1:8080
```

## Public docs voice

The product README **may** include (1) a **published-% claims** table vs named
systems (LoCoMo / LongMemEval / BEAM percents, sourced, n and metric labeled)
and (2) a **same-pin** summary, outlinking to
[docs/benchmarks/README.md](docs/benchmarks/README.md) and
[docs/benchmarks/published-claims.md](docs/benchmarks/published-claims.md).
Do **not** treat vendor headlines as same-pin lead/trail. Owner-approved SOTA
positioning (2026-12-07) is permitted for the full n=1540 same-protocol LoCoMo
and OpMem pins **provided** exact counts, percentages where Brainy leads,
paired McNemar p-values, protocol scope (`gpt-5.1` vs `gpt-5`), and trailing
axes (today: product `/recall` `87.4%` vs `90.5%`, multi-hop `91.5%` vs `92.5%`,
and unmeasured LongMemEval/BEAM on the new stack) remain explicitly visible.
SuperMemory Recall@k is not an LLM-judge percent.

GTM, launch narrative, and the commercial checklist stay Brainy-product copy
(no bake-off tables). Quick Start stays how-to-run.

**Evals may name competitors** (`evals/`, including `evals/README.md` and
`evals/public/`). Name the system the harness actually calls (today: Mem0
Platform vs Mem0 OSS). Do not invent pins.

Contributor-facing layout follows [CONTRIBUTING.md](CONTRIBUTING.md),
[docs/README.md](docs/README.md), and [docs/api.md](docs/api.md) — do not dump
research notes into the README.

Detailed same-pin **why / next** belongs under
[docs/research/competitive/cycle-closeout.md](docs/research/competitive/cycle-closeout.md)
and historical `docs/benchmarks/artifacts/`. The README summary must outlink
the full [benchmarks](docs/benchmarks/README.md) page rather than paste
cycle-closeout.

## Benchmark cycle closeout (required)

Every remasure, merge, or “where we landed” cycle must report **in this order**, in **both** the user-facing summary and a new dated section of [docs/research/competitive/cycle-closeout.md](docs/research/competitive/cycle-closeout.md). Scores-only is incomplete. A Brainy pin without a detailed competitor compare **in the competitive folder** is not a cycle closeout. The **README** half is (1) a labeled **published-%** table plus (2) a **same-pin** table, outlinking [docs/benchmarks/README.md](docs/benchmarks/README.md) (keep trail axes and paired stats visible). Evals may name competitors.

1. **Landed** — SHAs on `dev` / `main`, what product change shipped.
2. **Own pins** — OpMem, marketing, full LoCoMo n=1540 **by category** (SH / MH / temporal / OD), LME / BEAM if run. Name dips as dips.
3. **Competitor compare (detailed)** — required every cycle, **in** [cycle-closeout.md](docs/research/competitive/cycle-closeout.md). README gets published-% (sourced) plus same-pin, outlinking [docs/benchmarks/README.md](docs/benchmarks/README.md). Same-pin only for head-to-head comparison. See [competitive/README.md](docs/research/competitive/README.md).
   - For each trailing axis: the product mechanism and the step that closes it. For each leading axis: what we must not regress.
   - Unpublished vendors: write **no pin** unless we ran them. Published headlines are **context**, never same-pin scoreboard rows.
4. **Why the delta** — product mechanism (two-tier turn+fact storage, hybrid dense+BM25 fusion, date-precision resolver, reader model). Not vibes.
5. **Next** — current live pin (2026-12-06, `8629b85`, full n=1540, Mem0's published prompts & judge, `gpt-5.1`): **91.3% (1406/1540)** search + shared answerer vs Mem0 Platform **90.5% (1393/1540)** (`+0.8 pp`, McNemar `p=0.246`; open-domain **71.9% vs 62.5%**, `+9.4 pp`, `p=0.035`; strict judge **78.8% vs 78.6%**); product `/recall` **87.4% (1346/1540)** (`gpt-5.4-mini`, 60 memories; strict **74.4%**); OpMem **13/13 (100%)** vs Mem0 Platform **9/13 (69.2%)**; Marketing vertical **17/17 (100%)**. Historical pins (`11.4%` full `/recall`, `62/180` industry, `137/180` skip-ingest) are superseded. Next work: low-k (`k=10, 30`) retrieval separation vs Mem0, `/recall` reader model/effort A/B to close the `87.4% → 91%+` gap, multi-hop strict-judge staging, LongMemEval-20 on the new stack, and multi-seed frozen runs. Kill list: no fusion fishing, no graph DB default, no category dictionaries, no unbounded top-k, no LoCoMo/LME-named product rules, no new leftover-covering query-shape detectors.

## External review

This pass is archived at
[docs/research/external-reviews/2026-08-17-parity-gap-verdict.md](docs/research/external-reviews/2026-08-17-parity-gap-verdict.md)
(source: [2026-08-17-parity-gap-review.md](docs/research/external-reviews/2026-08-17-parity-gap-review.md)).
The Wave 1 archaeology verdict is
[historical](docs/research/external-reviews/2026-08-17-competitive-archaeology-verdict.md)
(do not re-queue P0-P7). Commission a later pass with a **new** prompt after R5A; do not reuse the 2026-08-11 hardening prompt or treat a `bd987fa`-pinned report as live. Attach the dip diagnosis and the assessment pack; require [TEMPLATE.md](docs/research/external-reviews/TEMPLATE.md).
The pack's **CURRENT (2026-08-17)** block is live truth — Gate 0 / "next is R1b" /
LME 0/20 / Wave 1 P0-P7 are history.

`dev` is staging. `main` is production — only fast-forward `main` with explicit user approval.
