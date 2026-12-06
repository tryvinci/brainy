#!/usr/bin/env python3
"""Paired comparison of two run_protocol.py result files.

Two systems scored on the same questions are not independent samples, so the
honest test is paired: count the questions only one system got right and ask
whether that split could be chance (exact McNemar). A difference in headline
percent with a p-value near 0.5 is a tie, and this tool says so.

Usage:
    python3 -m public.locomo.compare_runs A.jsonl B.jsonl [--label-a brainy --label-b mem0]
        [--judge judge_mem0_published] [--subset-stratified 180 --seed 1] [--json-out out.json]
"""
from __future__ import annotations

import argparse
import json
import math
import pathlib
import random
import sys

ROOT = pathlib.Path(__file__).resolve().parents[3]
EVALS = ROOT / "evals"
if str(EVALS) not in sys.path:
    sys.path.insert(0, str(EVALS))


def load(path: str) -> dict[str, dict]:
    rows: dict[str, dict] = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            row = json.loads(line)
            if row.get("error"):
                continue
            rows[row["id"]] = row
    return rows


def mcnemar_exact(only_a: int, only_b: int) -> float:
    """Two-sided exact binomial test on the discordant pairs."""
    n = only_a + only_b
    if n == 0:
        return 1.0
    k = min(only_a, only_b)
    tail = sum(math.comb(n, i) for i in range(0, k + 1)) / (2**n)
    return min(1.0, 2.0 * tail)


def bootstrap_diff(pairs: list[tuple[int, int]], iterations: int = 10000, seed: int = 7) -> tuple[float, float]:
    """95% interval for accuracy(A) - accuracy(B), resampling questions."""
    if not pairs:
        return 0.0, 0.0
    rng = random.Random(seed)
    n = len(pairs)
    diffs = []
    for _ in range(iterations):
        total = 0
        for _ in range(n):
            a, b = pairs[rng.randrange(n)]
            total += a - b
        diffs.append(total / n)
    diffs.sort()
    return diffs[int(0.025 * iterations)], diffs[int(0.975 * iterations) - 1]


def compare(a: dict[str, dict], b: dict[str, dict], judge: str, ids: list[str]) -> dict:
    groups: dict[str, list[tuple[int, int]]] = {}
    pairs: list[tuple[int, int]] = []
    for qid in ids:
        ra, rb = a[qid], b[qid]
        pa = 1 if ra.get(judge) == "CORRECT" else 0
        pb = 1 if rb.get(judge) == "CORRECT" else 0
        pairs.append((pa, pb))
        groups.setdefault(ra.get("group", "?"), []).append((pa, pb))

    def block(items: list[tuple[int, int]]) -> dict:
        n = len(items)
        ca = sum(x for x, _ in items)
        cb = sum(y for _, y in items)
        only_a = sum(1 for x, y in items if x and not y)
        only_b = sum(1 for x, y in items if y and not x)
        lo, hi = bootstrap_diff(items)
        return {
            "n": n,
            "a_correct": ca,
            "b_correct": cb,
            "a_accuracy": round(ca / n, 4) if n else 0.0,
            "b_accuracy": round(cb / n, 4) if n else 0.0,
            "diff_pp": round(100.0 * (ca - cb) / n, 2) if n else 0.0,
            "diff_ci95_pp": [round(100 * lo, 2), round(100 * hi, 2)],
            "both_correct": sum(1 for x, y in items if x and y),
            "only_a": only_a,
            "only_b": only_b,
            "neither": sum(1 for x, y in items if not x and not y),
            "mcnemar_p": round(mcnemar_exact(only_a, only_b), 4),
        }

    return {"overall": block(pairs), "by_group": {g: block(v) for g, v in sorted(groups.items())}}


def verdict(block: dict, label_a: str, label_b: str) -> str:
    if block["mcnemar_p"] >= 0.05:
        return "tie (difference is within chance, paired test)"
    return f"{label_a if block['diff_pp'] > 0 else label_b} ahead (paired test p<0.05)"


def render(result: dict, label_a: str, label_b: str, judge: str, sample: str) -> str:
    lines = [
        f"Paired comparison — judge `{judge}` — {sample}",
        "",
        f"| Group | n | {label_a} | {label_b} | diff (pp) | 95% CI (pp) | only {label_a} | only {label_b} | McNemar p | Read |",
        "| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: | --- |",
    ]
    rows = [("overall", result["overall"])] + list(result["by_group"].items())
    for name, blk in rows:
        lines.append(
            f"| {name} | {blk['n']} | {blk['a_correct']} ({blk['a_accuracy'] * 100:.1f}%) | "
            f"{blk['b_correct']} ({blk['b_accuracy'] * 100:.1f}%) | {blk['diff_pp']:+.1f} | "
            f"{blk['diff_ci95_pp'][0]:+.1f} to {blk['diff_ci95_pp'][1]:+.1f} | {blk['only_a']} | {blk['only_b']} | "
            f"{blk['mcnemar_p']:.3f} | {verdict(blk, label_a, label_b)} |"
        )
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("a")
    parser.add_argument("b")
    parser.add_argument("--label-a", default="A")
    parser.add_argument("--label-b", default="B")
    parser.add_argument("--judge", default="judge_mem0_published", choices=("judge_mem0_published", "judge_strict"))
    parser.add_argument("--subset-stratified", type=int, default=0, help="Restrict to the stratified sample of this size")
    parser.add_argument("--seed", type=int, default=1)
    parser.add_argument("--json-out", default="")
    args = parser.parse_args()

    a, b = load(args.a), load(args.b)
    ids = sorted(set(a) & set(b))
    sample = f"n={len(ids)} shared questions"
    if args.subset_stratified:
        from public.locomo.dataset import ensure_dataset, load_conversations, scored_question_pool, stratified_questions

        dataset_path, _ = ensure_dataset()
        pool = scored_question_pool(load_conversations(dataset_path))
        chosen = stratified_questions(pool, args.subset_stratified, args.seed)
        wanted = {f"{r['sample_id']}-{r['id']}" for r in chosen}
        ids = [i for i in ids if i in wanted]
        sample = f"stratified {args.subset_stratified} seed {args.seed} (n={len(ids)} shared)"
    missing = (set(a) ^ set(b)) if not args.subset_stratified else set()
    if missing:
        print(f"note: {len(missing)} questions are in only one file and are ignored", file=sys.stderr)

    result = compare(a, b, args.judge, ids)
    result["judge"] = args.judge
    result["sample"] = sample
    result["labels"] = {"a": args.label_a, "b": args.label_b}
    print(render(result, args.label_a, args.label_b, args.judge, sample))
    if args.json_out:
        pathlib.Path(args.json_out).write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
