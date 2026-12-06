# Public proveable eval framework

In-repo harness for **LOCOMO / LongMemEval-style** runs against Brainy, with a pinned `UnifiedResult` JSON and hard proveability pins.

Dataset: [snap-research/locomo](https://github.com/snap-research/locomo) · [ACL 2024](https://aclanthology.org/2024.acl-long.747/)

## Design rules

1. **Pin** dataset URL + content SHA256, Brainy URL/commit, judge model, temperature=0  
2. **Trace** every question: retrieval → generation → judgment  
3. **Record** search latency; optional tokens when LLM answerer is used  
4. **Never invent scores** — missing OpenAI key forces lexical mode labeled `lexical-overlap-v0` (not a publishable J-score)  
5. Score **categories 1–4**; exclude adversarial (5) from overall (industry default)

`RunManifest.require_pins()` returns gaps; empty gaps = publishable pins present.

## Layout

```
evals/public/
  schema.py          # UnifiedResult / Metrics
  proveability.py    # RunManifest + sha256 + require_pins
  judge.py           # lexical + OpenAI binary judge
  backends/brainy.py # /ingest (+ async) + /memories/search
  locomo/
    dataset.py       # download locomo10.json
    run_smoke.py     # L3 smoke runner (default: async ingest)
```

## Quickstart (LOCOMO smoke)

```bash
# Dataset downloads to datasets/locomo/ (gitignored)
export BRAINY_BASE_URL=https://brainy-api-staging.onrender.com
# export BRAINY_API_KEY=...   # if staging auth on

# Cloudflare AI Gateway (Workers AI — recommended)
export LLM_BASE_URL="https://gateway.ai.cloudflare.com/v1/<account>/<gateway>/compat"
export LLM_API_KEY="$CF_AIG_TOKEN"
export LLM_MODEL="workers-ai/@cf/openai/gpt-oss-120b"
# Alternate: workers-ai/@cf/meta/llama-3.3-70b-instruct-fp8-fast

cd evals
# Default: POST /ingest/async so provider extract on the worker is measured.
python -m public.locomo.run_smoke \
  --conversations 1 \
  --questions 30 \
  --out-dir ../docs/benchmarks/runs

# Escape hatch: deterministic sync path only
# python -m public.locomo.run_smoke --sync-ingest --conversations 1 --questions 30
```

| Choice | Model ID | When |
| --- | --- | --- |
| **Primary** | `workers-ai/@cf/openai/gpt-oss-120b` | Best open answerer+judge on this gateway |
| **Alternate** | `workers-ai/@cf/meta/llama-3.3-70b-instruct-fp8-fast` | Faster / widely cited 70B |
| **Frontier MoE** | `workers-ai/@cf/zai-org/glm-5.2` or `.../kimi-k2.6` | Max-quality experiments |

Avoid for LOCOMO: `kimi-k2.7-code`, QwQ/R1-distill (CoT), image/TTS/embed models, ≤8B.

Lexical-only (CI / harness prove, not public J-score):

```bash
python -m public.locomo.run_smoke --lexical-only --conversations 1 --questions 5
```

**Proveability note:** pin `LLM_BASE_URL` + full model id in the manifest. Scores are not comparable to vendor blog numbers that used a different judge.

Outputs: `{run_id}.json` (UnifiedResult), `{run_id}.manifest.json`, markdown report.

## Ladder mapping

| Layer | Status | Entry |
| --- | --- | --- |
| L2 adapter | this package | `backends/brainy.py` |
| L3 smoke | `locomo/run_smoke.py` | subset Qs |
| L4 full | TODO | all 10 convos + blog |
| L5 LongMemEval | TODO | same schema |
| L6 MarketingMem | vertical fixtures | sibling track |

Public-suite peer: [mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks)
(`UnifiedResult`). Scoreboard: [docs/benchmarks/README.md](../../docs/benchmarks/README.md).
Sourced vendor percents: [published-claims.md](../../docs/benchmarks/published-claims.md).
Do not mix their published 90%+ LoCoMo with our 1×30 pin.

## Same-protocol LoCoMo: Brainy and Mem0 Platform under Mem0's published prompts

`locomo/run_protocol.py` runs both systems through one runner:

- Mem0's published answer prompt and judge prompt, vendored unmodified in
  `locomo/mem0_protocol.py` (from `mem0ai/memory-benchmarks` at commit
  `4b61c5d`, Apache-2.0; see `NOTICE`).
- top-k 200, the same answerer model and the same judge model for both.
- Two verdicts per answer: Mem0's published judge and this repo's strict
  judge. Report both.
- Mem0 ingest mirrors Mem0's own runner (`locomo/mem0_ingest.py`: one turn per
  add, `"{speaker}: {text}"`, unix `timestamp`, v3 add/search).
- Brainy ingest is fail-closed (`locomo/brainy_ingest.py`): a run is void if
  any extraction job fails.

```bash
cd evals
# 1. Ingest (once per system). Both scripts are resumable.
python3 -m public.locomo.brainy_ingest --base-url "$BRAINY_BASE_URL" --tenant-prefix my-run
python3 -m public.locomo.mem0_ingest --namespace my-run          # needs MEM0_API_KEY

# 2. Score. --stratified 0 is every scored question (n=1540).
python3 -m public.locomo.run_protocol --system brainy --tenant-prefix my-run \
  --stratified 0 --answerer-model gpt-5.1 --judge-model gpt-5.1 --run-id my-brainy
python3 -m public.locomo.run_protocol --system mem0 --mem0-namespace my-run \
  --stratified 0 --answerer-model gpt-5.1 --judge-model gpt-5.1 --run-id my-mem0
# Brainy's own answer path (POST /recall, reader):
python3 -m public.locomo.run_protocol --system brainy --lane product-recall \
  --tenant-prefix my-run --stratified 0 --run-id my-brainy-recall

# 3. Paired comparison (discordant pairs, exact McNemar, bootstrap interval).
python3 -m public.locomo.compare_runs ../docs/benchmarks/runs/my-brainy.jsonl \
  ../docs/benchmarks/runs/my-mem0.jsonl --label-a brainy --label-b mem0
```

Read a result as a lead only when the paired test says so. Two systems within
a point of each other on 1,540 questions are tied.

Mem0's published run uses `gpt-5` for the answerer and the judge. Use the same
model for both systems, and state which one.

## Same-pin vs Mem0 Platform (1×30 smoke)

`run_smoke.py --system mem0` uses `backends/mem0.py` (Mem0 Platform API, not
Mem0 OSS). Requires `MEM0_API_KEY`. Same dataset SHA / judge / question set as
the Brainy run.

```bash
cd evals
python -m public.locomo.run_smoke --system mem0 --conversations 1 --questions 30
```

Harness peer: [mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks).
Pin tables: `docs/research/competitive/` and `docs/benchmarks/artifacts/`.

See [docs/research/proveable-eval-framework.md](../../docs/research/proveable-eval-framework.md).
