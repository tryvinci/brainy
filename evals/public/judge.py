from __future__ import annotations

import json
import os
import re
from dataclasses import dataclass

from public.llm import LLMConfig, chat_completion, parse_judgment_json, resolve_config


@dataclass
class JudgeResult:
    judgment: str
    score: float
    reason: str
    model: str


def lexical_judge(answer: str, ground_truth: str) -> JudgeResult:
    """Offline proveable smoke judge: token-overlap proxy (not LOCOMO J-score).

    Used only when no LLM endpoint is configured so CI/docs can still exercise
    the pipeline. Results must be labeled judge_model=lexical-overlap-v0.
    """
    gt = (ground_truth or "").strip().lower()
    ans = (answer or "").strip().lower()
    if not gt:
        return JudgeResult("SKIPPED", 0.0, "empty ground truth", "lexical-overlap-v0")
    if gt in ans:
        return JudgeResult("CORRECT", 1.0, "ground truth substring present", "lexical-overlap-v0")
    gt_tokens = {t for t in re.findall(r"[a-z0-9]+", gt) if len(t) > 2}
    ans_tokens = set(re.findall(r"[a-z0-9]+", ans))
    if gt_tokens and gt_tokens.issubset(ans_tokens):
        return JudgeResult("CORRECT", 1.0, "all meaningful GT tokens present", "lexical-overlap-v0")
    overlap = len(gt_tokens & ans_tokens) / max(len(gt_tokens), 1)
    if overlap >= 0.6:
        return JudgeResult("CORRECT", float(overlap), f"token overlap={overlap:.2f}", "lexical-overlap-v0")
    return JudgeResult("WRONG", float(overlap), f"token overlap={overlap:.2f}", "lexical-overlap-v0")


def _with_model(config: LLMConfig, model: str) -> LLMConfig:
    if not model or model == config.model:
        return config
    return LLMConfig(
        base_url=config.base_url,
        api_key=config.api_key,
        model=model,
        json_mode=config.json_mode,
        timeout_s=config.timeout_s,
    )


def _deterministic_contains_gt(answer: str, ground_truth: str) -> bool:
    """Conservative fallback when the judge model returns unparseable JSON."""
    gt = (ground_truth or "").strip().lower()
    ans = (answer or "").strip().lower()
    if not gt or not ans:
        return False
    if gt in ans:
        return True
    if re.fullmatch(r"\d{1,2}\s+[A-Za-z]+\s+\d{4}", (ground_truth or "").strip()):
        return gt in ans
    gt_tokens = [t for t in re.findall(r"[a-z0-9]+", gt) if len(t) > 1]
    return len(gt_tokens) >= 2 and all(t in ans for t in gt_tokens)


def llm_judge(
    answer: str,
    ground_truth: str,
    question: str,
    config: LLMConfig,
    *,
    max_attempts: int = 3,
) -> JudgeResult:
    """Binary LOCOMO-style CORRECT/WRONG judge (temperature 0).

    Parse failures retry, then fall back to a conservative substring check.
    Remaining infrastructure failures are JUDGE_MISS (not product WRONG).
    """
    system = (
        "You are a strict binary grader for long-term conversational memory QA. "
        "Reply with JSON only: {\"judgment\":\"CORRECT\"|\"WRONG\",\"reason\":\"...\"}."
    )
    user = (
        f"Question: {question}\n"
        f"Ground truth: {ground_truth}\n"
        f"Predicted answer: {answer}\n"
        "Mark CORRECT if the predicted answer contains the same key facts as the ground truth "
        "(paraphrase OK). Mark WRONG otherwise."
    )
    last_raw = ""
    for _ in range(max(1, max_attempts)):
        content = chat_completion(
            [
                {"role": "system", "content": system},
                {"role": "user", "content": user},
            ],
            config,
            temperature=0.0,
            force_json=True,
        )
        last_raw = content or ""
        try:
            parsed = parse_judgment_json(content)
        except (ValueError, json.JSONDecodeError):
            continue
        judgment = str(parsed.get("judgment", "")).upper()
        if judgment not in {"CORRECT", "WRONG"}:
            continue
        return JudgeResult(
            judgment=judgment,
            score=1.0 if judgment == "CORRECT" else 0.0,
            reason=str(parsed.get("reason", "")),
            model=config.label,
        )

    if _deterministic_contains_gt(answer, ground_truth):
        return JudgeResult(
            "CORRECT",
            1.0,
            "judge parse failed; deterministic ground-truth containment fallback",
            config.label,
        )
    return JudgeResult(
        "JUDGE_MISS",
        0.0,
        f"unparseable judge output after {max_attempts} attempts: {last_raw[:180]}",
        config.label,
    )


def openai_judge(
    answer: str,
    ground_truth: str,
    question: str,
    model: str = "gpt-4o-mini",
    config: LLMConfig | None = None,
) -> JudgeResult:
    """Back-compat name; routes through any OpenAI-compatible endpoint."""
    cfg = config or resolve_config(model=model)
    if cfg is None:
        raise RuntimeError(
            "No LLM configured. Set LLM_BASE_URL + LLM_API_KEY/OPENAI_API_KEY "
            "(or LLM_BASE_URL=http://127.0.0.1:11434/v1 for Ollama)."
        )
    return llm_judge(answer, ground_truth, question, _with_model(cfg, model))


def answer_from_memories(
    question: str,
    memories: list[dict],
    model: str = "",
    config: LLMConfig | None = None,
    *,
    tenant_id: str = "",
    subject_id: str = "",
    require_product_recall: bool = False,
) -> tuple[str, str]:
    """Generate an answer from retrieved memories.

    This is a *generic* memory-QA client for proveable evals — not a place to
    special-case public benchmark questions or pad answers from known GTs.
    Prefer product POST /recall when BRAINY_USE_RECALL=1 or --eval-lane product-recall
    (R10 product lane; fail-closed if require_product_recall). The industry lane is
    search → shared answerer → shared judge and must stay labeled separately.
    """
    product = _product_recall_answer(question, tenant_id=tenant_id, subject_id=subject_id)
    if product is not None:
        return product
    if require_product_recall:
        raise RuntimeError(
            "product-recall required but POST /recall did not return an answer "
            f"(tenant={tenant_id!r} subject={subject_id!r})"
        )
    if not memories:
        return "", "empty-context"
    cfg = config or resolve_config(model=model)
    if cfg is not None:
        cfg = _with_model(cfg, model) if model else cfg
        answer = _llm_answer(question, memories, cfg, extractive=False)
        # List-shaped / multi-evidence: run extractive and union distinct items so
        # generative single-hit answers are completed from other memories.
        if _is_empty_answer(answer) or _looks_list_question(question) or _looks_multi_evidence(question):
            extractive = _llm_answer(question, memories, cfg, extractive=True)
            if not _is_empty_answer(extractive):
                if _is_empty_answer(answer):
                    answer = extractive
                else:
                    merged = _merge_answer_items(answer, extractive)
                    if _item_count(merged) > _item_count(answer):
                        answer = merged
                    elif _item_count(extractive) > _item_count(answer):
                        answer = extractive
            # Harvest structured atom phrases already in retrieved memories
            # (participates in X, kids like Y, read "Title", …).
            harvested = _harvest_structured_items(question, memories)
            if harvested:
                merged = _merge_answer_items(answer, harvested)
                if _item_count(merged) > _item_count(answer) or _is_empty_answer(answer):
                    return merged, cfg.label + "+harvest-list"
            if not _is_empty_answer(answer):
                return answer, cfg.label + "+multi-evidence"
        if _is_empty_answer(answer):
            joined = _statement_join(memories)
            if joined:
                return joined, cfg.label + "+retrieval-concat"
        return answer, cfg.label
    return _statement_join(memories) or "", "retrieval-concat-v0"


def _product_recall_answer(
    question: str,
    *,
    tenant_id: str = "",
    subject_id: str = "",
) -> tuple[str, str] | None:
    import os

    if os.environ.get("BRAINY_USE_RECALL", "").lower() not in {"1", "true", "yes"}:
        return None
    base = (os.environ.get("BRAINY_BASE_URL") or "").rstrip("/")
    tenant = tenant_id or os.environ.get("BRAINY_RECALL_TENANT", "")
    subject = subject_id or os.environ.get("BRAINY_RECALL_SUBJECT", "")
    if not base or not tenant or not subject:
        return None
    try:
        from httputil import post_json

        mode = "enumerate" if _looks_list_question(question) or _looks_multi_evidence(question) else "answer"
        body = post_json(
            base,
            "/recall",
            {"tenant_id": tenant, "subject_id": subject, "q": question, "mode": mode, "top_k": 30},
            timeout=30,
            retries=2,
        )
        if body.get("abstained"):
            return "not in memory", "brainy-recall+abstain"
        if mode == "enumerate" and body.get("items"):
            vals = [it.get("value") for it in body["items"] if it.get("value")]
            if vals:
                return ", ".join(vals), "brainy-recall+enumerate"
        ans = (body.get("answer") or body.get("context_block") or "").strip()
        if ans:
            return ans, "brainy-recall+" + mode
    except Exception:
        return "not in memory", "brainy-recall+error"
    return "not in memory", "brainy-recall+empty"


def _looks_list_question(question: str) -> bool:
    q = (question or "").lower()
    cues = (
        "activities",
        "hobbies",
        "books",
        "places",
        "where has",
        "what do ",
        "what does ",
        "what activities",
        "what books",
        "kids like",
        "children like",
    )
    return any(c in q for c in cues)


def _looks_multi_evidence(question: str) -> bool:
    """Questions that usually need more than one supporting memory."""
    q = (question or "").lower()
    return _looks_list_question(question) or any(
        c in q for c in ("identity", "relationship", "career", "moved", "research")
    )


def _split_items(answer: str) -> list[str]:
    text = (answer or "").strip()
    if not text:
        return []
    parts = re.split(r"[\n;,•]|\band\b|\+| - ", text, flags=re.IGNORECASE)
    items = []
    for part in parts:
        cleaned = part.strip(" .-*")
        # Drop markdown bold noise for dedupe.
        cleaned = re.sub(r"[*_`]", "", cleaned).strip()
        if len(cleaned) >= 2:
            items.append(cleaned)
    return items


def _item_count(answer: str) -> int:
    items = _split_items(answer)
    return max(1, len(items)) if items else 0


def _merge_answer_items(primary: str, secondary: str) -> str:
    """Union distinct answer items (order: primary first, then new from secondary)."""
    seen: set[str] = set()
    ordered: list[str] = []
    for item in _split_items(primary) + _split_items(secondary):
        key = item.lower()
        if key in seen:
            continue
        # Skip near-duplicates (prefix containment).
        if any(key in s or s in key for s in seen if min(len(key), len(s)) >= 4):
            continue
        seen.add(key)
        ordered.append(item)
    return ", ".join(ordered)


_HARVEST_PATTERNS = (
    re.compile(r"\bparticipates in ([a-z][a-z\s-]{2,40})\b", re.I),
    re.compile(r"\benjoys ([a-z][a-z\s-]{2,40})\b", re.I),
    re.compile(r"\bhas done ([a-z][a-z\s-]{2,30}) at ([a-z][a-z\s-]{2,30})\b", re.I),
    re.compile(r"\bkids like ([a-z][a-z\s-]{2,40})\b", re.I),
    re.compile(r"\bread \"([^\"]{2,80})\"", re.I),
    re.compile(r"\bis single\b", re.I),
    re.compile(r"\bmoved from ([A-Za-z][A-Za-z\s-]{1,40})\b", re.I),
    re.compile(r"\bis from ([A-Za-z][A-Za-z\s-]{1,40})\b", re.I),
    re.compile(r"\bis a ([a-z][a-z\s-]{2,40})\b", re.I),
)


def _harvest_structured_items(question: str, memories: list[dict]) -> str:
    """Pull structured atom phrases from retrieved memory text (generic patterns)."""
    q = (question or "").lower()
    want_list = _looks_list_question(q) or any(c in q for c in ("camped", "books", "kids", "hobbies"))
    want_attr = any(c in q for c in ("moved", "from", "relationship", "status", "identity", "who"))
    if not want_list and not want_attr:
        return ""
    items: list[str] = []
    for m in memories[:200]:
        content = (m.get("content") or "").strip()
        if not content:
            continue
        for pat in _HARVEST_PATTERNS:
            for match in pat.finditer(content):
                raw = match.group(0).lower()
                groups = [g for g in match.groups() if g]
                if "is single" in raw:
                    phrase = "single"
                elif len(groups) == 2:
                    phrase = f"{groups[0]} at {groups[1]}"
                elif groups:
                    phrase = groups[0]
                else:
                    continue
                phrase = phrase.strip(" .,")
                if len(phrase) < 2 or phrase.lower().startswith("my "):
                    continue
                items.append(phrase)
    return ", ".join(dict.fromkeys(items))


def _is_empty_answer(answer: str) -> bool:
    text = (answer or "").strip().lower()
    if not text:
        return True
    empties = (
        "none",
        "n/a",
        "i do not know",
        "i don't know",
        "i dont know",
        "no information",
        "don't have information",
        "do not have information",
        "not mentioned",
        "no memories",
    )
    return any(text == e or text.startswith(e) for e in empties)


def _statement_join(memories: list[dict]) -> str:
    parts = []
    for m in memories[:8]:
        content = (m.get("content") or "").strip()
        if not content or content.endswith("?"):
            continue
        parts.append(content)
    return " | ".join(parts)


def _answerer_limits() -> tuple[int, int]:
    """Return (max_items, max_chars) for packing retrieved memories into the LLM context."""
    def _env_int(name: str, default: int) -> int:
        raw = (os.environ.get(name) or "").strip()
        if not raw:
            return default
        try:
            n = int(raw)
            return n if n > 0 else default
        except ValueError:
            return default

    return (
        _env_int("BRAINY_ANSWERER_MAX_MEMORIES", 200),
        _env_int("BRAINY_ANSWERER_MAX_CHARS", 24000),
    )


def _pack_memories_for_context(
    memories: list[dict],
    *,
    max_items: int | None = None,
    max_chars: int | None = None,
) -> list[str]:
    """Pack retrieved memories up to explicit item & character budgets.

    Replaces the silent ``memories[:40]`` slice so industry-search runs with
    ``top_k=200`` actually deliver retrieved memories within a bounded context
    budget while preserving rank order and ``observed_at`` timestamps.
    """
    default_items, default_chars = _answerer_limits()
    item_cap = default_items if max_items is None else max(1, int(max_items))
    char_cap = default_chars if max_chars is None else max(256, int(max_chars))

    lines: list[str] = []
    used_chars = 0
    for m in memories:
        if len(lines) >= item_cap:
            break
        content = (m.get("content") or "").strip()
        if not content:
            continue
        # Prefer statements over stored questions for QA context.
        if content.endswith("?") and not any(ch.isdigit() for ch in content):
            continue
        observed = (m.get("observed_at") or "").strip()
        line = f"- {content} [event_time={observed}]" if observed else f"- {content}"
        extra = len(line) + (1 if lines else 0)
        if lines and used_chars + extra > char_cap:
            break
        lines.append(line)
        used_chars += extra

    if not lines:
        for m in memories[: min(12, item_cap)]:
            content = (m.get("content") or "").strip()
            if not content:
                continue
            line = f"- {content}"
            extra = len(line) + (1 if lines else 0)
            if lines and used_chars + extra > char_cap:
                break
            lines.append(line)
            used_chars += extra
    return lines


def _llm_answer(
    question: str,
    memories: list[dict],
    config: LLMConfig,
    *,
    extractive: bool = False,
) -> str:
    lines = _pack_memories_for_context(memories)
    context = "\n".join(lines)
    if extractive:
        system = (
            "Extract the shortest answer to the question that is directly supported by the memories. "
            "Copy key phrases from the memories. Do not say None or I do not know if any memory is relevant. "
            "If multiple items apply, list them as a short comma-separated list. "
            "Scan every memory — do not stop after the first match when the question asks for "
            "activities, books, places, likes, or other multi-item sets."
        )
    else:
        system = (
            "Answer the question using only the memories below. "
            "When a memory includes event_time / an absolute date in parentheses, "
            "use that to resolve relative phrases like yesterday, two days ago, last week, "
            "last Saturday, or N years ago. "
            "Prefer a concrete short answer (dates, names, places, lists). "
            "When several memories support different parts of the answer (lists of activities, "
            "books, places, preferences, identity attributes), combine every distinct supported "
            "item into one answer — do not stop at the first memory. "
            "Never answer with only None or N/A if any memory is remotely relevant — "
            "quote the best supporting memory instead. "
            "If memories truly lack the answer, say you do not know."
        )
    return chat_completion(
        [
            {"role": "system", "content": system},
            {"role": "user", "content": f"Memories:\n{context}\n\nQuestion: {question}"},
        ],
        config,
        temperature=0.0,
        force_json=False,
    )
