#!/usr/bin/env python3
"""Stateless on-demand translation of one ACG manga title.

Protocol
--------
stdin  : one JSON object, e.g. ``{"text": "<title>", "to": "zh"}`` (``to`` defaults to ``zh``)
stdout : one JSON line, e.g. ``{"ok": true, "title": "...", "translated": "...", "lookups": 2}``
         or ``{"ok": false, "error": "..."}`` (exit code 2)
stderr : human readable diagnostics only

``--serve`` mode keeps this process warm: the LLM keep-alive connection, wiki
thread pools, prompt profile and translator are built once, then one NDJSON
request is read per stdin line and exactly one NDJSON response line is written
per request. Nothing is cached across titles: every request translates fresh.

Environment
-----------
KEEPER_TRANSLATE_API_KEY    provider key (falls back to OPENCODE_GO_API_KEY)
KEEPER_TRANSLATE_BASE_URL   OpenAI compatible base URL (default https://opencode.ai/zen/go/v1)
KEEPER_TRANSLATE_MODEL      model id (default deepseek-v4.1-flash)
KEEPER_TRANSLATE_PROXY_URL  proxy for wiki lookups, empty disables (default http://127.0.0.1:17899)
KEEPER_TRANSLATE_PROFILE    profile.json path (default <script_dir>/profile.json)

The script keeps the bundled ``translator`` package untouched: it is the same
mek-armor-xtrans engine that was validated against the ACG title corpus, wired
here with a Wikipedia lookup searcher and an LLM based proper-noun extractor.

Nothing is persisted: no cache files, no database, no state file.
"""
from __future__ import annotations

import http.client
import json
import os
import random
import re
import secrets
import ssl
import sys
import threading
import time
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from translator import make_translator, prompts          # noqa: E402
from translator.config import Config                     # noqa: E402
from translator.httpchat import ChatClient, ApiError, RETRY_STATUS  # noqa: E402
from translator.lookup import HEADER, Hit, Resolver, host_of, sanitize  # noqa: E402
from translator.pipeline import Stats                    # noqa: E402

DEFAULT_BASE_URL = "https://opencode.ai/zen/go/v1"
DEFAULT_MODEL = "deepseek-v4.1-flash"
DEFAULT_PROXY_URL = "http://127.0.0.1:17899"

# Keep the whole run comfortably inside the Go side's process timeout.
LLM_TIMEOUT_SEC = 20
# Wiki lookup is a nice-to-have: a single MediaWiki round trip (~0.6s) is the
# realistic ceiling, and lookup must NEVER stall the translation itself.
WIKI_BUDGET_SEC = 1.4
WIKI_TIMEOUT_SEC = 1.2
MAX_QUERIES = 3
MAX_HITS = 3

USER_AGENT = "mek-everyday-keeper-manga-title/1.0 (+stdlib)"


def log(msg: str) -> None:
    print(f"[translate_title] {msg}", file=sys.stderr, flush=True)


# ───────────────────────── 输出清理（轻量，无正文过滤） ─────────────────────────

_FENCE_RE = re.compile(r"^\s*```[A-Za-z0-9_-]*\s*\n(.*?)\n?```\s*$", re.S)
_LABEL_RE = re.compile(
    r"^\s*(?:\*\*|__)?\s*(?:译文|翻译|标题|中文标题|译名|输出|结果|"
    r"Translation|Translated title|Title|Output)\s*(?:\*\*|__)?\s*[:：]\s*",
    re.I,
)
_QUOTE_PAIRS = (('"', '"'), ("'", "'"), ("“", "”"), ("「", "」"), ("『", "』"), ("《", "》"))


def strip_stray_wrapping(text: str, ctx=None) -> str:
    """Drop model chatter around the title (fences, labels, outer quotes).

    Deliberately lightweight: it never judges the language or content of the
    translation, only removes wrapping the pipeline asks the model not to add.
    """
    out = (text or "").strip()
    if not out:
        return out
    m = _FENCE_RE.match(out)
    if m:
        out = m.group(1).strip()
    for _ in range(2):
        stripped = _LABEL_RE.sub("", out, count=1)
        if stripped == out:
            break
        out = stripped.strip()
    for left, right in _QUOTE_PAIRS:
        if len(out) > 2 and out.startswith(left) and out.endswith(right):
            inner = out[1:-1]
            if left not in inner and right not in inner:
                out = inner.strip()
                break
    # Models love bolding the whole answer; unwrap it like a stray quote pair.
    for mark in ("**", "__"):
        if len(out) > 4 and out.startswith(mark) and out.endswith(mark) and mark not in out[2:-2]:
            out = out[2:-2].strip()
            break
    # A title is one line; keep the first non-empty line of any stray wrap.
    lines = [ln.strip() for ln in out.splitlines() if ln.strip()]
    return lines[0] if lines else ""


# ───────────────────────── 低延迟 LLM 客户端 ─────────────────────────

class FastChatClient(ChatClient):
    """ChatClient tuned for title translation latency.

    Two changes over ``translator.httpchat.ChatClient``:

    * ``reasoning_effort=none`` + ``thinking={"type": "disabled"}``.  The model
      used here (deepseek-v4.1-flash on OpenCode Go) ignores ``"minimal"``,
      spends 200+ thinking tokens and sometimes returns empty content; the
      explicit switch cuts an 8.8s call down to ~1.5s.
    * a single persistent HTTP/TLS connection (thread locked, transparently
      reconnected on stale keep-alive/EOF) so ``extract`` + ``translate`` and
      consecutive ``--serve`` requests reuse a warm socket instead of paying a
      fresh TCP/TLS handshake every time.
    """

    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self._conn = None
        self._conn_key = None
        self._conn_lock = threading.Lock()

    def _payload(self, system: str, user: str, temperature, max_tokens) -> bytes:
        body = {
            "model": self.model,
            "messages": [
                {"role": "system", "content": system},
                {"role": "user", "content": user},
            ],
            "temperature": self.temperature if temperature is None else temperature,
            "max_tokens": self.max_tokens if max_tokens is None else max_tokens,
            "stream": False,
            "reasoning_effort": "none",
            "thinking": {"type": "disabled"},
        }
        return json.dumps(body, ensure_ascii=False).encode("utf-8")

    def _endpoint_parts(self):
        parts = urllib.parse.urlsplit(self.endpoint)
        scheme = (parts.scheme or "https").lower()
        host = parts.hostname or ""
        port = parts.port or (443 if scheme == "https" else 80)
        path = parts.path or "/"
        if parts.query:
            path += "?" + parts.query
        return scheme, host, port, path

    def _connection(self):
        scheme, host, port, path = self._endpoint_parts()
        key = (scheme, host, port)
        if self._conn is not None and self._conn_key == key:
            return self._conn, path
        self._close_connection()
        if scheme == "http":
            # Plain HTTP is used by local mock servers in tests.
            conn = http.client.HTTPConnection(host, port, timeout=self.timeout)
        else:
            conn = http.client.HTTPSConnection(
                host, port, timeout=self.timeout, context=ssl.create_default_context()
            )
        self._conn = conn
        self._conn_key = key
        return conn, path

    def _close_connection(self) -> None:
        conn = self._conn
        self._conn = None
        self._conn_key = None
        if conn is not None:
            try:
                conn.close()
            except Exception:
                pass

    def complete(self, system: str, user: str, *, temperature=None, max_tokens=None) -> str:
        data = self._payload(system, user, temperature, max_tokens)
        headers = self._headers()
        last: Exception | None = None
        attempt = 0
        reconnect_retry_available = True

        while True:
            self.limiter.acquire()
            self.calls += 1
            try:
                with self._conn_lock:
                    conn, path = self._connection()
                    try:
                        conn.request("POST", path, body=data, headers=headers)
                        resp = conn.getresponse()
                        raw = resp.read().decode("utf-8", "replace")
                        status = resp.status
                        allowance = resp.getheader("opencode.allowance")
                    except Exception:
                        # A pooled keep-alive socket may already be half-closed by
                        # the server; drop it so the retry dials a fresh one.
                        self._close_connection()
                        raise
            except (http.client.HTTPException, OSError) as e:
                last = ApiError(0, f"{type(e).__name__}: {e}", self.endpoint)
                if reconnect_retry_available:
                    reconnect_retry_available = False
                    continue
            else:
                if allowance:
                    self.label = f"chat[{allowance}]"
                if status in RETRY_STATUS:
                    last = ApiError(status, raw, self.endpoint)
                elif status >= 400:
                    raise ApiError(status, raw, self.endpoint)
                else:
                    return self._parse(raw)

            if attempt >= self.max_retries:
                break
            attempt += 1
            time.sleep(min(30.0, 1.6 ** attempt) * (0.7 + random.random() * 0.6))

        raise last or ApiError(0, "unknown failure", self.endpoint)


# ───────────────────────── 维基百科检索 ─────────────────────────

WIKI_HOSTS = ("ja.wikipedia.org", "en.wikipedia.org", "zh.wikipedia.org")

_CJK_RE = re.compile(r"[\u3400-\u4dbf\u4e00-\u9fff\u3040-\u30ff]+")
_ASCII_RE = re.compile(r"[A-Za-z0-9]{3,}")


def _shares_token(query: str, candidate: str) -> bool:
    """Cheap relevance gate so a fuzzy zh full-text hit is not taken as fact."""
    q, c = query or "", candidate or ""
    for seg in _CJK_RE.findall(q):
        if len(seg) >= 2:
            if any(seg[i:i + 2] in c for i in range(len(seg) - 1)):
                return True
        elif seg and seg in c:
            return True
    return bool({w.lower() for w in _ASCII_RE.findall(q)} &
                {w.lower() for w in _ASCII_RE.findall(c)})


class WikiSearcher:
    """Single-RTT MediaWiki search + zh langlinks, duck-typed to lookup searchers.

    ``action=query&generator=search&prop=langlinks`` folds the old two-request
    (search, then langlinks) flow into one round trip, and ja/en lookups run in
    parallel. Every network problem degrades to an empty result: lookup is a
    nice-to-have and must never block or fail the translation.
    """

    name = "wiki"

    def __init__(self, proxy_url: str = "", *, timeout: float = WIKI_TIMEOUT_SEC,
                 budget: float = WIKI_BUDGET_SEC, max_results: int = 2):
        self.proxy_url = (proxy_url or "").strip()
        self.timeout = max(0.2, float(timeout))
        self.budget = max(0.4, float(budget))
        self.max_results = max(1, int(max_results))
        if self.proxy_url:
            proxy_handler = urllib.request.ProxyHandler({
                "http": self.proxy_url,
                "https": self.proxy_url,
            })
        else:
            proxy_handler = urllib.request.ProxyHandler({})
        self._opener = urllib.request.build_opener(proxy_handler)
        self._pool = ThreadPoolExecutor(max_workers=6, thread_name_prefix="wiki")
        self.requests = 0

    # -- public API ------------------------------------------------------
    def search(self, query: str) -> list[Hit]:
        q = (query or "").strip()
        if not q:
            return []
        deadline = time.monotonic() + self.budget
        hits: list[Hit] = []
        futures = []
        for host in ("ja.wikipedia.org", "en.wikipedia.org"):
            futures.append((host, self._pool.submit(self._lookup_host, host, q, deadline)))
        try:
            for host, future in futures:
                try:
                    remaining = self._remaining(deadline)
                    hit = future.result(timeout=max(0.05, remaining + 0.2))
                except Exception as e:
                    log(f"wiki {host} lookup failed for {q!r}: {type(e).__name__}: {e}")
                    continue
                if hit is not None:
                    hits.append(hit)
            if not hits and self._remaining(deadline) > 0.15:
                # zh wiki only as a last resort.
                hit = self._lookup_host("zh.wikipedia.org", q, deadline)
                if hit is not None:
                    hits.append(hit)
        except Exception as e:                      # never bubble: lookup is optional
            log(f"wiki search failed for {q!r}: {type(e).__name__}: {e}")
            return hits
        return hits[:MAX_HITS]

    # -- internals -------------------------------------------------------
    def _remaining(self, deadline: float) -> float:
        return min(self.timeout, deadline - time.monotonic())

    def _api(self, host: str, params: dict, deadline: float):
        remaining = self._remaining(deadline)
        if remaining <= 0.2:
            return None
        query = urllib.parse.urlencode({**params, "format": "json", "formatversion": "2"})
        url = f"https://{host}/w/api.php?{query}"
        req = urllib.request.Request(url, headers={
            "User-Agent": USER_AGENT,
            "Accept": "application/json",
        })
        self.requests += 1
        with self._opener.open(req, timeout=remaining) as resp:
            raw = resp.read().decode("utf-8", "replace")
        return json.loads(raw)

    def _lookup_host(self, host: str, query: str, deadline: float) -> Hit | None:
        try:
            data = self._api(host, {
                # One round trip: generator=search gives us ranked candidates,
                # prop=langlinks adds the zh title on the same pages.
                "action": "query",
                "generator": "search",
                "gsrsearch": query,
                "gsrlimit": str(self.max_results),
                "prop": "langlinks",
                "lllang": "zh",
                "redirects": "1",
            }, deadline)
            pages = (((data or {}).get("query") or {}).get("pages") or [])
            if isinstance(pages, dict):             # formatversion=1 safety net
                pages = list(pages.values())
            if not isinstance(pages, list):
                return None

            for page in pages:
                if not isinstance(page, dict):
                    continue
                title = str(page.get("title") or "").strip()
                if not title:
                    continue
                page_url = f"https://{host}/wiki/" + urllib.parse.quote(title.replace(" ", "_"))

                if host == "zh.wikipedia.org":
                    if not _shares_token(query, title):
                        continue
                    return Hit(title=title, url=page_url, snippet="")

                for link in page.get("langlinks") or []:
                    if not isinstance(link, dict):
                        continue
                    if str(link.get("lang") or "") != "zh":
                        continue
                    zh_title = str(link.get("title") or "").strip()
                    if zh_title:
                        return Hit(title=f"{title} → {zh_title}", url=page_url, snippet="")
            return None
        except Exception as e:
            log(f"wiki {host} lookup failed for {query!r}: {type(e).__name__}: {e}")
            return None


# ───────────────────────── 大模型专名提取 ─────────────────────────

EXTRACT_SYS = """你是二次元漫画书目的检索助手。输入一条漫画/同人志标题，你的唯一任务是挑出其中所有值得联网核对的非中文专有名词，供后续在维基百科确认官方译名。

必须提取（只要出现在标题里就必须列出，无论带不带括号、也无论你是否已经认识它）：
- 动画 / 游戏 / 轻小说 / 漫画原作 IP 名，圆括号内外的都算
- 角色名
- 商业杂志名（例如 快楽天ビースト、COMIC BAVEL、COMIC 快楽天）
- 社团名 / 系列名 / 画师笔名

不要提取：
- 纯中文词
- 纯假名的语气词、拟声词、感叹词
- 展号（C101）、汉化组名、[DL版]、[無修正] 这类发行标签
- 普通形容词、动词、数量词、日期

关键：不要因为"你已经知道这个作品叫什么"就跳过提取。你不需要判断自己是否认识它，只要它属于上面的类别就必须原样列出——核对与定译名是后续检索和翻译环节的职责，不是你的职责。只有在标题里确实一个非中文专有名词都没有时，才返回空数组 []。

要求：
1. 尽量列全，最多 3 条，按重要性排序（IP 名 / 杂志名优先，其次角色名、社团名）。
2. 每条都是一个能直接丢进搜索框的短语，保留原文写法（日文或英文），不要翻译成中文。
3. 只输出 JSON 数组本身，例如 ["喫茶ステラと死神の蝶", "ナツメ"]，不要解释、不要代码块、不要多余文字。"""


def _parse_query_array(raw: str) -> list[str]:
    text = (raw or "").strip()
    if not text:
        return []
    start, end = text.find("["), text.rfind("]")
    if start < 0 or end <= start:
        return []
    try:
        items = json.loads(text[start:end + 1])
    except Exception:
        return []
    if not isinstance(items, list):
        return []
    out: list[str] = []
    for item in items:
        if not isinstance(item, str):
            continue
        value = " ".join(item.split()).strip()
        if not value or len(value) > 80 or value in out:
            continue
        out.append(value)
        if len(out) >= MAX_QUERIES:
            break
    return out


class LLMQueryResolver(Resolver):
    """Resolver whose queries come from the model instead of regex slicing.

    All extracted queries are searched concurrently (``max_workers=6``), and each
    ``WikiSearcher.search`` fans ja/en out in parallel too, so wiki lookup costs
    one round trip (~0.6-0.9s) instead of the old serial 2-request-per-host flow.
    """

    def __init__(self, client, searcher, *, logger=None, max_hits: int = MAX_HITS):
        super().__init__(
            searcher,
            source_lang="ja",
            max_queries=MAX_QUERIES,
            max_hits=max_hits,
            cache=False,
            logger=logger,
        )
        self.client = client
        self.last_queries: list[str] = []
        self._pool = ThreadPoolExecutor(max_workers=6, thread_name_prefix="lookup")

    def queries(self, text: str) -> list[str]:
        title = (text or "").strip()
        if not title:
            return []
        try:
            raw = self.client.complete(
                EXTRACT_SYS,
                "漫画标题：\n" + title,
                temperature=0.0,
                # Short on purpose: with thinking disabled the array is the whole
                # answer (~40 tokens); 80 leaves headroom without paying for more.
                max_tokens=80,
            )
        except Exception as e:
            self.log(f"[lookup] 专名提取失败，跳过检索: {type(e).__name__}: {e}")
            return []
        found = _parse_query_array(raw)
        self.last_queries = found
        if found:
            self.log(f"[lookup] 提取专名: {found}")
        else:
            self.log(f"[lookup] 未提取到专名 (raw={raw[:80]!r})")
        return found

    # -- parallel resolution (replaces Resolver's serial _resolve_uncached) --
    def resolve(self, text: str) -> str:
        if not (text or "").strip():
            return ""
        try:
            queries = self.queries(text)
            if not queries:
                return ""
            futures = [self._pool.submit(self._safe_search, q) for q in queries]
            hits: list[Hit] = []
            for future in futures:
                try:
                    hits.extend(future.result())
                except Exception as e:
                    self.log(f"[lookup] 检索失败，跳过: {e}")
            if not hits:
                return ""
            return self._compose(hits, queries)
        except Exception as e:                      # lookup never breaks translation
            self.log(f"[lookup] 检索失败，跳过: {e}")
            return ""

    def _safe_search(self, query: str) -> list[Hit]:
        try:
            self.searches += 1
            return self.searcher.search(query)
        except Exception as e:
            self.log(f"[lookup] {query!r} 失败: {e}")
            return []

    def _compose(self, hits: list[Hit], queries: list[str]) -> str:
        lines, seen = [], set()
        for hit in hits:
            title = sanitize(hit.title, self.title_chars)
            if not title or title in seen:
                continue
            if any(q == title for q in queries):     # 跟我们搜的词一模一样，没信息量
                continue
            seen.add(title)
            host = sanitize(host_of(hit.url), 60)
            lines.append(f"- {title}" + (f" [{host}]" if host else ""))
            if len(lines) >= self.max_hits:
                break
        if not lines:
            return ""
        self.log(f"[lookup] 命中 {len(lines)} 条参考")
        return HEADER + "\n" + "\n".join(lines)


# ───────────────────────── 主流程 ─────────────────────────

def _read_request() -> dict:
    raw = sys.stdin.read()
    if not raw.strip():
        raise ValueError("stdin is empty, expected JSON like {\"text\": \"...\"}")
    data = json.loads(raw)
    if not isinstance(data, dict):
        raise ValueError("stdin JSON must be an object")
    return data


def _make_config(base_url: str, api_key: str, model: str, to: str) -> Config:
    cfg = Config(
        base_url=base_url,
        api_key=api_key,
        model=model,
        source_lang="ja",
        target_lang=to,
        mode="auto",
        concurrency=1,
        chunk_chars=2000,
        temperature=0.3,
        max_tokens=512,
        timeout=LLM_TIMEOUT_SEC,
        max_retries=0,
        # one title, one shot: never persist anything
        resume=False,
        state_path="",
        keep_markers=False,
        lookup=False,
    )
    if "opencode.ai" in (base_url or "").lower():
        cfg.extra_headers = {
            "x-opencode-session": f"ses_{secrets.token_hex(8)}",
            "User-Agent": "HermesAgent/0.19.1",
        }
    return cfg


class TranslatorEngine:
    """Build the expensive objects once; translates one title per call.

    Used by both single-shot and ``--serve`` mode so behaviour cannot diverge.
    No title/translation cache exists: `_state` (the pipeline's in-memory resume
    map) and `_refs` are cleared before every request, and stats are reset so
    ``lookups`` in the response describes this request only.
    """

    def __init__(self):
        api_key = (os.environ.get("KEEPER_TRANSLATE_API_KEY")
                   or os.environ.get("OPENCODE_GO_API_KEY") or "").strip()
        if not api_key:
            raise RuntimeError(
                "missing API key: set KEEPER_TRANSLATE_API_KEY (or OPENCODE_GO_API_KEY)"
            )
        base_url = (os.environ.get("KEEPER_TRANSLATE_BASE_URL") or DEFAULT_BASE_URL).strip()
        model = (os.environ.get("KEEPER_TRANSLATE_MODEL") or DEFAULT_MODEL).strip()
        proxy_url = os.environ.get("KEEPER_TRANSLATE_PROXY_URL", DEFAULT_PROXY_URL).strip()
        profile_path = (os.environ.get("KEEPER_TRANSLATE_PROFILE")
                        or str(SCRIPT_DIR / "profile.json")).strip()

        self.cfg = _make_config(base_url, api_key, model, "zh")

        # Full prompt-extension profile: directives + the T5 ACG fallback tier.
        profile = prompts.load_profile(profile_path)
        log(f"profile loaded: {profile.get('name') or profile_path} "
            f"tiers={len(profile.get('tiers') or [])}")

        # Only transform: strip stray wrapping the model was told not to add.
        prompts.register_transform(strip_stray_wrapping, priority=60, name="strip_stray_wrapping")

        # One warm keep-alive client shared by the translator and the resolver.
        self.client = FastChatClient(
            base_url=self.cfg.base_url,
            api_key=self.cfg.api_key,
            model=self.cfg.model,
            timeout=self.cfg.timeout,
            max_retries=self.cfg.max_retries,
            temperature=self.cfg.temperature,
            max_tokens=self.cfg.max_tokens,
            extra_headers=self.cfg.extra_headers,
        )
        self.translator = make_translator(
            config=self.cfg,
            profile=profile_path,
            client=self.client,
            progress=log,
        )
        self.translator._resolver = LLMQueryResolver(
            self.client,
            WikiSearcher(proxy_url),
            logger=log,
        )

    def translate(self, title: str, to: str) -> tuple[str, int]:
        tr = self.translator
        tr.cfg.target_lang = to
        with tr._lock:
            # Every request is translated fresh; only per-request stats survive.
            tr._refs.clear()
            tr._state.clear()
            tr.stats = Stats()

        translated = str(tr.translate(title) or "").strip()
        lookups = int(getattr(tr.stats, "lookups", 0) or 0)
        failed = int(getattr(tr.stats, "failed_chunks", 0) or 0)

        if not translated:
            raise RuntimeError("translator returned an empty title")
        if failed and translated == title:
            raise RuntimeError("all translation tiers failed; only the original title was kept")
        return translated, lookups


def _translate_request(engine: TranslatorEngine, req: dict) -> dict:
    if not isinstance(req, dict):
        raise ValueError("request JSON must be an object")
    title = str(req.get("text") or "").strip()
    if not title:
        raise ValueError("field 'text' is required")
    to = str(req.get("to") or "zh").strip() or "zh"
    translated, lookups = engine.translate(title, to)
    return {
        "ok": True,
        "title": title,
        "translated": translated,
        "lookups": lookups,
    }


def _emit(payload: dict) -> None:
    print(json.dumps(payload, ensure_ascii=False), flush=True)


def _error_payload(exc: Exception) -> dict:
    return {"ok": False, "error": f"{type(exc).__name__}: {exc}"}


def main_single_shot() -> int:
    try:
        req = _read_request()
        engine = TranslatorEngine()
        _emit(_translate_request(engine, req))
        return 0
    except Exception as e:
        _emit(_error_payload(e))
        return 2


def main_serve() -> int:
    """Warm NDJSON worker: one request line in, one response line out."""
    try:
        engine = TranslatorEngine()
    except Exception as e:
        # Surface startup failures once; the Go supervisor treats this as a
        # crashed worker and falls back to single-shot mode loudly.
        log(f"serve init failed: {type(e).__name__}: {e}")
        _emit(_error_payload(e))
        return 2

    log("serve mode ready")
    for raw_line in sys.stdin:
        line = raw_line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
            _emit(_translate_request(engine, req))
        except Exception as e:
            _emit(_error_payload(e))
    return 0


def main() -> int:
    if "--serve" in sys.argv[1:]:
        return main_serve()
    return main_single_shot()


if __name__ == "__main__":
    sys.exit(main())
