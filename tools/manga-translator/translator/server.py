"""HTTP 服务：把翻译能力挂到 Mek-Station 内网。

  GET  /healthz           → {"ok":true,"model":...,"mode":...}
  POST /translate         → {"text":"..."}  ⇒ {"text":"...","stats":{...}}
  POST /translate/batch   → {"items":["...","..."]} ⇒ {"items":[...]}

鉴权：设 MEK_ARMOR_TOKEN 后，请求需带 X-Auth-Token 或 Bearer。
"""
from __future__ import annotations

import json
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from . import __version__
from .config import Config
from .pipeline import Translator, make_client

MAX_BODY = 8 * 1024 * 1024


class Handler(BaseHTTPRequestHandler):
    server_version = "mek-armor-xtrans/" + __version__
    protocol_version = "HTTP/1.1"

    # 由 serve() 注入
    cfg: Config = None          # type: ignore
    client = None
    token: str = ""
    log = staticmethod(lambda s: None)   # type: ignore

    # ── 工具 ──
    def _send(self, code: int, obj) -> None:
        body = json.dumps(obj, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _auth(self) -> bool:
        if not self.token:
            return True
        got = self.headers.get("X-Auth-Token", "")
        if not got:
            auth = self.headers.get("Authorization", "")
            got = auth[7:] if auth.lower().startswith("bearer ") else ""
        return got == self.token

    def _body(self) -> dict:
        n = int(self.headers.get("Content-Length") or 0)
        if n <= 0 or n > MAX_BODY:
            return {}
        raw = self.rfile.read(n)
        try:
            return json.loads(raw.decode("utf-8"))
        except Exception:
            return {}

    def log_message(self, fmt, *args):   # 安静一点
        if self.log:
            self.log("%s - %s" % (self.address_string(), fmt % args))

    # ── 路由 ──
    def do_GET(self):
        if self.path.split("?")[0] in ("/healthz", "/health"):
            return self._send(200, {
                "ok": True,
                "version": __version__,
                "model": self.cfg.model,
                "mode": self.cfg.mode,
                "target": self.cfg.target_lang,
                "auth": bool(self.token),
            })
        self._send(404, {"error": "not found"})

    def do_POST(self):
        path = self.path.split("?")[0]
        if not self._auth():
            return self._send(401, {"error": "bad token"})
        if path not in ("/translate", "/translate/batch"):
            return self._send(404, {"error": "not found"})

        payload = self._body()
        tr = Translator(self.cfg, self.client, logger=self.log)
        try:
            if path == "/translate/batch":
                items = payload.get("items") or []
                if not isinstance(items, list):
                    return self._send(400, {"error": "items must be a list"})
                outs = [tr.translate(str(it)) for it in items]
                return self._send(200, {"items": outs, "stats": tr.stats.to_dict()})

            text = payload.get("text")
            if not isinstance(text, str) or not text.strip():
                return self._send(400, {"error": "text required"})
            out = tr.translate(text)
            return self._send(200, {"text": out, "stats": tr.stats.to_dict()})
        except Exception as e:
            return self._send(500, {"error": type(e).__name__, "detail": str(e)[:500]})
        finally:
            tr.close()


def serve(cfg: Config, host: str = "0.0.0.0", port: int = 8080, verbose: bool = False) -> int:
    client = make_client(cfg)
    Handler.cfg = cfg
    Handler.client = client
    Handler.token = os.environ.get("MEK_ARMOR_TOKEN", "").strip()
    Handler.log = (lambda s: print(s, file=sys.stderr, flush=True)) if verbose else staticmethod(lambda s: None)

    httpd = ThreadingHTTPServer((host, port), Handler)
    print(f"[serve] mek-armor-xtrans {__version__} on http://{host}:{port} "
          f"model={cfg.model} base={cfg.base_url} auth={'on' if Handler.token else 'off'}",
          file=sys.stderr, flush=True)
    try:
        httpd.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        httpd.server_close()
    return 0


if __name__ == "__main__":
    import argparse
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="0.0.0.0")
    ap.add_argument("--port", type=int, default=8080)
    ap.add_argument("-v", "--verbose", action="store_true")
    ns = ap.parse_args()
    raise SystemExit(serve(Config.from_env(), ns.host, ns.port, ns.verbose))
