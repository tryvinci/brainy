from __future__ import annotations

import json
import pathlib
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlparse

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1]))

from brainy_sdk import BrainyClient, BrainyError  # noqa: E402


class BrainyClientTests(unittest.TestCase):
    def test_ingest_search_recall_and_error(self) -> None:
        recorded: list[tuple[str, str, dict, str]] = []

        class Handler(BaseHTTPRequestHandler):
            def _handle(self, method: str) -> None:
                parsed = urlparse(self.path)
                length = int(self.headers.get("Content-Length") or 0)
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                recorded.append((method, parsed.path, parse_qs(parsed.query), self.headers.get("Authorization") or ""))
                if parsed.path == "/memories/missing/suppress":
                    self.send_response(404)
                    self.send_header("Content-Type", "application/json")
                    self.end_headers()
                    self.wfile.write(json.dumps({"error": {"code": "not_found", "message": "gone"}}).encode())
                    return
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"ok": True, "echo": body}).encode())

            def do_GET(self) -> None:  # noqa: N802
                self._handle("GET")

            def do_POST(self) -> None:  # noqa: N802
                self._handle("POST")

            def log_message(self, *args: object) -> None:
                return

        server = HTTPServer(("127.0.0.1", 0), Handler)
        t = threading.Thread(target=server.serve_forever, daemon=True)
        t.start()
        try:
            host, port = server.server_address
            client = BrainyClient(f"http://{host}:{port}", api_key="bk_live_abc", tenant_id="acme")
            res = client.ingest(subject_id="u1", messages=[{"role": "user", "content": "Hello"}])
            self.assertTrue(res["ok"])
            self.assertEqual(res["echo"]["tenant_id"], "acme")

            client.search(subject_id="u1", query="tone", limit=50, include_historical=True)
            self.assertEqual(recorded[-1][1], "/memories/search")
            self.assertEqual(recorded[-1][2]["limit"], ["50"])
            self.assertEqual(recorded[-1][2]["include_historical"], ["true"])
            self.assertEqual(recorded[-1][3], "Bearer bk_live_abc")

            rec = client.recall(subject_id="u1", query="tone", mode="answer", synthesis="llm", expand_session_window=True)
            self.assertEqual(rec["echo"]["synthesis"], "llm")
            self.assertTrue(rec["echo"]["expand_session_window"])

            with self.assertRaises(BrainyError) as ctx:
                client.suppress("missing", subject_id="u1")
            self.assertEqual(ctx.exception.status_code, 404)
            self.assertEqual(ctx.exception.code, "not_found")
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    unittest.main()
