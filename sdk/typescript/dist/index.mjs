export class BrainyError extends Error {
  constructor(statusCode, code, message, body) {
    super(`Brainy HTTP ${statusCode} (${code}): ${message}`);
    this.name = "BrainyError";
    this.statusCode = statusCode;
    this.code = code;
    this.body = body;
  }
}

export class BrainyClient {
  constructor(opts = {}) {
    this.baseUrl = (opts.baseUrl ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
    this.apiKey = opts.apiKey?.trim() || undefined;
    this.defaultTenantId = opts.tenantId?.trim() || undefined;
    this.timeoutMs = opts.timeoutMs ?? 30_000;
    this.fetchImpl = opts.fetchImpl ?? globalThis.fetch;
  }

  resolveTenant(tenantId) {
    const t = (tenantId ?? this.defaultTenantId ?? "").trim();
    if (!t) {
      throw new Error("tenantId is required (pass tenantId or configure default on BrainyClient)");
    }
    return t;
  }

  async request(method, path, opts = {}) {
    const url = new URL(this.baseUrl + path);
    if (opts.query) {
      for (const [k, v] of Object.entries(opts.query)) {
        if (v !== undefined && v !== "") {
          url.searchParams.set(k, String(v));
        }
      }
    }
    const headers = { Accept: "application/json" };
    let body;
    if (opts.body !== undefined) {
      headers["Content-Type"] = "application/json";
      body = JSON.stringify(opts.body);
    }
    if (this.apiKey) {
      headers.Authorization = `Bearer ${this.apiKey}`;
    }

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.timeoutMs);
    try {
      const resp = await this.fetchImpl(url.toString(), {
        method,
        headers,
        body,
        signal: controller.signal,
      });
      const text = await resp.text();
      let parsed = text;
      if (text) {
        try {
          parsed = JSON.parse(text);
        } catch {
          parsed = { text };
        }
      } else {
        parsed = {};
      }
      if (!resp.ok) {
        const errObj = parsed && typeof parsed === "object" && "error" in parsed ? parsed.error : undefined;
        throw new BrainyError(
          resp.status,
          errObj?.code ?? "http_error",
          errObj?.message ?? text,
          parsed,
        );
      }
      return parsed;
    } finally {
      clearTimeout(timer);
    }
  }

  async healthz() {
    const res = await this.request("GET", "/healthz");
    return res.text === "ok" || Boolean(res);
  }

  async ingest(params) {
    const payload = {
      tenant_id: this.resolveTenant(params.tenantId),
      subject_id: params.subjectId,
      source_type: params.sourceType ?? "conversation",
      messages: params.messages,
    };
    if (params.vertical) payload.vertical = params.vertical;
    if (params.label) payload.label = params.label;
    if (params.scope) payload.scope = params.scope;
    if (params.metadata) payload.metadata = params.metadata;
    if (params.idempotencyKey) payload.idempotency_key = params.idempotencyKey;
    return this.request("POST", params.async ? "/ingest/async" : "/ingest", { body: payload });
  }

  async search(params) {
    return this.request("GET", "/memories/search", {
      query: {
        tenant_id: this.resolveTenant(params.tenantId),
        subject_id: params.subjectId,
        q: params.query,
        vertical: params.vertical,
        scope: params.scope,
        limit: params.limit,
        include_historical: params.includeHistorical ? "true" : undefined,
        mode: params.mode,
      },
    });
  }

  async recall(params) {
    const payload = {
      tenant_id: this.resolveTenant(params.tenantId),
      subject_id: params.subjectId,
      q: params.query,
      mode: params.mode ?? "answer",
    };
    if (params.synthesis) payload.synthesis = params.synthesis;
    if (params.vertical) payload.vertical = params.vertical;
    if (params.topK !== undefined) payload.top_k = params.topK;
    if (params.budgetTokens !== undefined) payload.budget_tokens = params.budgetTokens;
    if (params.includeHistorical) payload.include_historical = true;
    if (params.view) payload.view = params.view;
    if (params.asOf) payload.as_of = params.asOf;
    if (params.expandSessionWindow) payload.expand_session_window = true;
    return this.request("POST", "/recall", { body: payload });
  }

  async correct(params) {
    return this.request("POST", `/memories/${encodeURIComponent(params.memoryId)}/correct`, {
      query: { tenant_id: this.resolveTenant(params.tenantId), subject_id: params.subjectId },
      body: {
        content: params.content,
        ...(params.sourceText !== undefined ? { source_text: params.sourceText } : {}),
        ...(params.reason !== undefined ? { reason: params.reason } : {}),
      },
    });
  }

  async suppress(params) {
    return this.request("POST", `/memories/${encodeURIComponent(params.memoryId)}/suppress`, {
      query: { tenant_id: this.resolveTenant(params.tenantId), subject_id: params.subjectId },
    });
  }

  async supersede(params) {
    return this.request("POST", `/memories/${encodeURIComponent(params.memoryId)}/supersede`, {
      query: { tenant_id: this.resolveTenant(params.tenantId), subject_id: params.subjectId },
      body: {
        content: params.content,
        ...(params.sourceText !== undefined ? { source_text: params.sourceText } : {}),
      },
    });
  }
}
