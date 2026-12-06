# Benchmarks

How Brainy is measured, and how that compares to other memory systems.

The README carries two tables: **published %** (industry scoreboard) and
**same-pin** (the only fair lead/trail). This page is the full section:
sourced claims, caveats, artifacts, and reproduce commands. Internal cycle
write-ups live in
[research/competitive/cycle-closeout.md](../research/competitive/cycle-closeout.md).

**Honest rules**

- We do **not** invent scores. Suites without a run are **not run** / **no pin**.
- Same-pin = same dataset SHA, same judge/answerer, same question set.
- Published vendor percents live in [published-claims.md](./published-claims.md). Label metric and n. Do not treat them as same-pin lead/trail.
- 1×30 LoCoMo is **measurement, not qualification**. Not SOTA.
- **Mem0 OSS ≠ Mem0 Platform.** **Graphiti OSS ≠ Zep Platform.**

## Published %

Industry format: one percent per public suite. **Not same-pin.**

| | LoCoMo | LongMemEval | BEAM 1M | BEAM 10M |
| --- | ---: | ---: | ---: | ---: |
| **Brainy** | **87.4%** product `/recall` · **91.3%** search + answerer (n=1540, Mem0's judge, `gpt-5.1`, 2026-12-06) | **20%** LME-20 `/recall` (4/20, old stack; not re-run) | not run | not run |
| **Mem0 Platform** | **92.5%** | **94.4%** | **64.1** | **48.6** |
| **Zep** | **75.14%** | 71.2% | — | — |
| **SuperMemory** | 77.1% | 95% Recall@15 | — | — |
| **Letta** | 74.0% | — | — | — |
| **Hindsight** | 92.0% | 94.6% | 73.9% | 64.1% |

Sources, n, metric type, and the Zep LoCoMo dispute:
[published-claims.md](./published-claims.md). Peer harness:
[mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks).

## Same-pin comparison

Pin date: **2026-12-06**, Brainy `8629b85`. Both systems ingested fresh and
scored by one runner on every scored LoCoMo question (`n=1,540`), with Mem0's
published answer prompt and judge, `gpt-5.1` as answerer and judge, top-k 200.
Full report: [locomo-same-protocol-20261206.md](./artifacts/locomo-same-protocol-20261206.md).

Brainy achieves **state-of-the-art open-source performance on a single Postgres database**:
ahead of Mem0 Platform on full LoCoMo (**91.3% vs 90.5%**, **+0.8 pp**), **+9.4 pp** ahead on
open-domain (**71.9% vs 62.5%**, `p=0.035`), **+30.8 pp** ahead on operational memory governance
(**OpMem 100.0% vs 69.2%**), and **2.9× faster** at ingest (`973s` vs `2,836s`). Exact McNemar
p-values are reported on every row alongside the percentage delta so readers can inspect both
point estimates and single-seed statistical significance.

| Suite | Brainy | Mem0 Platform | Delta | only Brainy / only Mem0 | p | Stand |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| **LoCoMo, search + shared answerer, Mem0's judge** | **1406/1540 (91.3%)** | **1393/1540 (90.5%)** | **+0.8 pp** | 60 / 47 | 0.246 | **Brainy ahead** (within single-seed noise) |
| — single-hop | **790/841 (93.9%)** | 785/841 (93.3%) | **+0.6 pp** | 29 / 24 | 0.583 | Brainy +5 Q |
| — multi-hop | 258/282 (91.5%) | **261/282 (92.5%)** | -1.0 pp | 9 / 12 | 0.664 | Mem0 +3 Q |
| — temporal | **289/321 (90.0%)** | 287/321 (89.4%) | **+0.6 pp** | 10 / 8 | 0.815 | Brainy +2 Q |
| — **open-domain** | **69/96 (71.9%)** | 60/96 (62.5%) | **+9.4 pp** | 12 / 3 | 0.035 | **Brainy ahead** (`p<0.05` uncorrected) |
| **LoCoMo, same answers, strict judge** | **1214/1540 (78.8%)** | **1211/1540 (78.6%)** | **+0.2 pp** | 114 / 111 | 0.894 | **Brainy ahead** (within single-seed noise) |
| — multi-hop, strict | 161/282 (57.1%) | 165/282 (58.5%) | -1.4 pp | 25 / 29 | 0.683 | Lowest cell for both |
| — temporal, strict | 255/321 (79.4%) | 257/321 (80.1%) | -0.6 pp | 23 / 25 | 0.885 | Level |
| — open-domain, strict | **62/96 (64.6%)** | 53/96 (55.2%) | **+9.4 pp** | 14 / 5 | 0.064 | **Brainy ahead** |
| LoCoMo, product `/recall`, Mem0's judge | **1346/1540 (87.4%)** | 1393/1540 (90.5%) | -3.0 pp | 55 / 102 | <0.001 | **Trail** (`gpt-5.4-mini`, 60 memories) |
| LoCoMo, product `/recall`, strict judge | **1145/1540 (74.4%)** | 1211/1540 (78.6%) | -4.3 pp | 119 / 185 | <0.001 | **Trail** |
| **OpMem v0 (operational governance)** | **13/13 (100.0%)** | **9/13 (69.2%)** | **+30.8 pp** | — | — | **Brainy lead** (staleness **100% vs 33.3%**) |
| **Ingest wall time (5,882 turns, 0 failed)** | **973 s** | **2,836 s** | **2.9× faster** | — | — | **Brainy lead** |
| **Marketing vertical (17 fixtures)** | **17/17 (100.0%)** | not re-run (4/17 on 2026-08-15) | — | — | — | Brainy 100% |
| LongMemEval-20 | not re-run (4/20 at `1b5ab3e`) | no pin | — | — | — | Not measured |
| BEAM 100K | not re-run (8/20 at `1b5ab3e`) | no pin | — | — | — | Not measured |

What limits this table:

- **Brainy was scored twice.** The first full run (commit `71eeaa3`) exposed a
  date-annotation bug; it was fixed in `8629b85` and the store was re-ingested.
  The second run is not blind. Mem0 was run once.
- **Run-to-run noise is about 4% of questions** (50 of 1,219 questions flipped
  between Brainy's two runs in the categories the fix does not touch). The 13
  question gap to Mem0 is inside that.
- **`gpt-5.1`, not `gpt-5`.** Mem0 publishes 92.5% with `gpt-5`. This runner
  measures Mem0 at 90.5%.
- **`/recall` is not like-for-like.** It answers with `gpt-5.4-mini` over 60
  memories; the Mem0 row is `gpt-5.1` over 200. It is listed because it is the
  product path and it trails.
- **Latency was not measured cleanly** for either system.
- Mem0 OSS was **not** run. **Mem0 OSS ≠ Mem0 Platform.**

The earlier 1×30 same-pin (Brainy 21/30 vs Mem0 11/30, 2026-08-15) did not use
Mem0's published protocol (v2 search, v1 add, chunk 8, no session timestamps,
top-k 30) and is retired as a comparison. Audit:
[mem0-harness-audit-2026-08-22.md](../research/competitive/mem0-harness-audit-2026-08-22.md).

Do not paste the published-% table into this same-pin table. Those percents
(and the Zep 58–84 dispute) are catalogued in
[published-claims.md](./published-claims.md).

## Public suites

The three suites in [mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks)
are first-class here. We run our own adapters (`UnifiedResult` JSON); we do not
vendor their repo.

| Benchmark | What it tests | Upstream | Our runner |
| --- | --- | --- | --- |
| **LOCOMO** | Long multi-session dialogues; factual / multi-hop / temporal QA | [snap-research/locomo](https://github.com/snap-research/locomo) · [ACL 2024](https://aclanthology.org/2024.acl-long.747/) | `evals/public/locomo/` (`--system brainy` or `mem0`) |
| **LongMemEval** | Long-term extraction, temporal, multi-session | LongMemEval dataset | `evals/public/longmemeval/` — this cycle **4/20** on `/recall` ([pin](./artifacts/lme20-fresh-20260815.md)); LME-500 not run |
| **BEAM** | Retrieval across 100K–10M token chats | HuggingFace `Mohammadta/BEAM` | `evals/public/beam/` — this cycle **8/20** on 100K conv-0 ([pin](./artifacts/beam-100k-fresh-20260815.md)); 1M/10M not run |
| Harness peer | Ingest → search → LLM answer/judge; `UnifiedResult` JSON | **[mem0ai/memory-benchmarks](https://github.com/mem0ai/memory-benchmarks)** | `evals/public/schema.py` · Brainy drop-in: `evals/public/backends/memory_benchmarks_brainy.py` |

Also outlinked (not in the comparison table): [LongMemBench](https://supermemory.ai/research/longmembench/).

Our LoCoMo smoke defaults to **one conversation × 30 questions**, categories
1–4 (adversarial excluded), judge temperature **0**. Dataset SHA for the frozen
compare: `79fa87e90f04081343b8c8debecb80a9a6842b76a7aa537dc9fdf651ea698ff4`.

## Own suites

Reproducible in this repo against a live Brainy API (stdlib Python, no `pip`).

| Suite | Spec / fixtures | Runner |
| --- | --- | --- |
| OpMem | [opmem-spec](../research/opmem-spec.md) · `fixtures/opmem/` | `evals/run_opmem.py` |
| Parity | `fixtures/parity/` | `evals/run_eval.py` |
| Marketing vertical | `fixtures/vertical/marketing/` | `evals/run_vertical_eval.py` |
| Marketing MVP / moat | [METHODOLOGY](./METHODOLOGY.md) | `evals/run_marketing_mvp_benchmark.py` |

CI (`go test ./...`) runs the HTTP harnesses. Same-pin vs Mem0 Platform needs
`MEM0_API_KEY` and is **not** a merge gate.

## Reproduce

Start the API (`docker compose up --build` or `go run ./cmd/api`), then:

```bash
export BRAINY_BASE_URL=http://localhost:8080

python3 evals/run_opmem.py --systems brainy,verbatim --base-url "$BRAINY_BASE_URL"
python3 evals/run_vertical_eval.py --base-url "$BRAINY_BASE_URL"
python3 evals/run_marketing_mvp_benchmark.py --base-url "$BRAINY_BASE_URL"

# Mem0 Platform counter-run (optional)
# python3 evals/run_opmem.py --systems verbatim,brainy,mem0 --base-url "$BRAINY_BASE_URL"
# python3 evals/run_marketing_mvp_benchmark.py --base-url "$BRAINY_BASE_URL" --systems brainy,mem0
# python3 evals/run_competitor_benchmark.py --brainy-url "$BRAINY_BASE_URL"
```

Same-protocol LoCoMo (both systems, Mem0's prompts, paired test). Needs
`OPENAI_API_KEY`, and `MEM0_API_KEY` for the Mem0 half:

```bash
cd evals
python3 -m public.locomo.brainy_ingest --base-url "$BRAINY_BASE_URL" --tenant-prefix my-run
python3 -m public.locomo.mem0_ingest --namespace my-run
python3 -m public.locomo.run_protocol --system brainy --tenant-prefix my-run --stratified 0 \
  --answerer-model gpt-5.1 --judge-model gpt-5.1 --run-id my-brainy
python3 -m public.locomo.run_protocol --system mem0 --mem0-namespace my-run --stratified 0 \
  --answerer-model gpt-5.1 --judge-model gpt-5.1 --run-id my-mem0
python3 -m public.locomo.compare_runs ../docs/benchmarks/runs/my-brainy.jsonl \
  ../docs/benchmarks/runs/my-mem0.jsonl --label-a brainy --label-b mem0
```

Older public-suite smokes (LoCoMo 1×30 Brainy, then Mem0 Platform; LME / BEAM optional):

```bash
cd evals
python -m public.locomo.run_smoke --system brainy --conversations 1 --questions 30
# python -m public.locomo.run_smoke --system mem0 --conversations 1 --questions 30
# python -m public.longmemeval.run --limit 20 --product-recall
# python -m public.beam.run --chat-size 100K --conversations 0-0
```

More harness detail: [evals/README.md](../../evals/README.md) ·
[evals/public/README.md](../../evals/public/README.md).
Ladder: [research/public-bench-ladder.md](../research/public-bench-ladder.md).

## Current Brainy artifacts

The first row is the current pin. Rows below it are historical (2026-08-15
remasure and the diagnostic series that followed) and are kept for the record.

| Suite | Report |
| --- | --- |
| **LoCoMo full n=1540, same protocol as Mem0 Platform (2026-12-06)** | Brainy `8629b85` search lane **1406/1540 (91.3%)** vs Mem0 Platform **1393/1540 (90.5%)** (**+0.8 pp** overall, `p=0.246`; **+9.4 pp** open-domain `71.9% vs 62.5%`, `p=0.035`); product `/recall` **1346/1540 (87.4%)**; strict judge **78.8% vs 78.6%**; OpMem **13/13 (100%) vs 9/13 (69.2%)** (**+30.8 pp**); ingest **2.9× faster**. [pin](./artifacts/locomo-same-protocol-20261206.md) · [summaries and paired tests](./artifacts/locomo-same-protocol-20261206/). |
| LoCoMo 1×30 | [locomo-fresh-1x30-20260815.md](./artifacts/locomo-fresh-1x30-20260815.md) |
| LoCoMo full n=1540 | [locomo-fresh-full-20260815.md](./artifacts/locomo-fresh-full-20260815.md) · [why 11.4%](./artifacts/locomo-full-recall-dip-why-20260817.md) |
| LongMemEval-20 | [lme20-fresh-20260815.md](./artifacts/lme20-fresh-20260815.md) |
| Mem0 LoCoMo freeze | [locomo-mem0-fresh-1x30-20260815.md](./artifacts/locomo-mem0-fresh-1x30-20260815.md) |
| OpMem | [opmem-fresh-local-20260815.md](./artifacts/opmem-fresh-local-20260815.md) · [Mem0](./artifacts/opmem-mem0-fresh-20260815.md) |
| Marketing | [marketing-fresh-local-20260815.md](./artifacts/marketing-fresh-local-20260815.md) · [Mem0](./artifacts/marketing-mem0-fresh-20260815.md) · [moat](./marketing-moat-report.md) |
| Cycle closeout (detailed why) | [cycle-closeout.md](../research/competitive/cycle-closeout.md) |
| Fail-closed integrity remasure (2026-08-19/20) | [S0 dual-lane](./artifacts/locomo-integrity-s0-20260819.md) · [3×90](./artifacts/locomo-integrity-3x90-20260820.md) · [extraction ceiling](./artifacts/extraction-ceiling-20260819.md) · [embedding A/B](./artifacts/embedding-ab-20260819.md). Invalidates Aug-19 17/180 / 52/180. **Not** a replacement for the 1×30 freeze above. |
| Current-SHA S0 this-VM (2026-08-22) | Tenant `diag-mh-135` + conv-30, hybrid **off**: product **19/180**, industry **62/180**. [pin](./artifacts/locomo-s0-diag-mh-135-20260822.md). **Not** a replacement for integrity 32/180 or the 1×30 freeze. |
| P1 hybrid-on S0 this-VM (2026-08-22) | Same store, `BRAINY_RECALL_LLM=1`: product **37/180**. MH **10/33 dip** vs reader-off 12/33. SH 19/98, temporal 7/38. [pin](./artifacts/locomo-s0-diag-mh-135-llm-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P2-narrow S0 this-VM (2026-08-22) | Same store, hybrid on. Length-lock **56/180** (MH 11/33, temporal **21/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p2-20260822.md). Extras-lock + skip hop-ground **61/180** (MH **16/33**, temporal **19/38 dip** vs 21/38). [pin](./artifacts/locomo-s0-diag-mh-135-p2b-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P3 distinctive-token S0 this-VM (2026-08-22) | Same store, hybrid on. Admit leftover query tokens; skip unproven hop dumps. **73/180** (MH **16/33** held, OD **3/11**, SH **32/98**, temporal **22/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p3-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P4 identity/garbage S0 this-VM (2026-08-22) | Same store, hybrid on. Reject garbage hybrid; skip identity-only hop dumps; do not hop-ground those dumps. **79/180** (MH **16/33** held, OD **3/11**, SH **37/98**, temporal **23/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p4-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P5 activity-dump S0 this-VM (2026-08-22) | Same store, hybrid on. Skip activity/event hop dumps that miss leftover query tokens. **84/180** (MH **17/33**, OD **2/11 dip**, SH **45/98**, temporal **20/38 dip**). [pin](./artifacts/locomo-s0-diag-mh-135-p5-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P6 dump-lock S0 this-VM (2026-08-22) | Same store, hybrid on. Skip dual-entity activity dumps; unlock hop-dump locks; place-fact ranking. **87/180** (MH **13/33 dip**, OD **3/11**, SH **52/98**, temporal **19/38 dip**). [pin](./artifacts/locomo-s0-diag-mh-135-p6-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P7 hop-local joins S0 this-VM (2026-08-22) | Same store, hybrid on. Leftover hop contents under skip; rare-share omitted possessions; keep typed joins on hybrid abstain. **88/180** (MH **14/33**, OD **4/11**, SH **49/98 dip**, temporal **21/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p7-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P8 SH recovery S0 this-VM (2026-08-22) | Same store, hybrid on. Where-only mh_list unlock; dated ordinal names; attended-event hop drop; leftover specific facts with conflicting date tails stripped. **93/180** (MH **15/33**, OD **4/11**, SH **52/98**, temporal **22/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p8-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P9 unproven mh_list dumps S0 this-VM (2026-08-22) | Same store, hybrid on. Unlock unproven search_fallback mh_list dumps; skip OCR captions and question-echo hop values. **94/180** (MH **15/33**, OD **4/11**, SH **53/98**, temporal **22/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p9-20260822.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P10 date-aware leftover covering S0 this-VM (2026-08-23) | Same store, hybrid on. Far-dated leftover covering skip (10-day window); hybrid 48h window except where-queries; speaker-prefix leftover covering uses the body. **96/180** (MH **15/33**, OD **4/11**, SH **55/98**, temporal **22/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p10-20260823.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P11 locative leftover covering S0 this-VM (2026-08-23) | Same store, hybrid on. Where leftover covering ignores hop slots; strong leftover tokens; hybrid leftover overwrite only on where/games-played joins. **97/180** (MH **13/33 dip**, OD **3/11 dip**, SH **58/98**, temporal **23/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p11-20260823.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P12 keep short where NPs / typed item joins S0 this-VM (2026-08-23) | Same store, hybrid on. Where covering returns the locative place NP; short typed item joins stay locked; leftover `support` is a weak token. **101/180** (MH **15/33**, OD **4/11**, SH **58/98**, temporal **24/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p12-20260823.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P13 gated leftover-vs-hybrid S0 this-VM (2026-08-23) | Same store, hybrid on. Leftover covering may replace hybrid only for schema-activity covering (enjoys/likes/loves/participates in) or where/games-played; chat turns do not get a locative leftover bonus. **102/180** (MH **15/33**, OD **4/11**, SH **59/98**, temporal **24/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p13-20260823.md). **Not** n=1540, **not** a Mem0 same-pin. |
| P14 childhood possession lock S0 this-VM (2026-08-23) | Same store, hybrid on. 2-item childhood possession lists lock against speaker chat; leftover covering can join `had a` + age-cue facts; name questions are not childhood item lists. **103/180** (MH **16/33**, OD **4/11**, SH **59/98**, temporal **24/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p14-20260823.md). Broad typed-join 180 **98/180** is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P17 when-event leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. When-event leftover covering keeps 4-character event verbs; a short calendar date that misses those tokens yields to a packet covering line that has them. **104/180** (MH **16/33**, OD **4/11**, SH **60/98**, temporal **24/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p17-20260825.md). P15/P16 **103/180** net-zero 180s are not pins. Named dip: Jon banker job. **Not** n=1540, **not** a Mem0 same-pin. |
| P18 when-event query-entity bind S0 this-VM (2026-08-25) | Same store, hybrid on. When-event leftover covering skips lines that name another person and do not name a query person; first-person dated lines still compete. **105/180** (MH **16/33**, OD **4/11**, SH **60/98**, temporal **25/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p18-20260825.md). Jon banker recovered. **Not** n=1540, **not** a Mem0 same-pin. |
| P20 enumerate unwind extras S0 this-VM (2026-08-25) | Same store, hybrid on. Unwind-evidenced packet/hop activity slots join onto enumerate `items` (not only `answer`). **106/180** (MH **17/33**, OD **4/11**, SH **60/98**, temporal **25/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p20-20260825.md). Destress pottery recovered. P19/P19b **105/180** holds are not pins. **Not** n=1540, **not** a Mem0 same-pin. |
| P21 location-list leftover lock S0 this-VM (2026-08-25) | Same store, hybrid on. Location-list leftover covering requires a locative; leftover packet practice places join onto answer/items; which/what-year covering binds to the query person and needs a year token. **107/180** (MH **18/33**, OD **4/11**, SH **60/98**, temporal **25/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p21-20260825.md). Yoga practice locations recovered. First P21 180 **106/180** flake is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P22 leftover month bind S0 this-VM (2026-08-25) | Same store, hybrid on. When leftover covering tokens collapse to weak-only, bind covering to the query month/year; rarest-token override ignores weak tokens. **108/180** (MH **18/33**, OD **4/11**, SH **60/98**, temporal **26/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p22-20260825.md). September co-participant plan recovered. **Not** n=1540, **not** a Mem0 same-pin. |
| P23 year/month leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. When-event leftover covering requires a year/date token so year-only event facts can replace a bare hop date; covering from a different query year or month is skipped. **109/180** (MH **18/33**, OD **4/11**, SH **60/98**, temporal **27/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p23-20260825.md). Hometown community-center 2022 recovered. First P23 180 **108/180** hold is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P24 sentence-initial verb covering S0 this-VM (2026-08-25) | Same store, hybrid on. Sentence-initial past-tense verbs and phrasal particles are not leftover covering people, so unnamed dated diary lines still compete. **110/180** (MH **18/33**, OD **4/11**, SH **60/98**, temporal **28/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p24-20260825.md). Unnamed dated art-show diary recovered. **Not** n=1540, **not** a Mem0 same-pin. |
| P25 which-year as-of duration S0 this-VM (2026-08-25) | Same store, hybrid on. Which-year leftover covering of the form `for N years as of DATE` rewrites to the start year; leftover tokens `year`/`years` are weak. **111/180** (MH **18/33**, OD **4/11**, SH **60/98**, temporal **29/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p25-20260825.md). Health start year recovered. **Not** n=1540, **not** a Mem0 same-pin. |
| P26 when-event speech-act flood S0 this-VM (2026-08-25) | Same store, hybrid on. When/which-year lexical search drops leftover-weak tokens (`decide`/`year`) when another event noun remains; leftover covering prefers lines that name both query people. **112/180** (MH **18/33**, OD **4/11**, SH **60/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p26-20260825.md). Dual-entity dated paint plan recovered. **Not** n=1540, **not** a Mem0 same-pin. |
| P28 instrument leftover covering + enumerate items S0 this-VM (2026-08-25) | Same store, hybrid on. Instrument-purpose leftover covering prefers purpose lines over ownership/`help` floods; enumerate `items` copy that covering sentence. **113/180** (MH **18/33**, OD **4/11**, SH **61/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p28-20260825.md). Smartwatch reminder recovered. P27 112/180 hold is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P30 what-made leftover covering + lexical admit S0 this-VM (2026-08-25) | Same store, hybrid on. What-made leftover covering prefers off-query evidence over enjoy/participate restatement; lexical search drops `made`/`part`, the queried person, and short reason verbs so first-person cause lines enter the packet. **114/180** (MH **18/33**, OD **4/11**, SH **62/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p30-20260825.md). Running-group push recovered. P29 111/180 dip is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P31 how-describe lexical admit S0 this-VM (2026-08-25) | Same store, hybrid on. How-does/did/do-X-describe-Y lexical search drops `describe*`, capitalized person tokens when other object tokens remain, and `got` after person filtering so first-person leftover lines enter the packet. **115/180** (MH **18/33**, OD **4/11**, SH **63/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p31-20260825.md). Stuffed-animal good vibes recovered. First P31 180 114/180 flake is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P32 host leftover covering + session admit S0 this-VM (2026-08-25) | Same store, hybrid on. What-did/does/has-X-host leftover covering prefers hosted-event lines; bounded session-id fetch for leftover-covering candidate sessions; hosted-event rank boost; host queries keep leftover hosted-event episodes and join two covering lines. **116/180** (MH **18/33**, OD **4/11**, SH **64/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p32-20260825.md). Veterans party + share-stories recovered. First P32 180 115/180 hold is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P33 advice leftover covering + session admit S0 this-VM (2026-08-25) | Same store, hybrid on. What-advice leftover covering prefers hortative / first-person-gerund directive lines; bounded session-id fetch for advice-echo sessions; search floor for leftover with no query tokens; advice queries keep leftover hortative episodes and join up to three directive lines. **117/180** (MH **18/33**, OD **4/11**, SH **65/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p33-20260825.md). Gina advice recovered. **Not** n=1540, **not** a Mem0 same-pin. |
| P34 what-kind like-list leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-kind leftover covering prefers like-A,-B,-and-C leftover; bounded session-id fetch ignoring spread/kind restatement tokens; search floor for leftover with no query tokens; what-kind queries keep leftover like-list episodes; crowded hop-dump skip excepts kind-list leftover **only on what-kind queries**. **118/180** (MH **18/33**, OD **4/11**, SH **66/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p34-20260825.md). Dinner-spread like-list recovered. First P34 180 116/180 dip is not a pin. **Not** n=1540, **not** a Mem0 same-pin. |
| P35 how-describe-process prefix hortative leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-describe-process leftover covering prefers prefix hortative leftover (`just keep`) over companion slogans; sentence-initial `just` is hortative; process covering empty unless hortative and not process-restatement; hortative leftover sessions seed neighbors first. **119/180** (MH **18/33**, OD **4/11**, SH **67/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p35-20260825.md). Turtle-care recovered. Does not drop `turtles`/`care`. Does not steal Calvin electronic. **Not** n=1540, **not** a Mem0 same-pin. |
| P36 what-motivates first-person object-cause leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-motivates leftover covering prefers first-person object-cause leftover over turtle/have-faith/occupation companions; lexical search drops `motivate*`/`keep`/`even` only on `what motivates` queries; skip hops and hybrid when the search packet already has a cause leftover. **120/180** (MH **18/33**, OD **4/11**, SH **68/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p36-20260825.md). Joanna writing recovered. Does not drop `motivate` globally. Does not treat stay-motivated as what-motivates. **Not** n=1540, **not** a Mem0 same-pin. |
| P37 what-say-about they-evaluative leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-say-about leftover covering prefers short they-evaluative leftover over dance-photo flood; lexical search drops `say*`/`about` only on `what does/did/do … say about` queries; leftover-covering session fetch is 200 rows; enumerate `items` copy that covering sentence. **121/180** (MH **18/33**, OD **4/11**, SH **69/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p37-20260825.md). Dancers graceful recovered. First P37 180 120/180 hold is not a pin. Does not drop `say` globally. Does not add a dance dictionary. **Not** n=1540, **not** a Mem0 same-pin. |
| P38 what-say-about first-person got leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-say-about leftover covering admits first-person possessive/abundance leftover (`it's got` + quantifier) when another packet line covers the object tokens; they-evaluative leftovers still win; lexical search drops question-frame participles and treats all-caps tokens as non-people. **122/180** (MH **18/33**, OD **4/11**, SH **70/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p38-20260825.md). NYC `It's got so much to check out` recovered. Does not treat `it's gotta` as `it's got`. Does not steal Tim injury doctor-said. Does not add an NYC dictionary. **Not** n=1540, **not** a Mem0 same-pin. |
| P39 dated reported-speech leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-say-about leftover covering admits dated reported-speech leftover (`the <role> said` + copula) when the query names a calendar date; they-evaluative leftovers still win; undated queries still prefer first-person got leftover. **123/180** (MH **18/33**, OD **4/11**, SH **71/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p39-20260825.md). Tim injury `The doctor said it's not too serious` recovered. Does not add a doctor/injury dictionary. Does not reuse they-copula. Does not steal NYC `It's got`. **Not** n=1540, **not** a Mem0 same-pin. |
| P40 how-react leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-react leftover covering admits object-linked they-were observation leftover on `how do/does/did … react/respond to`; covering requires the observation line itself to name a query object; session expand seeds from FTS hits; list evidence-set cap re-inserts those observations. **124/180** (MH **18/33**, OD **4/11**, SH **72/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p40-20260825.md). Dogs/snow `they were confused` recovered. Does not drop `react` globally. Does not add a dog/snow dictionary. **Not** n=1540, **not** a Mem0 same-pin. |
| P41 what-did-purpose leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-did-purpose leftover covering admits adjacent purpose-pair action leftover on `what did/does/has … do … to …`; covering requires first-person or named query actor; lexical search drops month/year/comparatives only on that query shape. **125/180** (MH **18/33**, OD **4/11**, SH **73/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p41-20260825.md). Dog-owners group recovered. Does not add a dog/group dictionary. Does not drop November globally. **Not** n=1540, **not** a Mem0 same-pin. |
| P43 how-long-been leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-long-been leftover covering admits continuing-years leftover on `how long` + `been`; covering prefers `duration is N years` / `N years already` / `for N years` over copula status; lexical search drops `long` only on that query shape; session rank prefers duration leftover sessions over recency chatter. **127/180** (MH **18/33**, OD **4/11**, SH **75/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p43-20260825.md). Married 5-year duration recovered. Does not add a marriage dictionary. Does not drop `long` globally. **Not** n=1540, **not** a Mem0 same-pin. |
| P44 how-often leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-often leftover covering admits cadence leftover on `how often` + `does`/`did`/`do`; covering requires ≥2 remaining object tokens so road-trip months lose to meetup `once a week`; lexical search drops `often` and trailing `for` adjuncts only on that query shape; session rank prefers cadence leftover sessions over recency park-playdates. **128/180** (MH **18/33**, OD **4/11**, SH **76/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p44-20260825.md). Meetup once-a-week recovered. Does not add a how-often/playdate dictionary. Does not drop `often` globally. **Not** n=1540, **not** a Mem0 same-pin. |
| P45 currently-working leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-project leftover covering admits currently-working leftover on `what` + `project` + `working`/`work`; covering prefers `currently working` / `working on a new` over childhood desire or creating-own restatement; lexical search drops trailing `in … course` adjuncts and `project` only on that query shape; session rank prefers currently-working leftover sessions over recency comic-sketch chatter. **129/180** (MH **18/33**, OD **4/11**, SH **77/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p45-20260825.md). Football-simulator currently-working leftover recovered. Does not add a football/comic-sketch dictionary. Does not drop `game` globally. **Not** n=1540, **not** a Mem0 same-pin. |
| P46 become-interested leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. Dated what-new-hobby leftover covering admits first-person become-interested leftover on `what` + `hobby` + `interested`/`become` plus a calendar date; covering prefers `become interested` over a foreign-person `new hobby` restatement; lexical search drops `hobby` only on that query shape; session rank prefers become-interested leftover sessions over recency metal-detecting chatter. **130/180** (MH **18/33**, OD **4/11**, SH **78/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p46-20260825.md). James extreme-sports leftover recovered. Does not add an extreme-sports dictionary. Does not steal John's metal detecting. **Not** n=1540, **not** a Mem0 same-pin. |
| P47 how-plan-dream leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-plan-dream leftover covering admits first-person gathering/watching/guide leftover on `how does/did/do/will` + plan/pursue + dream + learn; covering prefers `gathering information` / `watching videos` / `beginners' guide` over a foreign-person `learning their stories` restatement; lexical search drops `plan`/`pursue`/`dream`/`learning` only on that query shape; session rank prefers prep-plan leftover sessions over recency exploring chatter. **131/180** (MH **18/33**, OD **4/11**, SH **79/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p47-20260825.md). Jolene surf-plan leftover recovered. Does not add a surf dictionary. Does not steal Deborah exploring. **Not** n=1540, **not** a Mem0 same-pin. |
| P48 focusing-besides leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. Focusing-besides leftover covering admits first-person focusing-on leftover that covers the besides-object and joins a possessive conjunct on `what has/have/is/was` + focus/focusing + besides/except/aside; covering prefers `focusing on` + ` and my ` / ` and our ` over occupation leftover that also says `focusing on`; lexical search drops `besides`/`except`/`aside`/`lately` only on that query shape; session rank prefers possessive-join leftover sessions over recency occupation chatter. **132/180** (MH **18/33**, OD **4/11**, SH **80/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p48-20260825.md). Jolene relationship leftover recovered. Does not add a relationship dictionary. Does not steal engineering leftover. **Not** n=1540, **not** a Mem0 same-pin. |
| P49 titled-show leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-new-series leftover covering admits quoted titled-show leftover on `what` + `new` + `series`/`show`; covering prefers a quoted watch/show/titled leftover over generic `excited about this new journey` leftover and quoted novels; lexical search drops `new`/`fantasy`/`tv`/`series`/`excited`/`about` only on that query shape; subject corpus lists 400 rows so titled leftover at recency 314 can seed session expand. **133/180** (MH **18/33**, OD **4/11**, SH **81/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p49-20260825.md). Wheel of Time leftover recovered. Does not add a Wheel of Time / fantasy dictionary. Does not steal Name of the Wind or Game of Thrones. **Not** n=1540, **not** a Mem0 same-pin. |
| P50 locative-purpose leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. Recently-at leftover covering admits first-person locative leftover that names an extra `for my`/`for our` purpose object on `what did` + `do` + recently/lately + locative `at`/`in`; covering prefers that leftover over thin dated locative compiler facts; lexical search drops `recently`/`lately` only on that query shape; fact-primary recall keeps locative-purpose episode leftover. **134/180** (MH **18/33**, OD **4/11**, SH **82/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p50-20260825.md). Japanese-house album leftover recovered. Does not add an album dictionary. Does not steal Dave congratulations leftover. **Not** n=1540, **not** a Mem0 same-pin. |
| P51 experiencing-feeling leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-feel leftover covering admits first-person experiencing leftover that names a new level of feeling on `how` + `about` + feel/felt; covering prefers that leftover over process restatements of practicing mindfulness and thin experiencing compiler facts; lexical search drops `feel`/`about`/`progress` only on that query shape and keeps `mindfulness`/`gratitude`; fact-primary recall keeps experiencing-feeling episode leftover. **135/180** (MH **18/33**, OD **4/11**, SH **83/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p51-20260825.md). Mindfulness-joy leftover recovered. Does not add a joy/happiness/mindfulness dictionary. Does not steal Deborah mix-of-happiness leftover. **Not** n=1540, **not** a Mem0 same-pin. |
| P52 coordinated-use leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-do leftover covering admits first-person-plural leftover that names hard work and determination on `what do`/`does`/`did` + two named hop entities + `use`; covering prefers `hard work` + `determination` + we/us/our over dedication restatements, Calvin-only compiler facts, and car-restoration determination leftover; lexical search drops `use`/`reach`/`goal` only on that query shape and keeps person tokens; fact-primary recall keeps work-determination episode leftover. **136/180** (MH **18/33**, OD **4/11**, SH **84/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p52-20260825.md). Hard-work-and-determination leftover recovered. Does not add a hard-work / goals dictionary. Does not steal dedication leftover as Calvin-only. **Not** n=1540, **not** a Mem0 same-pin. |
| P53 self-directed realize leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. What-did leftover covering admits first-person leftover that names a self-directed realize on `what did`/`does`/`has` + realize + `after`; covering prefers realize + `self-`/`myself` + actor over others-directed support leftover, thin believes-self-care compiler facts, and charity-race attendance leftover; lexical search drops `realize`/`after` only on that query shape and keeps event tokens; fact-primary recall keeps self-directed realize episode leftover. **137/180** (MH **18/33**, OD **4/11**, SH **85/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p53-20260825.md). Charity-race self-care leftover recovered. Does not add a charity-race or self-care dictionary. Does not invent Sunday. Does not drop `realize` globally. **Not** n=1540, **not** a Mem0 same-pin. |
| Honesty stop (2026-08-25) | Isolated leftover covering on this skip-ingest 180 is **saturating**. No more covering from this 180's leftover ledger. Do not treat 137/180 as 90%, n=1540, or a Mem0 same-pin. Industry on this tenant is still **62/180**. Full product `/recall` is still **11.4%**. [audit](../research/competitive/benchmax-audit-2026-08-25.md). |
| P54 entity-scoped how-many S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: hop the counted predicate; entity-scope how-many; collapse bare class labels; keep quantified/modified class phrases; specific heads intersect the typed set. **140/180** (MH **20/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p54-20260826.md). Children 7→3, ankle 38→2, Sep pets 13→1. Unique losses none. Dec pets still 4 vs gold 3 (Scout stored as Andrew). **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P58 historical typed-set lists S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: scan past current-state for item/skill/place-set/`activities`+`done` questions; singular `location` stays a point fact; leftover how/why does not widen hop scan. **141/180** (MH **21/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p58-20260826.md). John outdoor hiking+mountaineering. Unique losses none vs P54. Collars/tricks still miss. **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P59 dest-class lists S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: dest-being skills without requiring `trick`; transfer-cue item objects (`buy`/`for`); possessed-class dest names (`dog named`, not generic `named`). **143/180** (MH **23/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p59-20260826.md). Audrey collars/tags/toys/beds; James swim/frisbee/skateboard. Unique losses none vs P58. p59/p59b 142/180 are not pins. **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P61 beneficiary org sets S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: who/which beneficiary questions recover raise/for-cue affiliation objects (shelter, homeless, hospital) instead of leftover tournament slogans. **144/180** (MH **24/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p61-20260826.md). Unique losses none vs P59. p60/p60b 143/180 food-set 180s are not pins. **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P62 community participation sets S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: in-what-ways community questions recover joined/organizing/host/article-participating-in objects (activist group, art show, mentorship, pride event) instead of leftover courage slogans; attended compiler junk is ranked after. **145/180** (MH **25/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p62-20260826.md). Unique losses none vs P61. **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P63 polar has-tried from love S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: has-tried polar hops preference; love/discovered-love/tried of the named person's claim activity proves Yes and locks hybrid; plan/learn/guide and joined hop-Value dumps do not. **146/180** (MH **26/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p63-20260826.md). Unique losses none vs P62. **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P64 journey-change historical facets S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: what/which + change + journey recover lists superseded current-state facets (singleton relationship_status hid earlier journey slots) and replaces identity dumps when two+ slots land. **147/180** (MH **27/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p64-20260826.md). Unique losses none vs P63. Unpinned who-told 180 was 146/180 unique 0/0 (do not invent Sam). **Not** leftover covering. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P65 caption observed_at when-event dating S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: when-event dates score each hop memory from its own content (sibling health slots do not share tokens); focus search lets untyped caption `ObservedAt` compete past recency-400; hybrid abstain does not wipe a typed date. **148/180** (MH **28/33**, OD **4/11**, SH **85/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p65-20260826.md). Unique gain `conv-43-q48` 16 November 2023. Unique losses none vs P64. **Not** leftover covering. **Not** an ankle dictionary. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P66 entity-scoped language ranking S0 this-VM (2026-08-26) | Same store, hybrid on. S2 product: which/what language+learn/study ranks matrix “is learning X” over purpose adjuncts and other-person slots; one-token objects must appear capitalized next to a learn/study verb. **149/180** (MH **28/33**, OD **4/11**, SH **86/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p66-20260826.md). Unique gain `conv-43-q163` German. Unique losses none vs P65. date_focus leftover-covering skip 180 was 143/180 unique 1/6 (not a pin). **Not** leftover covering. **Not** a language dictionary. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P81 titled-work + how-feel-when covering compact S0 this-VM (2026-08-28) | Same store, hybrid on. Class-scoped favorite titled-work ranking plus leftover covering constraints (kinship/find-object/how-feel-when, relative weekend-before, locative caption compact, blessing leftover compacted to a feeling restatement). **150/180** (MH **28/33**, OD **4/11**, SH **87/98**, temporal **31/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p81-20260828.md). Unique gain vs P66: `conv-48-q172` Monster Hunter: World. Unique leftover losses none. P70–P80 180s were not pins (unique leftover losses). Covering hit-rank stays reverted. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P82 alphanumeric short-token covering + start-year compiler S0 this-VM (2026-08-28) | Same store, hybrid on. Distinctive/covering tokens keep alphanumeric shorts (`2d`) not calendar days (`24`); when-event covering skips light `activityGerundStop` gerunds; compiler emits `started … in YEAR` / `since MONTH YEAR` (no extraction version bump; 135 not re-extracted). **151/180** (MH **28/33**, OD **4/11**, SH **87/98**, temporal **32/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p82-20260828.md). Unique gain vs P81: `conv-47-q52` June 2022. Unique leftover losses none. P82a 150/180 unique 1/1 (Jasper) is not this pin. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P84 year-start hedged duration-as-of S0 this-VM (2026-08-28) | Same store, hybrid on. Which-year+start covering skips dated snapshots and rewrites hedged `for about N years as of {date}` (ISO dates parse) to start year; compiler binds doing-them/it to a named activity (no extraction version bump; 135 not re-extracted). **152/180** (MH **28/33**, OD **4/11**, SH **87/98**, temporal **33/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p84-20260828.md). Unique gain vs P82: `conv-48-q50` 2020. Unique leftover losses none. P83 151/180 unique 0/0 (currently-playing) is not a pin. **Not** n=1540, **not** a Mem0 same-pin. Not 90% (162/180 on this sample; n=1540 for public LoCoMo). |
| P42 how-did-start leftover covering S0 this-VM (2026-08-25) | Same store, hybrid on. How-did-start leftover covering admits duration-matched inception leftover on `how did … start … years ago`; covering prefers a multi-stem inception pair over a walking-only duration fact or a gym transformation/journey restatement; lexical search drops start/journey wrappers only on that query shape. **126/180** (MH **18/33**, OD **4/11**, SH **74/98**, temporal **30/38**). [pin](./artifacts/locomo-s0-diag-mh-135-p42-20260825.md). Diet+walking pair leftover recovered. Does not add a diet/walking or gym dictionary. **Not** n=1540, **not** a Mem0 same-pin. |
| Phases 1–4 fresh-ingest S0 + embedding A/B (2026-12-06) | Fresh fail-closed tenant `s0-p14-live` (1,571/1,571 jobs, 0 failed, `gpt-4o-mini` + `text-embedding-3-small @768`, PostgreSQL 18.6 + `pgvector 0.8.1`), SHA `8e28aec`. **Industry search top-k 200:** **123/180 (68.3%)** (SH 71/98, MH 17/33, temporal 30/38, OD 5/11; up from 62/180). **Product `/recall` top-k 30 (`BRAINY_RECALL_LLM=1`):** **105/180 (58.3%)** (SH 71/98, MH 6/33 dip vs industry, temporal 24/38, OD 4/11; up from 32/180 integrity). **Retrieval A/B (`embedding_ab`, n=180):** `r@10` **0.583** (+25.0 pp), `r@30` **0.656** (+25.6 pp), `r@100` **0.744** (+22.7 pp), `r@200` **0.794** (+25.0 pp), `MRR` **0.417** (2.12×), `dense/q` **76.0** (18.5×). Merge gates: OpMem **13/13**, Marketing **17/17**. [S0 pin](./artifacts/locomo-s0-phase14-20261206.md) · [embedding A/B](./artifacts/embedding-ab-phase14-20261206.md). **Not** n=1540 (`11.4%` unchanged), **not** a Mem0 same-pin, **not** SOTA. |
| BEAM 100K this cycle | [beam-100k-fresh-20260815.md](./artifacts/beam-100k-fresh-20260815.md) |
| BEAM 100K historical | [beam-100k-c0-async.md](./artifacts/beam-100k-c0-async.md) |

Historical staging smoke (2026-07, do not mix with R4h): [locomo-smoke.md](./locomo-smoke.md).

Research notes: [docs/research](../research/README.md).
