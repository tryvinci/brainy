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

export declare class BrainyError extends Error {
  readonly statusCode: number;
  readonly code: string;
  readonly body: unknown;
  constructor(statusCode: number, code: string, message: string, body?: unknown);
}

export declare class BrainyClient {
  constructor(opts?: BrainyClientOptions);
  healthz(): Promise<boolean>;
  ingest<T = Record<string, unknown>>(params: IngestParams): Promise<T>;
  search<T = Record<string, unknown>>(params: SearchParams): Promise<T>;
  recall<T = Record<string, unknown>>(params: RecallParams): Promise<T>;
  correct<T = Record<string, unknown>>(params: MutationParams): Promise<T>;
  suppress<T = Record<string, unknown>>(params: MutationParams): Promise<T>;
  supersede<T = Record<string, unknown>>(params: MutationParams): Promise<T>;
}
