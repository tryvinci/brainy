#!/usr/bin/env python3
"""Ingest LoCoMo into Mem0 Platform following Mem0's own published protocol.

Mirrors ``mem0ai/memory-benchmarks`` ``benchmarks/locomo/run.py``:

- one turn per add (``CHUNK_SIZE = 1``)
- content ``"{speaker}: {text}"`` plus the same ``[Sharing image ...]`` tag
- role ``user`` for speaker A, ``assistant`` for speaker B
- session date sent as a unix ``timestamp``
- turns of one conversation are added in order; conversations run in parallel
- each add waits for its Platform event to finish before the next one

The user-id namespace is fixed (``--namespace``) and progress is checkpointed,
so the store is ingested once and can then be scored many times by
``run_protocol.py`` without paying for ingest again.

Usage:
  cd evals && MEM0_API_KEY=... python -m public.locomo.mem0_ingest --namespace samepin-a
"""
from __future__ import annotations

import argparse
import json
import pathlib
import sys
import threading
import time
from concurrent.futures import ThreadPoolExecutor

ROOT = pathlib.Path(__file__).resolve().parents[3]
EVALS = ROOT / "evals"
if str(EVALS) not in sys.path:
    sys.path.insert(0, str(EVALS))

from competitors.mem0_adapter import Mem0Adapter, observed_at_to_epoch  # noqa: E402
from public.locomo.dataset import ensure_dataset, load_conversations  # noqa: E402


def mem0_locomo_user_id(namespace: str, sample_id: str) -> str:
    return f"locomo-{namespace}::{sample_id}"


def session_keys(convo: dict) -> list[int]:
    nums = []
    for key, value in convo.items():
        if key.startswith("session_") and not key.endswith("_date_time") and isinstance(value, list):
            suffix = key[len("session_") :]
            if suffix.isdigit():
                nums.append(int(suffix))
    return sorted(set(nums))


def turn_message(turn: dict, speaker_a: str) -> dict | None:
    """Same message shape as Mem0's ``session_to_chunks``."""
    speaker = str(turn.get("speaker") or "")
    text = str(turn.get("text") or "")
    blip = str(turn.get("blip_caption") or "")
    query = str(turn.get("query") or "")
    if query and blip:
        tag = f"[Sharing image - query: {query}. The image shows: {blip}]"
    elif query:
        tag = f"[Sharing image - query for: {query}]"
    elif blip:
        tag = f"[Sharing image that shows: {blip}]"
    else:
        tag = ""
    if tag:
        text = f"{text} {tag}" if text else tag
    if not text.strip():
        return None
    role = "user" if speaker == speaker_a else "assistant"
    return {"role": role, "content": f"{speaker}: {text}"}


def conversation_turns(conversation: dict) -> list[tuple[str, int | None, dict]]:
    """Flatten to ``(turn_key, session_epoch, message)`` in conversation order."""
    convo = conversation.get("conversation") or {}
    speaker_a = str(convo.get("speaker_a") or "")
    out: list[tuple[str, int | None, dict]] = []
    for num in session_keys(convo):
        epoch = observed_at_to_epoch(convo.get(f"session_{num}_date_time"))
        for idx, turn in enumerate(convo.get(f"session_{num}") or []):
            if not isinstance(turn, dict):
                continue
            msg = turn_message(turn, speaker_a)
            if msg is None:
                continue
            out.append((f"session_{num}_c{idx}", epoch, msg))
    return out


class Checkpoint:
    def __init__(self, path: pathlib.Path) -> None:
        self.path = path
        self.lock = threading.Lock()
        self.data: dict = {"done": {}, "failed": {}}
        if path.exists():
            self.data = json.loads(path.read_text(encoding="utf-8"))
            self.data.setdefault("done", {})
            self.data.setdefault("failed", {})

    def done(self, sample_id: str) -> set[str]:
        with self.lock:
            return set(self.data["done"].get(sample_id, []))

    def mark(self, sample_id: str, key: str, *, ok: bool, reason: str = "") -> None:
        with self.lock:
            if ok:
                self.data["done"].setdefault(sample_id, []).append(key)
                self.data["failed"].get(sample_id, {}).pop(key, None)
            else:
                self.data["failed"].setdefault(sample_id, {})[key] = reason[:300]
            tmp = self.path.with_suffix(".tmp")
            tmp.write_text(json.dumps(self.data), encoding="utf-8")
            tmp.replace(self.path)


def ingest_one(
    adapter: Mem0Adapter,
    checkpoint: Checkpoint,
    namespace: str,
    conversation: dict,
    *,
    retries: int,
) -> tuple[str, int, int]:
    sample_id = str(conversation.get("sample_id") or "")
    user_id = mem0_locomo_user_id(namespace, sample_id)
    turns = conversation_turns(conversation)
    done = checkpoint.done(sample_id)
    ok = len(done)
    failed = 0
    for key, epoch, msg in turns:
        if key in done:
            continue
        last = ""
        for attempt in range(retries):
            try:
                adapter.add_messages(user_id, [msg], timestamp=epoch)
                last = ""
                break
            except Exception as exc:  # noqa: BLE001
                last = f"{type(exc).__name__}: {exc}"
                time.sleep(min(60.0, 3.0 * (attempt + 1)))
        if last:
            failed += 1
            checkpoint.mark(sample_id, key, ok=False, reason=last)
        else:
            ok += 1
            checkpoint.mark(sample_id, key, ok=True)
        if (ok + failed) % 50 == 0:
            print(f"[{sample_id}] {ok + failed}/{len(turns)} ok={ok} failed={failed}", flush=True)
    print(f"[{sample_id}] DONE {ok}/{len(turns)} ok, {failed} failed", flush=True)
    return sample_id, ok, failed


def main() -> int:
    parser = argparse.ArgumentParser(description="Ingest LoCoMo into Mem0 Platform (Mem0's own protocol)")
    parser.add_argument("--namespace", required=True, help="Fixed user-id namespace, reused when scoring")
    parser.add_argument("--conversations", type=int, default=10)
    parser.add_argument("--workers", type=int, default=10, help="Conversations ingested in parallel")
    parser.add_argument("--retries", type=int, default=5)
    parser.add_argument("--event-timeout", type=float, default=300.0)
    parser.add_argument(
        "--checkpoint",
        default="",
        help="Progress file (default: ~/.cache/brainy-evals/mem0-<namespace>.json)",
    )
    args = parser.parse_args()

    adapter = Mem0Adapter(event_timeout_s=args.event_timeout)
    if not adapter.available():
        raise SystemExit("MEM0_API_KEY is required")
    path, _sha = ensure_dataset()
    conversations = load_conversations(path)[: args.conversations]
    ck_path = pathlib.Path(
        args.checkpoint
        or pathlib.Path.home() / ".cache" / "brainy-evals" / f"mem0-{args.namespace}.json"
    )
    ck_path.parent.mkdir(parents=True, exist_ok=True)
    checkpoint = Checkpoint(ck_path)

    total = sum(len(conversation_turns(c)) for c in conversations)
    print(f"mem0 ingest namespace={args.namespace} conversations={len(conversations)} turns={total}", flush=True)
    started = time.time()
    with ThreadPoolExecutor(max_workers=max(1, args.workers)) as pool:
        results = list(
            pool.map(
                lambda c: ingest_one(adapter, checkpoint, args.namespace, c, retries=args.retries),
                conversations,
            )
        )
    ok = sum(r[1] for r in results)
    failed = sum(r[2] for r in results)
    print(
        f"mem0 ingest finished ok={ok} failed={failed} total={total} "
        f"elapsed_s={time.time() - started:.0f} add_path={adapter.add_path}",
        flush=True,
    )
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
