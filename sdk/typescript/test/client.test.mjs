import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { BrainyClient, BrainyError } from "../dist/index.mjs";

test("BrainyClient ingest, search, recall, and error handling", async () => {
  const seen = [];
  const server = http.createServer(async (req, res) => {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const body = chunks.length ? JSON.parse(Buffer.concat(chunks).toString("utf8")) : {};
    seen.push({ method: req.method, url: req.url, auth: req.headers.authorization, body });
    if (req.url?.startsWith("/memories/missing/suppress")) {
      res.writeHead(404, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: { code: "not_found", message: "missing" } }));
      return;
    }
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ ok: true, echo: body }));
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  try {
    const client = new BrainyClient({
      baseUrl: `http://127.0.0.1:${port}`,
      apiKey: "bk_live_ts",
      tenantId: "acme",
    });

    const ing = await client.ingest({
      subjectId: "u1",
      messages: [{ role: "user", content: "Never use exclamation marks" }],
    });
    assert.equal(ing.ok, true);
    assert.equal(ing.echo.tenant_id, "acme");

    await client.search({ subjectId: "u1", query: "tone", limit: 100, includeHistorical: true });
    assert.match(seen.at(-1).url, /\/memories\/search\?.*limit=100/);
    assert.match(seen.at(-1).url, /include_historical=true/);
    assert.equal(seen.at(-1).auth, "Bearer bk_live_ts");

    const rec = await client.recall({
      subjectId: "u1",
      query: "tone",
      mode: "answer",
      synthesis: "llm",
      expandSessionWindow: true,
    });
    assert.equal(rec.echo.synthesis, "llm");
    assert.equal(rec.echo.expand_session_window, true);

    await assert.rejects(
      () => client.suppress({ memoryId: "missing", subjectId: "u1" }),
      (err) => err instanceof BrainyError && err.statusCode === 404 && err.code === "not_found",
    );
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }
});
