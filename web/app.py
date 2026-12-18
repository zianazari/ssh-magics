"""A tiny HTTP server (standard library only) used as a demo service."""

import json
import os
import socket
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ.get("PORT", "3000"))
NAME = os.environ.get("SERVICE_NAME", "dev-app")
MESSAGE = os.environ.get("MESSAGE", "Hello from my local dev service!")


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/health":
            self._send(200, {"status": "ok"})
            return
        self._send(200, {
            "service": NAME,
            "message": MESSAGE,
            "container": socket.gethostname(),
            "path": self.path,
            "client": self.client_address[0],
            "time": datetime.now(timezone.utc).isoformat(),
        })

    def _send(self, status, body):
        data = json.dumps(body, indent=2).encode() + b"\n"
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    print(f"{NAME} listening on 0.0.0.0:{PORT}")
    ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
