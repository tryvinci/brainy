# Brainy TypeScript SDK (`@brainy-memory/sdk`)

Zero-dependency ESM + TypeScript client for [Brainy](../../README.md) (Node 18+ and browsers).

## Quick Start

```ts
import { BrainyClient } from "@brainy-memory/sdk";

const client = new BrainyClient({
  baseUrl: "http://127.0.0.1:8080",
  tenantId: "acme",
  apiKey: "bk_live_...",
});

await client.ingest({
  subjectId: "user-1",
  messages: [{ role: "user", content: "Never use exclamation marks in brand copy." }],
});

const hits = await client.search({ subjectId: "user-1", query: "brand voice rules", limit: 20 });
const ans = await client.recall({
  subjectId: "user-1",
  query: "What are our brand voice rules?",
  mode: "answer",
  synthesis: "auto",
});
```
