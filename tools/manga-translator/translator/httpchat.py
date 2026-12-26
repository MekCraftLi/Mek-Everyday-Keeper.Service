"""OpenAI 兼容 chat/completions 客户端（纯标准库）。

默认指向 OpenCode Go：
    POST https://opencode.ai/zen/go/v1/chat/completions
    Authorization: Bearer $OPENCODE_API_KEY
    {"model":"deepseek-v4.1-flash","messages":[...]}

要点：
  * 429 / 5xx / 连接错误 → 指数退避重试；4xx（除 429）直接抛出，别浪费额度
  * 兼容 responses / messages 等不同返回壳子的解析
  * 内置令牌桶限速，避免并发把站点打成 429 墙
"""
from __future__ import annotations

import json
import random
import threading
import time
import urllib.error
import urllib.request
from typing import Optional

RETRY_STATUS = {408, 409, 425, 429, 500, 502, 503, 504, 520, 522, 529}


class ApiError(RuntimeError):
    def __init__(self, status: int, body: str, url: str = ""):
        self.status = status
        self.body = (body or "")[:2000]
        self.url = url
        super().__init__(f"HTTP {status} @ {url}: {self.body[:300]}")


class RateLimiter:
    """简单令牌桶：rps 个请求/秒，burst 允许瞬时突发。"""

    def __init__(self, rps: float = 4.0, burst: int = 4):
        self.rps = max(0.1, float(rps))
        self.capacity = max(1, int(burst))
        self._tokens = float(self.capacity)
        self._last = time.monotonic()
        self._lock = threading.Lock()

    def acquire(self) -> None:
        while True:
            with self._lock:
                now = time.monotonic()
                self._tokens = min(self.capacity, self._tokens + (now - self._last) * self.rps)
                self._last = now
                if self._tokens >= 1.0:
                    self._tokens -= 1.0
                    return
                need = (1.0 - self._tokens) / self.rps
            time.sleep(min(need, 2.0))


def _content_of(obj) -> Optional[str]:
    """从各种返回壳子里抠出文本。"""
    if isinstance(obj, str):
        return obj
    if not isinstance(obj, dict):
        return None

    # OpenAI 标准
    choices = obj.get("choices")
    if isinstance(choices, list) and choices:
        c0 = choices[0] or {}
        msg = c0.get("message") or c0.get("delta") or {}
        content = msg.get("content") if isinstance(msg, dict) else None
        if isinstance(content, str):
            return content
        if isinstance(content, list):   # 多段 content parts
            buf = []
            for part in content:
                if isinstance(part, dict):
                    buf.append(part.get("text") or part.get("content") or "")
                elif isinstance(part, str):
                    buf.append(part)
            if any(buf):
                return "".join(buf)
        if isinstance(c0.get("text"), str):
            return c0["text"]

    # Anthropic messages 壳
    content = obj.get("content")
    if isinstance(content, list):
        buf = [p.get("text", "") for p in content if isinstance(p, dict)]
        if any(buf):
            return "".join(buf)
    if isinstance(content, str):
        return content

    # responses 壳
    if isinstance(obj.get("output_text"), str):
        return obj["output_text"]
    out = obj.get("output")
    if isinstance(out, list):
        buf = []
        for item in out:
            for part in (item.get("content") or []) if isinstance(item, dict) else []:
                if isinstance(part, dict) and isinstance(part.get("text"), str):
                    buf.append(part["text"])
        if buf:
            return "".join(buf)

    for k in ("text", "result", "response", "message"):
        if isinstance(obj.get(k), str):
            return obj[k]
    return None


class ChatClient:
    def __init__(
        self,
        base_url: str,
        api_key: str = "",
        model: str = "",
        *,
        timeout: int = 180,
        max_retries: int = 4,
        temperature: float = 0.3,
        max_tokens: int = 4096,
        extra_headers: Optional[dict] = None,
        rps: float = 4.0,
        label: str = "chat",
    ):
        self.base_url = (base_url or "").rstrip("/")
        self.api_key = api_key
        self.model = model
        self.timeout = timeout
        self.max_retries = max_retries
        self.temperature = temperature
        self.max_tokens = max_tokens
        self.extra_headers = dict(extra_headers or {})
        self.limiter = RateLimiter(rps)
        self.label = label
        self.calls = 0

    # ---- 地址 ----
    @property
    def endpoint(self) -> str:
        b = self.base_url
        if b.endswith("/chat/completions"):
            return b
        if b.endswith("/v1"):
            return b + "/chat/completions"
        return b + "/v1/chat/completions"

    def _headers(self) -> dict:
        h = {
            "Content-Type": "application/json",
            "Accept": "application/json",
            "User-Agent": "mek-armor-xtrans/0.2 (+stdlib)",
        }
        if self.api_key:
            h["Authorization"] = "Bearer " + self.api_key
        h.update(self.extra_headers)
        return h

    def _payload(self, system: str, user: str, temperature, max_tokens) -> bytes:
        # 触发"深度思考"的模型把思维链塞进译文会很脏，这里一律关掉
        body = {
            "model": self.model,
            "messages": [
                {"role": "system", "content": system},
                {"role": "user", "content": user},
            ],
            "temperature": self.temperature if temperature is None else temperature,
            "max_tokens": self.max_tokens if max_tokens is None else max_tokens,
            "stream": False,
            "reasoning_effort": "minimal",
        }
        return json.dumps(body, ensure_ascii=False).encode("utf-8")

    def complete(self, system: str, user: str, *, temperature=None, max_tokens=None) -> str:
        data = self._payload(system, user, temperature, max_tokens)
        last: Optional[Exception] = None

        for attempt in range(self.max_retries + 1):
            self.limiter.acquire()
            self.calls += 1
            req = urllib.request.Request(
                self.endpoint, data=data, headers=self._headers(), method="POST"
            )
            try:
                with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                    raw = resp.read().decode("utf-8", "replace")
                    allowance = resp.headers.get("opencode.allowance")
                text = self._parse(raw)
                if allowance:
                    self.label = f"chat[{allowance}]"
                return text
            except urllib.error.HTTPError as e:
                body = ""
                try:
                    body = e.read().decode("utf-8", "replace")
                except Exception:
                    pass
                last = ApiError(e.code, body, self.endpoint)
                if e.code not in RETRY_STATUS:
                    raise last
            except (urllib.error.URLError, TimeoutError, OSError) as e:
                last = ApiError(0, str(e), self.endpoint)

            if attempt < self.max_retries:
                time.sleep(min(30.0, 1.6 ** attempt) * (0.7 + random.random() * 0.6))

        raise last or ApiError(0, "unknown failure", self.endpoint)

    @staticmethod
    def _parse(raw: str) -> str:
        try:
            obj = json.loads(raw)
        except Exception:
            return raw.strip()
        if isinstance(obj, dict) and obj.get("error"):
            err = obj["error"]
            msg = err.get("message") if isinstance(err, dict) else str(err)
            raise ApiError(200, f"provider error: {msg}")
        text = _content_of(obj)
        return (text or "").strip()


class DryRunClient:
    """--dry-run 用：把将要发送的请求打印出来，不发网络。"""

    def __init__(self, sink=None, limit: int = 2):
        self.sink = sink or (lambda s: print(s))
        self.limit = limit
        self.calls = 0

    def complete(self, system: str, user: str, **kw) -> str:
        self.calls += 1
        if self.calls <= self.limit:
            self.sink(
                "─" * 70
                + f"\n[DRY-RUN request #{self.calls}]\n"
                + "SYSTEM:\n" + system
                + "\n\nUSER:\n" + user
                + "\n" + "─" * 70
            )
        return "【DRY-RUN】"
