#!/usr/bin/env python3
"""Fresh-ingest LoCoMo into a Brainy tenant prefix, then stop.

Enqueues every conversation first so the worker extracts subjects in parallel,
then blocks until every extraction job has finished. Fails closed: any failed
job is an error, never a silently thinner store.

Score the tenant afterwards with ``run_protocol.py --tenant-prefix <prefix>``.

Usage:
  cd evals && python -m public.locomo.brainy_ingest --base-url http://127.0.0.1:18090 --tenant-prefix s0-p15
"""
from __future__ import annotations

import argparse
import json
import pathlib
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parents[3]
EVALS = ROOT / "evals"
if str(EVALS) not in sys.path:
    sys.path.insert(0, str(EVALS))

from public.backends.brainy import BrainyBackend  # noqa: E402
from public.locomo.dataset import ensure_dataset, iter_sessions, load_conversations  # noqa: E402
from public.locomo.run_smoke import ingest_conversation  # noqa: E402


def main() -> int:
    parser = argparse.ArgumentParser(description="Fresh-ingest LoCoMo into Brainy")
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--tenant-prefix", required=True)
    parser.add_argument("--conversations", type=int, default=10)
    parser.add_argument("--timeout", type=float, default=7200.0)
    parser.add_argument("--summary", default="", help="Optional JSON path for ingest accounting")
    args = parser.parse_args()

    path, sha = ensure_dataset()
    conversations = load_conversations(path)[: args.conversations]
    backend = BrainyBackend(
        args.base_url,
        tenant_prefix=args.tenant_prefix,
        async_ingest=True,
        async_timeout_s=args.timeout,
        publish_mode=True,
    )
    started = time.time()
    turns: dict[str, int] = {}
    for conversation in conversations:
        sample_id = str(conversation.get("sample_id") or "")
        sessions = iter_sessions(conversation)
        turns[sample_id] = ingest_conversation(backend, sample_id, sessions, wait_jobs=False)
        print(f"[{sample_id}] enqueued {turns[sample_id]} turns", flush=True)

    accounting: dict[str, dict] = {}
    failed = 0
    for conversation in conversations:
        sample_id = str(conversation.get("sample_id") or "")
        acct = backend.wait_until_jobs_done(sample_id)
        accounting[sample_id] = acct
        failed += int(acct.get("jobs_failed") or 0)
        print(
            f"[{sample_id}] jobs {acct.get('jobs_completed')}/{acct.get('jobs_expected')} "
            f"failed={acct.get('jobs_failed')}",
            flush=True,
        )
    summary = {
        "tenant_prefix": args.tenant_prefix,
        "dataset_sha256": sha,
        "turns": turns,
        "jobs": accounting,
        "jobs_failed": failed,
        "elapsed_s": round(time.time() - started, 1),
    }
    print(json.dumps({k: v for k, v in summary.items() if k != "jobs"}), flush=True)
    if args.summary:
        pathlib.Path(args.summary).write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
