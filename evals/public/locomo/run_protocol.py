#!/usr/bin/env python3
"""Score a memory system on LoCoMo under Mem0's published protocol.

One runner, two systems, identical rules:

  search (top-k 200)  ->  Mem0's answer prompt  ->  two judges

- The answer prompt and the lenient judge are Mem0's own published text
  (``mem0_protocol.py``, vendored unmodified from mem0ai/memory-benchmarks).
- Every answer is also graded by this repo's strict judge, which requires the
  same key facts as the gold answer and gives no partial credit.

Both verdicts are stored per question, so a result can always be read as
"under Mem0's judge" and "under a strict judge" from one set of answers.

Lanes:
  industry-search  search -> shared answerer -> judges        (brainy, mem0)
  product-recall   POST /recall (Brainy's own reader) -> judges (brainy only)

Ingest is a separate step (``brainy_ingest.py`` / ``mem0_ingest.py``) so a
store is written once and scored as often as needed. Runs are resumable: a
question already in the run's JSONL is not asked again.

Usage:
  cd evals
  python -m public.locomo.run_protocol --system brainy --base-url http://127.0.0.1:18090 \\
      --tenant-prefix s0-p15 --stratified 180 --answerer-model gpt-5.1 --judge-model gpt-5.1
  python -m public.locomo.run_protocol --system mem0 --mem0-namespace samepin-20261206 \\
      --stratified 180 --answerer-model gpt-5.1 --judge-model gpt-5.1
"""
from __future__ import annotations

import argparse
import json
import os
import pathlib
import statistics
import subprocess
import sys
import threading
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from datetime import datetime, timezone

ROOT = pathlib.Path(__file__).resolve().parents[3]
EVALS = ROOT / "evals"
if str(EVALS) not in sys.path:
    sys.path.insert(0, str(EVALS))

from httputil import get_json, post_json  # noqa: E402
from public.judge import llm_judge  # noqa: E402
from public.llm import LLMConfig, chat_completion, resolve_config  # noqa: E402
from public.locomo import mem0_protocol  # noqa: E402
from public.locomo.dataset import (  # noqa: E402
    LOCOMO_DATASET_URL,
    ensure_dataset,
    iter_sessions,
    load_conversations,
    scored_question_pool,
    stratified_questions,
)
from public.locomo.mem0_ingest import mem0_locomo_user_id  # noqa: E402
from public.schema import CATEGORY_NAMES  # noqa: E402

PROTOCOL_ID = "mem0-published-locomo"
ANSWER_MAX_TOKENS = 4096  # mem0ai/memory-benchmarks LLMClient.generate default


def git_commit() -> str:
    try:
        return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, stderr=subprocess.DEVNULL).decode().strip()
    except Exception:  # noqa: BLE001
        return ""


def to_utc_naive_iso(value: str) -> str:
    """Normalize any ISO timestamp to naive UTC so both systems date identically.

    Mem0's ``_to_human_date`` only parses offset-free timestamps; an offset
    silently degrades the date to ``YYYY-MM-DD``, and a non-UTC offset can move
    an evening session to the next calendar day.
    """
    text = (value or "").strip()
    if not text:
        return ""
    try:
        parsed = datetime.fromisoformat(text.replace("Z", "+00:00"))
    except ValueError:
        return text
    if parsed.tzinfo is not None:
        parsed = parsed.astimezone(timezone.utc).replace(tzinfo=None)
    return parsed.strftime("%Y-%m-%dT%H:%M:%S")


class BrainySearch:
    name = "brainy"

    def __init__(self, base_url: str, tenant_prefix: str, *, search_mode: str, recall_synthesis: str) -> None:
        self.base_url = base_url.rstrip("/")
        self.tenant_prefix = tenant_prefix
        self.search_mode = search_mode
        self.recall_synthesis = recall_synthesis

    def tenant(self, sample_id: str) -> str:
        return f"{self.tenant_prefix}-{sample_id}"

    def search(self, sample_id: str, query: str, top_k: int) -> list[dict]:
        params = {"tenant_id": self.tenant(sample_id), "subject_id": sample_id, "q": query, "limit": str(top_k)}
        if self.search_mode:
            params["mode"] = self.search_mode
        body = get_json(self.base_url, "/memories/search", params, timeout=180)
        out = []
        for item in (body.get("results") or [])[:top_k]:
            out.append(
                {
                    "id": item.get("memory_id", ""),
                    "memory": item.get("content", ""),
                    "score": float(item.get("score") or 0),
                    "created_at": to_utc_naive_iso(item.get("observed_at") or ""),
                }
            )
        return out

    def recall(self, sample_id: str, query: str, top_k: int) -> dict:
        payload = {"tenant_id": self.tenant(sample_id), "subject_id": sample_id, "q": query, "mode": "answer", "top_k": top_k}
        if self.recall_synthesis:
            payload["synthesis"] = self.recall_synthesis
        return post_json(self.base_url, "/recall", payload, timeout=300, retries=2)


class Mem0Search:
    name = "mem0"

    def __init__(self, namespace: str) -> None:
        from competitors.mem0_adapter import Mem0Adapter

        self.client = Mem0Adapter()
        if not self.client.available():
            raise SystemExit("MEM0_API_KEY is required for --system mem0")
        self.namespace = namespace

    def search(self, sample_id: str, query: str, top_k: int) -> list[dict]:
        last: Exception | None = None
        for attempt in range(5):
            try:
                raw = self.client.search(mem0_locomo_user_id(self.namespace, sample_id), query, top_k=top_k)
                break
            except Exception as exc:  # noqa: BLE001
                last = exc
                time.sleep(3.0 * (attempt + 1))
        else:
            raise RuntimeError(f"mem0 search failed: {last}")
        raw = sorted(raw, key=lambda r: r.get("score", 0), reverse=True)
        out = []
        for item in raw[:top_k]:
            out.append(
                {
                    "id": item.get("id", ""),
                    "memory": item.get("memory", ""),
                    "score": float(item.get("score") or 0),
                    "created_at": to_utc_naive_iso(item.get("created_at") or ""),
                }
            )
        return out


def generate_answer(question: str, results: list[dict], reference_date: str, cfg: LLMConfig, effort: str) -> str:
    prompt = mem0_protocol.get_answer_generation_prompt(question, results, reference_date=reference_date)
    raw = ""
    for max_tokens in (ANSWER_MAX_TOKENS, ANSWER_MAX_TOKENS * 2):
        raw = chat_completion(
            [{"role": "user", "content": prompt}],
            cfg,
            temperature=0.0,
            max_tokens=max_tokens,
            reasoning_effort=effort,
        )
        if raw.strip():
            break
    if "ANSWER:" in raw:
        raw = raw.rsplit("ANSWER:", 1)[-1].strip()
    return raw.strip()


def mem0_published_judge(category: int, question: str, gold: str, answer: str, cfg: LLMConfig, effort: str) -> tuple[str, str]:
    """Mem0's judge, parsed the way their runner parses it (label == CORRECT)."""
    prompt = mem0_protocol.get_judge_prompt(category, question, mem0_protocol.preprocess_answer(category, gold), answer)
    for _ in range(3):
        raw = chat_completion(
            [
                {"role": "system", "content": mem0_protocol.JUDGE_SYSTEM_PROMPT},
                {"role": "user", "content": prompt},
            ],
            cfg,
            temperature=0.0,
            force_json=True,
            max_tokens=ANSWER_MAX_TOKENS,
            reasoning_effort=effort,
        )
        try:
            parsed = json.loads(raw.strip())
        except (ValueError, json.JSONDecodeError):
            start, end = raw.find("{"), raw.rfind("}")
            if start < 0 or end <= start:
                continue
            try:
                parsed = json.loads(raw[start : end + 1])
            except (ValueError, json.JSONDecodeError):
                continue
        if isinstance(parsed, dict) and "final" in parsed and len(parsed) == 1 and isinstance(parsed["final"], dict):
            parsed = parsed["final"]
        if not isinstance(parsed, dict):
            continue
        label = str(parsed.get("label", "")).upper()
        if label in {"CORRECT", "WRONG"}:
            return label, str(parsed.get("reasoning", ""))
    return "WRONG", "judge output unparseable"


def reference_date(conversation: dict) -> str:
    sessions = iter_sessions(conversation)
    dated = [s.get("observed_at") or "" for s in sessions if s.get("observed_at")]
    return dated[-1] if dated else "2023"


def score_question(row: dict, ctx: dict) -> dict:
    args = ctx["args"]
    backend = ctx["backend"]
    sample_id = row["sample_id"]
    question = row["question"]
    gold = str(row["answer"])
    category = int(row.get("category") or 0)
    record: dict = {
        "id": f"{sample_id}-{row['id']}",
        "sample_id": sample_id,
        "group": row.get("group") or CATEGORY_NAMES.get(category, str(category)),
        "category_id": category,
        "question": question,
        "ground_truth": gold,
    }
    started = time.perf_counter()
    if args.lane == "product-recall":
        body = backend.recall(sample_id, question, args.recall_top_k)
        record["search_latency_ms"] = round((time.perf_counter() - started) * 1000.0, 1)
        memories = body.get("memories") or []
        record["total_results"] = len(memories)
        record["context_chars"] = len(body.get("context_block") or "")
        if body.get("abstained") or not (body.get("answer") or "").strip():
            answer = "not in memory"
            record["abstained"] = True
        else:
            answer = str(body.get("answer") or "").strip()
        explain = body.get("explain") or {}
        record["reader_error"] = explain.get("reader_error", "")
        record["answer_model"] = explain.get("reader_model", "")
    else:
        results = backend.search(sample_id, question, args.top_k)
        record["search_latency_ms"] = round((time.perf_counter() - started) * 1000.0, 1)
        record["total_results"] = len(results)
        record["context_chars"] = sum(len(r.get("memory") or "") for r in results)
        if ctx["retrieval_log"] is not None:
            with ctx["lock"]:
                ctx["retrieval_log"].write(json.dumps({"id": record["id"], "results": results}) + "\n")
        answer = generate_answer(question, results, ctx["reference_dates"][sample_id], ctx["answerer"], args.reasoning_effort)
        record["answer_model"] = ctx["answerer"].label
    record["generated_answer"] = answer

    label, reason = mem0_published_judge(category, question, gold, answer, ctx["judge"], args.reasoning_effort)
    record["judge_mem0_published"] = label
    record["judge_mem0_published_reason"] = reason
    strict = llm_judge(answer, gold, question, ctx["judge"])
    record["judge_strict"] = strict.judgment
    record["judge_strict_reason"] = strict.reason
    return record


def summarize(rows: list[dict], key: str) -> dict:
    groups: dict[str, list[dict]] = {}
    for r in rows:
        groups.setdefault(r["group"], []).append(r)
    out = {
        "correct": sum(1 for r in rows if r.get(key) == "CORRECT"),
        "total": len(rows),
        "by_group": {},
    }
    out["accuracy"] = round(out["correct"] / out["total"], 4) if rows else 0.0
    for g, items in sorted(groups.items()):
        c = sum(1 for r in items if r.get(key) == "CORRECT")
        out["by_group"][g] = {"correct": c, "total": len(items), "accuracy": round(c / len(items), 4)}
    return out


def percentile(values: list[float], pct: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = min(len(ordered) - 1, max(0, int(round(pct / 100.0 * (len(ordered) - 1)))))
    return round(ordered[idx], 1)


def render_report(meta: dict, lenient: dict, strict: dict, lat: dict) -> str:
    lines = [
        f"# LoCoMo — `{meta['run_id']}`",
        "",
        f"- **System:** {meta['system']} ({meta['lane']})",
        f"- **Protocol:** {PROTOCOL_ID} (prompts vendored from mem0ai/memory-benchmarks)",
        f"- **Answerer:** `{meta['answerer_model']}`  **Judge:** `{meta['judge_model']}`  reasoning effort `{meta['reasoning_effort'] or 'default'}`",
        f"- **Sample:** n={meta['n']} ({meta['sample']}), top-k {meta['top_k']}",
        f"- **Dataset SHA256:** `{meta['dataset_sha256']}`",
        f"- **Commit:** `{meta['commit']}`",
        "",
        "| Judge | Overall | " + " | ".join(sorted(lenient["by_group"])) + " |",
        "| --- | ---: | " + " | ".join("---:" for _ in lenient["by_group"]) + " |",
    ]
    for name, s in (("Mem0 published judge", lenient), ("Strict judge", strict)):
        cells = [f"{s['by_group'][g]['correct']}/{s['by_group'][g]['total']}" for g in sorted(s["by_group"])]
        lines.append(f"| {name} | **{s['correct']}/{s['total']} ({s['accuracy'] * 100:.1f}%)** | " + " | ".join(cells) + " |")
    lines += [
        "",
        f"Latency p50/p95: {lat['p50']} / {lat['p95']} ms. Mean context: {lat['mean_context_chars']} chars over {lat['mean_results']} memories.",
        "",
    ]
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description="LoCoMo under Mem0's published protocol, for Brainy or Mem0")
    parser.add_argument("--system", choices=("brainy", "mem0"), required=True)
    parser.add_argument("--lane", choices=("industry-search", "product-recall"), default="industry-search")
    parser.add_argument("--base-url", default=os.environ.get("BRAINY_BASE_URL", "http://127.0.0.1:8080"))
    parser.add_argument("--tenant-prefix", default="")
    parser.add_argument("--search-mode", default="hybrid", help="Brainy search mode (hybrid | legacy | '' for server default)")
    parser.add_argument("--recall-synthesis", default="reader", help="Brainy /recall synthesis value")
    parser.add_argument("--recall-top-k", type=int, default=60)
    parser.add_argument("--mem0-namespace", default="")
    parser.add_argument("--stratified", type=int, default=0, help="Stratified sample size; 0 = every scored question (n=1540)")
    parser.add_argument("--seed", type=int, default=1)
    parser.add_argument("--top-k", type=int, default=200)
    parser.add_argument("--answerer-model", default="gpt-5.1")
    parser.add_argument("--judge-model", default="gpt-5.1")
    parser.add_argument("--reasoning-effort", default="", help="Passed to reasoning models; empty = model default")
    parser.add_argument("--workers", type=int, default=12)
    parser.add_argument("--run-id", required=True)
    parser.add_argument("--out-dir", default=str(ROOT / "docs" / "benchmarks" / "runs"))
    parser.add_argument("--save-retrieval", action="store_true", help="Also store every retrieved context (large)")
    args = parser.parse_args()

    if args.system == "mem0" and args.lane != "industry-search":
        raise SystemExit("product-recall is a Brainy lane; Mem0 runs industry-search")
    if args.system == "brainy" and not args.tenant_prefix:
        raise SystemExit("--tenant-prefix is required for --system brainy")
    if args.system == "mem0" and not args.mem0_namespace:
        raise SystemExit("--mem0-namespace is required for --system mem0")

    dataset_path, dataset_sha = ensure_dataset()
    conversations = load_conversations(dataset_path)
    pool = scored_question_pool(conversations)
    sample = stratified_questions(pool, args.stratified, args.seed) if args.stratified else list(pool)
    ref_dates = {str(c.get("sample_id")): reference_date(c) for c in conversations}

    answerer = resolve_config(model=args.answerer_model)
    judge = resolve_config(model=args.judge_model)
    if answerer is None or judge is None:
        raise SystemExit("OPENAI_API_KEY / LLM_API_KEY is required")
    answerer = LLMConfig(answerer.base_url, answerer.api_key, answerer.model, answerer.json_mode, timeout_s=600.0)
    judge = LLMConfig(judge.base_url, judge.api_key, judge.model, judge.json_mode, timeout_s=600.0)

    if args.system == "brainy":
        backend = BrainySearch(args.base_url, args.tenant_prefix, search_mode=args.search_mode, recall_synthesis=args.recall_synthesis)
    else:
        backend = Mem0Search(args.mem0_namespace)

    out_dir = pathlib.Path(args.out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    jsonl_path = out_dir / f"{args.run_id}.jsonl"
    done: dict[str, dict] = {}
    if jsonl_path.exists():
        for line in jsonl_path.read_text(encoding="utf-8").splitlines():
            if line.strip():
                rec = json.loads(line)
                done[rec["id"]] = rec
    todo = [r for r in sample if f"{r['sample_id']}-{r['id']}" not in done]
    print(
        f"system={args.system} lane={args.lane} n={len(sample)} resume_done={len(done)} todo={len(todo)} "
        f"answerer={answerer.label} judge={judge.label}",
        flush=True,
    )

    lock = threading.Lock()
    retrieval_log = (out_dir / f"{args.run_id}.retrieval.jsonl").open("a", encoding="utf-8") if args.save_retrieval else None
    ctx = {
        "args": args,
        "backend": backend,
        "answerer": answerer,
        "judge": judge,
        "reference_dates": ref_dates,
        "lock": lock,
        "retrieval_log": retrieval_log,
    }
    errors = 0
    with jsonl_path.open("a", encoding="utf-8") as sink, ThreadPoolExecutor(max_workers=max(1, args.workers)) as pool_exec:
        futures = {pool_exec.submit(score_question, row, ctx): row for row in todo}
        for n, fut in enumerate(as_completed(futures), 1):
            row = futures[fut]
            try:
                rec = fut.result()
            except Exception as exc:  # noqa: BLE001
                errors += 1
                print(f"  ERROR {row['sample_id']}-{row['id']}: {type(exc).__name__}: {str(exc)[:200]}", flush=True)
                continue
            with lock:
                done[rec["id"]] = rec
                sink.write(json.dumps(rec) + "\n")
                sink.flush()
            if n % 20 == 0 or n == len(todo):
                rows = list(done.values())
                a = sum(1 for r in rows if r["judge_mem0_published"] == "CORRECT")
                b = sum(1 for r in rows if r["judge_strict"] == "CORRECT")
                print(f"  {len(rows)}/{len(sample)} mem0-judge={a} strict={b} errors={errors}", flush=True)
    if retrieval_log is not None:
        retrieval_log.close()

    wanted = {f"{r['sample_id']}-{r['id']}" for r in sample}
    rows = [r for rid, r in done.items() if rid in wanted]
    lenient = summarize(rows, "judge_mem0_published")
    strict = summarize(rows, "judge_strict")
    lats = [float(r.get("search_latency_ms") or 0) for r in rows]
    lat = {
        "p50": percentile(lats, 50),
        "p95": percentile(lats, 95),
        "mean_context_chars": int(statistics.mean([r.get("context_chars") or 0 for r in rows])) if rows else 0,
        "mean_results": round(statistics.mean([r.get("total_results") or 0 for r in rows]), 1) if rows else 0,
    }
    meta = {
        "run_id": args.run_id,
        "protocol": PROTOCOL_ID,
        "system": args.system,
        "lane": args.lane,
        "answerer_model": answerer.label if args.lane == "industry-search" else "product reader (server-side)",
        "judge_model": judge.label,
        "reasoning_effort": args.reasoning_effort,
        "top_k": args.top_k if args.lane == "industry-search" else args.recall_top_k,
        "n": len(rows),
        "expected_n": len(sample),
        "errors": errors,
        "sample": f"stratified {args.stratified} seed {args.seed}" if args.stratified else "all scored questions, categories 1-4",
        "dataset_url": LOCOMO_DATASET_URL,
        "dataset_sha256": dataset_sha,
        "commit": git_commit() if args.system == "brainy" else "",
        "tenant_prefix": args.tenant_prefix,
        "mem0_namespace": args.mem0_namespace,
        "search_mode": args.search_mode if args.system == "brainy" else "",
        "timestamp": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    }
    summary = {"metadata": meta, "judge_mem0_published": lenient, "judge_strict": strict, "latency": lat}
    (out_dir / f"{args.run_id}.summary.json").write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")
    (out_dir / f"{args.run_id}.md").write_text(render_report(meta, lenient, strict, lat), encoding="utf-8")
    print(json.dumps({"mem0_published_judge": f"{lenient['correct']}/{lenient['total']}", "strict_judge": f"{strict['correct']}/{strict['total']}", "errors": errors, **lat}))
    print(f"wrote {out_dir / (args.run_id + '.summary.json')}")
    return 0 if errors == 0 and len(rows) == len(sample) else 1


if __name__ == "__main__":
    raise SystemExit(main())
