export interface BrainyClientOptions {
  baseUrl?: string;
  apiKey?: string;
  tenantId?: string;
  timeoutMs?: number;
  fetchImpl?: typeof fetch;
}

export interface IngestMessage {
  role: "user" | "assistant" | "system" | string;
  content: string;
  image_urls?: string[];
}

export interface IngestParams {
  subjectId: string;
  messages: IngestMessage[];
  tenantId?: string;
  sourceType?: string;
  vertical?: string;
  label?: string;
  scope?: string;
  metadata?: Record<string, unknown>;
  idempotencyKey?: string;
  async?: boolean;
}

export interface SearchParams {
  subjectId: string;
  query: string;
  tenantId?: string;
  vertical?: string;
  scope?: string;
  limit?: number;
  includeHistorical?: boolean;
  /** "hybrid" = dense + BM25 rank fusion. Omit to use the server default. */
  mode?: "hybrid" | "legacy";
}

export interface RecallParams {
  subjectId: string;
  query: string;
  tenantId?: string;
  mode?: "context" | "enumerate" | "answer";
  /** "reader" = hybrid retrieval plus one grounded model call. Omit to use the server default. */
  synthesis?: "auto" | "structured" | "llm" | "reader";
  vertical?: string;
  topK?: number;
  budgetTokens?: number;
  includeHistorical?: boolean;
  view?: "current" | "historical" | "all";
  asOf?: string;
  expandSessionWindow?: boolean;
}

export interface MutationParams {
  memoryId: string;
  subjectId: string;
  tenantId?: string;
  content?: string;
  sourceText?: string;
  reason?: string;
}

export class BrainyError extends Error {
  readonly statusCode: number;
  readonly code: string;
  readonly body: unknown;

  constructor(statusCode: number, code: string, message: string, body?: unknown) {
    super(`Brainy HTTP ${statusCode} (${code}): ${message}`);
    this.name = "BrainyError";
    this.statusCode = statusCode;
    this.code = code;
    this.body = body;
  }
}

export class BrainyClient {
  private readonly baseUrl: string;
  private readonly apiKey?: string;
  private readonly defaultTenantId?: string;
  private readonly timeoutMs: number;
  private readonly fetchImpl: typeof fetch;

  constructor(opts: BrainyClientOptions = {}) {
    this.baseUrl = (opts.baseUrl ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
    this.apiKey = opts.apiKey?.trim() || undefined;
    this.defaultTenantId = opts.tenantId?.trim() || undefined;
    this.timeoutMs = opts.timeoutMs ?? 30_000;
    this.fetchImpl = opts.fetchImpl ?? globalThis.fetch;
  }

  private resolveTenant(tenantId?: string): string {
    const t = (tenantId ?? this.defaultTenantId ?? "").trim();
    if (!t) {
      throw new Error("tenantId is required (pass tenantId or configure default on BrainyClient)");
    }
    return t;
  }

  private async request<T = Record<string, unknown>>(
    method: string,
    path: string,
    opts: { query?: Record<string, string | number | boolean | undefined>; body?: unknown } = {},
  ): Promise<T> {
    const url = new URL(this.baseUrl + path);
    if (opts.query) {
      for (const [k, v] of Object.entries(opts.query)) {
        if (v !== undefined && v !== "") {
          url.searchParams.set(k, String(v));
        }
      }
    }
    const headers: Record<string, string> = { Accept: "application/json" };
    let body: string | undefined;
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
      let parsed: unknown = text;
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
        const errObj =
          parsed && typeof parsed === "object" && "error" in parsed
            ? (parsed as { error?: { code?: string; message?: string } }).error
            : undefined;
        throw new BrainyError(
          resp.status,
          errObj?.code ?? "http_error",
          errObj?.message ?? text,
          parsed,
        );
      }
      return parsed as T;
    } finally {
      clearTimeout(timer);
    }
  }

  async healthz(): Promise<boolean> {
    const res = await this.request<{ text?: string }>("GET", "/healthz");
    return res.text === "ok" || Boolean(res);
  }

  async ingest<T = Record<string, unknown>>(params: IngestParams): Promise<T> {
    const payload: Record<string, unknown> = {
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
    return this.request<T>("POST", params.async ? "/ingest/async" : "/ingest", { body: payload });
  }

  async search<T = Record<string, unknown>>(params: SearchParams): Promise<T> {
    return this.request<T>("GET", "/memories/search", {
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

  async recall<T = Record<string, unknown>>(params: RecallParams): Promise<T> {
    const payload: Record<string, unknown> = {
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
    return this.request<T>("POST", "/recall", { body: payload });
  }

  async correct<T = Record<string, unknown>>(params: MutationParams): Promise<T> {
    return this.request<T>("POST", `/memories/${encodeURIComponent(params.memoryId)}/correct`, {
      query: { tenant_id: this.resolveTenant(params.tenantId), subject_id: params.subjectId },
      body: {
        content: params.content,
        ...(params.sourceText !== undefined ? { source_text: params.sourceText } : {}),
        ...(params.reason !== undefined ? { reason: params.reason } : {}),
      },
    });
  }

  async suppress<T = Record<string, unknown>>(params: MutationParams): Promise<T> {
    return this.request<T>("POST", `/memories/${encodeURIComponent(params.memoryId)}/suppress`, {
      query: { tenant_id: this.resolveTenant(params.tenantId), subject_id: params.subjectId },
    });
  }

  async supersede<T = Record<string, unknown>>(params: MutationParams): Promise<T> {
    return this.request<T>("POST", `/memories/${encodeURIComponent(params.memoryId)}/supersede`, {
      query: { tenant_id: this.resolveTenant(params.tenantId), subject_id: params.subjectId },
      body: {
        content: params.content,
        ...(params.sourceText !== undefined ? { source_text: params.sourceText } : {}),
      },
    });
  }
}
