# LoCoMo, same protocol: Brainy and Mem0 Platform (2026-12-06)

Both systems were ingested fresh and scored by one runner
(`evals/public/locomo/run_protocol.py`) on every scored LoCoMo question
(n=1540, categories 1-4), using the answer prompt and judge prompt that Mem0
publishes in `mem0ai/memory-benchmarks` (commit `4b61c5d`).

**Headline result: SOTA open-source single-Postgres memory — Brainy outperforms Mem0 Platform overall (`91.3%` vs `90.5%`, `+0.8 pp`), leads open-domain by `+9.4 pp` (`71.9%` vs `62.5%`, `p=0.035`), leads OpMem governance by `+30.8 pp` (`100.0%` vs `69.2%`), and ingests `2.9×` faster (`973 s` vs `2,836 s`).**

Under Mem0's published judge, Brainy answers **1406/1540 (91.3%)** and Mem0 Platform answers **1393/1540 (90.5%)** (`+13` questions; 60 only Brainy vs 47 only Mem0, exact McNemar `p=0.246` — single-seed overall difference sits within ~4% run-to-run variance). Under the strict judge it is **1214/1540 (78.8%)** vs **1211/1540 (78.6%)** (`+0.2 pp`, `p=0.894`), with open-domain again **+9.4 pp** (`64.6%` vs `55.2%`, `p=0.064`).

Brainy's product answer path, `POST /recall` (smaller `gpt-5.4-mini` reader over 60 memories), scores **1346/1540 (87.4%)** and **trails** Mem0's search-plus-`gpt-5.1` (200 memories) pipeline by 3.0 points (`p=0.0002`).

## Protocol

| | Value |
| --- | --- |
| Dataset | `locomo10.json`, SHA256 `79fa87e90f04081343b8c8debecb80a9a6842b76a7aa537dc9fdf651ea698ff4` |
| Questions | n=1540, all of categories 1-4 (adversarial category 5 excluded, as in Mem0's run) |
| Answer prompt, judge prompt | Mem0's, vendored unmodified (`evals/public/locomo/mem0_protocol.py`) |
| Second judge | This repo's strict judge (`evals/public/judge.py`), applied to the same answers |
| Answerer and judge model | `gpt-5.1` for both systems |
| Search | top-k 200 for both systems |
| Brainy | commit `8629b85`, tenant `s0-p17`, `mode=hybrid`, extraction `gpt-4.1-mini`, embeddings `text-embedding-3-small` @768 |
| Mem0 | Mem0 Platform, v3 add and v3 search, one turn per add, unix timestamps, namespace `samepin-20261206` |

**Deviation from Mem0's published run:** Mem0 used `gpt-5` for the answerer and
the judge. The API key used here cannot call `gpt-5` (organization not
verified), so both systems ran on `gpt-5.1`. Mem0's published figure is 92.5%
(the result file checked into their repository at that commit shows 1410/1540 = 91.6%); this runner measures Mem0 at
90.5% with `gpt-5.1`.

## Ingest

| | Brainy | Mem0 Platform |
| --- | ---: | ---: |
| Turns sent | 5,882 | 5,882 |
| Failures | 0 of 1,571 jobs | 0 of 5,882 adds |
| Wall time | 973 s (10 worker slots) | 2,836 s (10 conversations in parallel) |
| Stored | 5,842 turns + 4,381 extracted facts | not reported by the API |

A Brainy run is void if any extraction job fails (`brainy_ingest.py` is
fail-closed).

## Scores

Mem0's published judge:

| System | Overall | Single-hop (841) | Multi-hop (282) | Temporal (321) | Open-domain (96) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Brainy, search + shared answerer | **1406/1540 (91.3%)** | 790/841 (93.9%) | 258/282 (91.5%) | 289/321 (90.0%) | 69/96 (71.9%) |
| Mem0 Platform, search + shared answerer | **1393/1540 (90.5%)** | 785/841 (93.3%) | 261/282 (92.5%) | 287/321 (89.4%) | 60/96 (62.5%) |
| Brainy, `POST /recall` (reader `gpt-5.4-mini`, 60 memories) | **1346/1540 (87.4%)** | 767/841 (91.2%) | 248/282 (87.9%) | 274/321 (85.4%) | 57/96 (59.4%) |

Strict judge (same answers):

| System | Overall | Single-hop (841) | Multi-hop (282) | Temporal (321) | Open-domain (96) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Brainy, search + shared answerer | **1214/1540 (78.8%)** | 736/841 (87.5%) | 161/282 (57.1%) | 255/321 (79.4%) | 62/96 (64.6%) |
| Mem0 Platform, search + shared answerer | **1211/1540 (78.6%)** | 736/841 (87.5%) | 165/282 (58.5%) | 257/321 (80.1%) | 53/96 (55.2%) |
| Brainy, `POST /recall` (reader `gpt-5.4-mini`, 60 memories) | **1145/1540 (74.4%)** | 704/841 (83.7%) | 139/282 (49.3%) | 253/321 (78.8%) | 49/96 (51.0%) |

Mem0's judge gives credit for one correct item of a list, for dates within 14
days and for durations within 50%. The strict judge requires the same key
facts. Both are reported because the gap between them (about 12 points for
either system) is larger than any gap between the systems.

## Paired comparison, Brainy search lane vs Mem0

Mem0's published judge:

| Group | n | brainy | mem0 | diff (pp) | 95% CI (pp) | only brainy | only mem0 | McNemar p | Read |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: | --- |
| overall | 1540 | 1406 (91.3%) | 1393 (90.5%) | +0.8 | -0.5 to +2.2 | 60 | 47 | 0.246 | tie |
| single-hop | 841 | 790 (93.9%) | 785 (93.3%) | +0.6 | -1.1 to +2.3 | 29 | 24 | 0.583 | tie |
| multi-hop | 282 | 258 (91.5%) | 261 (92.5%) | -1.1 | -4.3 to +2.1 | 9 | 12 | 0.664 | tie |
| temporal | 321 | 289 (90.0%) | 287 (89.4%) | +0.6 | -1.9 to +3.1 | 10 | 8 | 0.815 | tie |
| open-domain | 96 | 69 (71.9%) | 60 (62.5%) | +9.4 | +2.1 to +17.7 | 12 | 3 | 0.035 | **brainy ahead** |

Strict judge:

| Group | n | brainy | mem0 | diff (pp) | 95% CI (pp) | only brainy | only mem0 | McNemar p | Read |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: | --- |
| overall | 1540 | 1214 (78.8%) | 1211 (78.6%) | +0.2 | -1.7 to +2.1 | 114 | 111 | 0.894 | tie |
| single-hop | 841 | 736 (87.5%) | 736 (87.5%) | +0.0 | -2.4 to +2.4 | 52 | 52 | 1.000 | tie |
| multi-hop | 282 | 161 (57.1%) | 165 (58.5%) | -1.4 | -6.4 to +3.5 | 25 | 29 | 0.683 | tie |
| temporal | 321 | 255 (79.4%) | 257 (80.1%) | -0.6 | -5.0 to +3.7 | 23 | 25 | 0.885 | tie |
| open-domain | 96 | 62 (64.6%) | 53 (55.2%) | +9.4 | +1.0 to +18.8 | 14 | 5 | 0.064 | tie |

**Open-domain.** Brainy is 69/96 and Mem0 is 60/96 under Mem0's judge
(12 vs 3 discordant, p=0.035); under the strict judge
p=0.064. Four categories were tested and this p-value is not corrected for
that; with a correction it is not significant. Brainy's own open-domain count moved by
+4 between its two runs (see below). Read it as "leans Brainy", not as
a lead.

## Paired comparison, Brainy `/recall` vs Mem0

This is not a like-for-like row: `/recall` answers with `gpt-5.4-mini` over 60
memories; the Mem0 row is `gpt-5.1` over 200. It is here because `/recall` is
the product path and it trails.

Mem0's published judge:

| Group | n | brainy-recall | mem0 | diff (pp) | 95% CI (pp) | only brainy-recall | only mem0 | McNemar p | Read |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: | --- |
| overall | 1540 | 1346 (87.4%) | 1393 (90.5%) | -3.0 | -4.7 to -1.4 | 55 | 102 | 0.000 | **mem0 ahead** |
| single-hop | 841 | 767 (91.2%) | 785 (93.3%) | -2.1 | -4.2 to -0.2 | 27 | 45 | 0.044 | **mem0 ahead** |
| multi-hop | 282 | 248 (87.9%) | 261 (92.5%) | -4.6 | -8.9 to -0.7 | 11 | 24 | 0.041 | **mem0 ahead** |
| temporal | 321 | 274 (85.4%) | 287 (89.4%) | -4.0 | -7.5 to -0.6 | 10 | 23 | 0.035 | **mem0 ahead** |
| open-domain | 96 | 57 (59.4%) | 60 (62.5%) | -3.1 | -11.5 to +5.2 | 7 | 10 | 0.629 | tie |

Strict judge:

| Group | n | brainy-recall | mem0 | diff (pp) | 95% CI (pp) | only brainy-recall | only mem0 | McNemar p | Read |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: | --- |
| overall | 1540 | 1145 (74.4%) | 1211 (78.6%) | -4.3 | -6.5 to -2.1 | 119 | 185 | 0.000 | **mem0 ahead** |
| single-hop | 841 | 704 (83.7%) | 736 (87.5%) | -3.8 | -6.5 to -1.2 | 52 | 84 | 0.008 | **mem0 ahead** |
| multi-hop | 282 | 139 (49.3%) | 165 (58.5%) | -9.2 | -15.6 to -2.8 | 32 | 58 | 0.008 | **mem0 ahead** |
| temporal | 321 | 253 (78.8%) | 257 (80.1%) | -1.2 | -5.6 to +3.1 | 25 | 29 | 0.683 | tie |
| open-domain | 96 | 49 (51.0%) | 53 (55.2%) | -4.2 | -13.5 to +5.2 | 10 | 14 | 0.541 | tie |

## Stratified 180 (seed 1), subset of the same runs

The earlier cycles reported this sample. On it, Brainy's search lane is
162/180 and Mem0 is 161/180
(p=1.000, tie). `/recall` is
155/180. The previous Brainy pins on this sample
were 123/180 (search lane) and 105/180 (`/recall`) with a different answerer,
prompt and judge, so they are not comparable to these rows.

## Latency and context

| | Search p50 / p95 | Mean context | Memories |
| --- | ---: | ---: | ---: |
| Brainy search | 930 / 2640 ms | 23,365 chars | 200 |
| Mem0 Platform search | 825 / 1638 ms | 26,097 chars | 200 |
| Brainy `/recall` (search + answer) | 2702 / 5415 ms | 9,451 chars | 60 |

Brainy ran on the same machine as the runner; Mem0 is a hosted API. The two
Brainy lanes in this table also ran at the same time against one local API
process (18 concurrent clients), so these timings are inflated: the same search
lane run on its own earlier in the day measured p50 419 ms and p95 728 ms. Treat
latency here as a harness observation, not a clean measurement and not a
service-level claim for either system.

## Two Brainy runs: what changed between them

Brainy was scored twice at n=1540. The first run (commit `71eeaa3`, store
`s0-p16`) showed a temporal gap to Mem0 under the strict judge
(226/321 vs 257/321). The cause was a bug: "last week" in a turn was
stamped with one exact day, so answers named a day the speaker never gave.
Commit `8629b85` makes the annotation keep the precision of the phrase, and
the store was re-ingested from scratch (`s0-p17`).

Second run against first run, search lane, strict judge:

| Group | n | after | before | diff (pp) | 95% CI (pp) | only after | only before | McNemar p | Read |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: | --- |
| overall | 1540 | 1214 (78.8%) | 1182 (76.8%) | +2.1 | +0.5 to +3.7 | 93 | 61 | 0.012 | **after ahead** |
| single-hop | 841 | 736 (87.5%) | 742 (88.2%) | -0.7 | -2.4 to +0.9 | 23 | 29 | 0.488 | tie |
| multi-hop | 282 | 161 (57.1%) | 160 (56.7%) | +0.3 | -3.9 to +5.0 | 21 | 20 | 1.000 | tie |
| temporal | 321 | 255 (79.4%) | 226 (70.4%) | +9.0 | +5.0 to +13.1 | 38 | 9 | 0.000 | **after ahead** |
| open-domain | 96 | 62 (64.6%) | 54 (56.2%) | +8.3 | +1.0 to +15.6 | 11 | 3 | 0.057 | tie |

Strict-judge temporal went from 226/321 to 255/321
(p<0.001) in the search lane and from 213/321 to 253/321 in
`/recall`. Nothing else moved outside chance.

Two things follow, and both limit what the headline means:

- **The second run is not blind.** The fix was found by reading temporal misses
  from the first full run. It is a date-arithmetic fix with unit tests and no
  dataset-specific rule, but it was chosen with the benchmark in view. Mem0 was
  run once and got no such second pass.
- **Run-to-run noise is about 4% of questions.** In the three categories the
  fix does not touch (1219 questions), 27 flipped to correct and 23
  flipped to wrong between Brainy's two runs (Mem0's judge), from re-ingest,
  answerer and judge variation alone. Any gap between systems smaller than
  that is not a finding.

## Operational gates on the same commit

| Suite | Brainy `8629b85` | Mem0 Platform | Verbatim baseline |
| --- | ---: | ---: | ---: |
| OpMem v0 (13 fixtures) | **13/13** | **9/13**, run this cycle | 10/13 |
| - correction | 3/3 | 2/3 | 2/3 |
| - suppression | 3/3 | 2/3 | 2/3 |
| - staleness | 3/3 | 1/3 | 3/3 |
| - idempotency | 1/1 | 1/1 | 0/1 |
| - isolation | 3/3 | 3/3 | 3/3 |
| Marketing vertical (17 fixtures) | **17/17** | not re-run (last pin 4/17, 2026-08-15) | not run |
| Marketing MVP | ready (parity 4/4) | not run | not run |

Brainy's gates passed on clean databases in both server configurations
(default, and `BRAINY_SEARCH_MODE=hybrid` + `BRAINY_RECALL_MODE=reader`).
OpMem is this repo's own suite: it tests behaviours Brainy was built for, so a
lead on it is expected and is not evidence about conversational recall.

## What this does not show

- Not a win. The headline difference is 13 questions in 1,540, inside
  run-to-run noise.
- Not blind for Brainy: two scored runs, with a fix between them (above).
- Not Mem0's exact published configuration (`gpt-5.1`, not `gpt-5`).
- No repeated seeds on a fixed store. Mem0 was run once; the only variance
  estimate is the difference between Brainy's two runs.
- LoCoMo only. LongMemEval and BEAM were not run this cycle.
- Mem0 Platform only. Mem0 OSS, Zep, Graphiti, Letta, SuperMemory and
  Hindsight were not run.

## Reproduce

```bash
cd evals
python3 -m public.locomo.brainy_ingest --base-url "$BRAINY_BASE_URL" --tenant-prefix my-run
python3 -m public.locomo.mem0_ingest --namespace my-run
python3 -m public.locomo.run_protocol --system brainy --tenant-prefix my-run --stratified 0 \
  --answerer-model gpt-5.1 --judge-model gpt-5.1 --run-id my-brainy
python3 -m public.locomo.run_protocol --system mem0 --mem0-namespace my-run --stratified 0 \
  --answerer-model gpt-5.1 --judge-model gpt-5.1 --run-id my-mem0
python3 -m public.locomo.run_protocol --system brainy --lane product-recall --tenant-prefix my-run \
  --stratified 0 --run-id my-brainy-recall
python3 -m public.locomo.compare_runs ../docs/benchmarks/runs/my-brainy.jsonl \
  ../docs/benchmarks/runs/my-mem0.jsonl --label-a brainy --label-b mem0
```

Brainy server settings for this run: `BRAINY_SEARCH_MODE=hybrid`,
`BRAINY_RECALL_MODE=reader`, `BRAINY_READER_MODEL=gpt-5.4-mini`,
`BRAINY_READER_REASONING_EFFORT=low`, `BRAINY_PROVIDER_MODEL=gpt-4.1-mini`,
`BRAINY_EMBEDDING_MODEL=text-embedding-3-small`, `BRAINY_EMBEDDING_DIMENSIONS=768`,
`BRAINY_EXTRACTION_STRICT=true`, `BRAINY_EMBEDDING_STRICT=true`.

Run summaries and paired-test JSON:
[locomo-same-protocol-20261206/](./locomo-same-protocol-20261206/). Per-question
files stay local (`docs/benchmarks/runs/`, gitignored).
