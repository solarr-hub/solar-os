"""SolarOS AI Indexer HTTP API Server (standard library WSGI/HTTP ready with zero mandatory binary deps)."""

from __future__ import annotations

import argparse
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any

from engine import SolarAIEngine


def make_handler(engine: SolarAIEngine):
    class Handler(BaseHTTPRequestHandler):
        def _send(self, code: int, payload: Any) -> None:
            raw = json.dumps(payload).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _read_json(self) -> dict[str, Any]:
            length = int(self.headers.get("Content-Length", "0"))
            if length <= 0:
                return {}
            return json.loads(self.rfile.read(length).decode("utf-8"))

        def do_GET(self) -> None:
            if self.path == "/health":
                self._send(200, {"status": "ok", "service": "solar-ai-indexer"})
            elif self.path == "/api/v1/ai/status":
                self._send(200, engine.status_summary())
            elif self.path == "/api/v1/ai/duplicates":
                self._send(200, {"duplicates": engine.find_duplicates()})
            else:
                self._send(404, {"error": "not found"})

        def do_POST(self) -> None:
            body = self._read_json()
            if self.path == "/api/v1/ai/shares":
                engine.configure_share(body["share_id"], body["root_path"], body.get("enabled", True))
                self._send(200, {"ok": True})
            elif self.path == "/api/v1/ai/scan":
                n = engine.scan_share(body["share_id"], force=False)
                self._send(200, {"queued": n})
            elif self.path == "/api/v1/ai/force-reindex":
                n = engine.force_reindex(body["share_id"])
                self._send(200, {"queued": n, "forced": True})
            elif self.path == "/api/v1/ai/retry-failed":
                n = engine.retry_failed()
                self._send(200, {"requeued": n})
            elif self.path == "/api/v1/ai/search":
                hits = engine.hybrid_search(body.get("query", ""), limit=int(body.get("limit", 20)))
                self._send(200, {"results": [h.__dict__ for h in hits]})
            elif self.path == "/api/v1/ai/hive/claim":
                batch = engine.claim_hive_batch(body.get("worker_id", "hive"), int(body.get("limit", 16)))
                self._send(200, {"jobs": batch})
            elif self.path == "/api/v1/ai/hive/submit":
                engine.submit_result(
                    int(body["file_id"]),
                    body.get("extracted_text", ""),
                    body.get("embedding", []),
                    sha256=body.get("sha256", ""),
                    phash=body.get("phash", ""),
                    error=body.get("error"),
                )
                self._send(200, {"ok": True})
            else:
                self._send(404, {"error": "not found"})

    return Handler


def main() -> None:
    parser = argparse.ArgumentParser(description="SolarOS Local AI NAS Indexer")
    parser.add_argument("--listen", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=7075)
    parser.add_argument("--db", default="/var/lib/solaros/solar-ai.db")
    args = parser.parse_args()

    engine = SolarAIEngine(args.db)
    srv = ThreadingHTTPServer((args.listen, args.port), make_handler(engine))
    print(f"SolarOS AI Indexer listening on http://{args.listen}:{args.port}")
    srv.serve_forever()


if __name__ == "__main__":
    main()
