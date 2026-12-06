"""Zero-dependency HTTP client for the Brainy memory API."""
from __future__ import annotations

import json
import urllib.error
import urllib.parse
import urllib.request
from typing import Any


class BrainyError(RuntimeError):
    """Raised when the Brainy HTTP API returns a non-2xx response."""

    def __init__(self, status_code: int, code: str, message: str, body: Any = None) -> None:
        super().__init__(f"Brainy HTTP {status_code} ({code}): {message}")
        self.status_code = status_code
        self.code = code
        self.message = message
        self.body = body


class BrainyClient:
    """Typed stdlib-only client for Brainy's HTTP API."""

    def __init__(
        self,
        base_url: str = "http://127.0.0.1:8080",
        *,
        api_key: str | None = None,
        tenant_id: str | None = None,
        timeout: float = 30.0,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.api_key = (api_key or "").strip() or None
        self.default_tenant_id = (tenant_id or "").strip() or None
        self.timeout = float(timeout)

    def _tenant(self, tenant_id: str | None) -> str:
        t = (tenant_id or self.default_tenant_id or "").strip()
        if not t:
            raise ValueError("tenant_id is required (pass tenant_id or set default on BrainyClient)")
        return t

    def _request(
        self,
        method: str,
        path: str,
        *,
        query: dict[str, Any] | None = None,
        payload: dict[str, Any] | None = None,
        timeout: float | None = None,
        api_key: str | None = None,
    ) -> Any:
        url = self.base_url + path
        if query:
            cleaned = {k: str(v) for k, v in query.items() if v is not None and str(v) != ""}
            if cleaned:
                url += "?" + urllib.parse.urlencode(cleaned)
        data = None
        headers = {"Accept": "application/json"}
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        token = (api_key if api_key is not None else self.api_key) or ""
        if token:
            headers["Authorization"] = f"Bearer {token}"

        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=timeout or self.timeout) as resp:
                raw = resp.read().decode("utf-8")
                if not raw:
                    return {}
                try:
                    return json.loads(raw)
                except json.JSONDecodeError:
                    return {"text": raw}
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", errors="replace")
            code = "http_error"
            msg = raw
            parsed: Any = raw
            try:
                parsed = json.loads(raw)
                err = parsed.get("error") if isinstance(parsed, dict) else None
                if isinstance(err, dict):
                    code = str(err.get("code") or code)
                    msg = str(err.get("message") or msg)
            except json.JSONDecodeError:
                pass
            raise BrainyError(exc.code, code, msg, parsed) from exc

    def healthz(self) -> bool:
        out = self._request("GET", "/healthz")
        return out == {"text": "ok"} or bool(out)

    def runtime(self) -> dict[str, Any]:
        return self._request("GET", "/runtime")

    def ingest(
        self,
        *,
        subject_id: str,
        messages: list[dict[str, Any]],
        tenant_id: str | None = None,
        source_type: str = "conversation",
        vertical: str | None = None,
        label: str | None = None,
        scope: str | None = None,
        metadata: dict[str, Any] | None = None,
        idempotency_key: str | None = None,
        async_mode: bool = False,
    ) -> dict[str, Any]:
        payload: dict[str, Any] = {
            "tenant_id": self._tenant(tenant_id),
            "subject_id": subject_id,
            "source_type": source_type,
            "messages": messages,
        }
        if vertical:
            payload["vertical"] = vertical
        if label:
            payload["label"] = label
        if scope:
            payload["scope"] = scope
        if metadata:
            payload["metadata"] = metadata
        if idempotency_key:
            payload["idempotency_key"] = idempotency_key
        path = "/ingest/async" if async_mode else "/ingest"
        return self._request("POST", path, payload=payload)

    def ingest_async(self, **kwargs: Any) -> dict[str, Any]:
        kwargs["async_mode"] = True
        return self.ingest(**kwargs)

    def search(
        self,
        *,
        subject_id: str,
        query: str,
        tenant_id: str | None = None,
        vertical: str | None = None,
        scope: str | None = None,
        limit: int | None = None,
        include_historical: bool = False,
        mode: str | None = None,
    ) -> dict[str, Any]:
        """Search memories. ``mode`` is ``"hybrid"`` or ``"legacy"``; omit it
        to use the server default."""
        q: dict[str, Any] = {
            "tenant_id": self._tenant(tenant_id),
            "subject_id": subject_id,
            "q": query,
            "vertical": vertical,
            "scope": scope,
            "limit": limit,
            "mode": mode,
        }
        if include_historical:
            q["include_historical"] = "true"
        return self._request("GET", "/memories/search", query=q)

    def recall(
        self,
        *,
        subject_id: str,
        query: str,
        tenant_id: str | None = None,
        mode: str = "answer",
        synthesis: str | None = None,
        vertical: str | None = None,
        top_k: int | None = None,
        budget_tokens: int | None = None,
        include_historical: bool = False,
        view: str | None = None,
        as_of: str | None = None,
        expand_session_window: bool = False,
    ) -> dict[str, Any]:
        payload: dict[str, Any] = {
            "tenant_id": self._tenant(tenant_id),
            "subject_id": subject_id,
            "q": query,
            "mode": mode,
        }
        if synthesis:
            payload["synthesis"] = synthesis
        if vertical:
            payload["vertical"] = vertical
        if top_k is not None:
            payload["top_k"] = int(top_k)
        if budget_tokens is not None:
            payload["budget_tokens"] = int(budget_tokens)
        if include_historical:
            payload["include_historical"] = True
        if view:
            payload["view"] = view
        if as_of:
            payload["as_of"] = as_of
        if expand_session_window:
            payload["expand_session_window"] = True
        return self._request("POST", "/recall", payload=payload)

    def correct(
        self,
        memory_id: str,
        *,
        subject_id: str,
        content: str,
        tenant_id: str | None = None,
        source_text: str | None = None,
        reason: str | None = None,
    ) -> dict[str, Any]:
        payload: dict[str, Any] = {"content": content}
        if source_text is not None:
            payload["source_text"] = source_text
        if reason is not None:
            payload["reason"] = reason
        return self._request(
            "POST",
            f"/memories/{urllib.parse.quote(memory_id, safe='')}/correct",
            query={"tenant_id": self._tenant(tenant_id), "subject_id": subject_id},
            payload=payload,
        )

    def suppress(
        self,
        memory_id: str,
        *,
        subject_id: str,
        tenant_id: str | None = None,
    ) -> dict[str, Any]:
        return self._request(
            "POST",
            f"/memories/{urllib.parse.quote(memory_id, safe='')}/suppress",
            query={"tenant_id": self._tenant(tenant_id), "subject_id": subject_id},
        )

    def supersede(
        self,
        memory_id: str,
        *,
        subject_id: str,
        content: str,
        tenant_id: str | None = None,
        source_text: str | None = None,
    ) -> dict[str, Any]:
        payload: dict[str, Any] = {"content": content}
        if source_text is not None:
            payload["source_text"] = source_text
        return self._request(
            "POST",
            f"/memories/{urllib.parse.quote(memory_id, safe='')}/supersede",
            query={"tenant_id": self._tenant(tenant_id), "subject_id": subject_id},
            payload=payload,
        )

    def job_status(self, *, subject_id: str, tenant_id: str | None = None) -> dict[str, Any]:
        return self._request(
            "GET",
            "/jobs/status",
            query={"tenant_id": self._tenant(tenant_id), "subject_id": subject_id},
        )

    def job(self, job_id: str) -> dict[str, Any]:
        return self._request("GET", f"/jobs/{urllib.parse.quote(job_id, safe='')}")
