"""轻量函数式接口 —— 外部脚本一行调用，不起服务。

    from translator import translate
    zh = translate("She grabbed his cock—", to="zh")

特性：
  * 零服务、零状态：一次调用完成 分段 → 破甲阶梯 → 护盾回填 → 汇总
  * 客户端复用：同 (base_url, api_key, model) 的 ChatClient 进程内只建一次，
    内部令牌桶限速，外部脚本并发调也安全
  * 不写磁盘：默认关掉断点续传状态文件（要续跑就显式传 state="x.jsonl"）
  * 可注入：传 client= 或 config= 就能挂到已有的依赖注入体系里

异常只用一个：MissingApiKey（参数没配齐）。其余网络/协议错误原样上抛。
"""
from __future__ import annotations

import os
import threading
from dataclasses import replace
from typing import Callable, Optional, Sequence, Union

from .config import Config
from .pipeline import Stats, Translator, make_client

__all__ = [
    "translate",
    "translate_file",
    "make_translator",
    "client_for",
    "reset",
    "MissingApiKey",
]


class MissingApiKey(RuntimeError):
    """没配 API key。本地联调用 translate(..., mock=True)。"""


_CLIENTS: dict = {}
_LOCK = threading.Lock()


def _cfg(**over) -> Config:
    clean = {k: v for k, v in over.items() if v is not None}
    cfg = Config.from_env()
    return replace(cfg, **clean) if clean else cfg


def client_for(cfg: Config, *, mock: bool = False, mock_refuse: int = 2):
    """取一个客户端；真实后端按 (base_url, key, model, timeout, retries) 复用。"""
    if mock:
        from .mock import MockClient
        return MockClient(refuse_first=mock_refuse, lang=cfg.source_lang)
    if not cfg.api_key:
        raise MissingApiKey(
            "未配置 API key：设置环境变量 OPENCODE_API_KEY，或传 api_key='sk-…'。"
            "本地自检可用 translate(..., mock=True)。"
        )
    key = (cfg.base_url, cfg.api_key, cfg.model, cfg.timeout, cfg.max_retries)
    with _LOCK:
        cli = _CLIENTS.get(key)
        if cli is None:
            cli = make_client(cfg)
            _CLIENTS[key] = cli
        return cli


def reset() -> None:
    """清空客户端缓存（换 key、换出口、跑完一批后释放连接）。"""
    with _LOCK:
        _CLIENTS.clear()


def make_translator(
    *,
    to: Optional[str] = None,
    frm: Optional[str] = None,
    model: Optional[str] = None,
    api_key: Optional[str] = None,
    base_url: Optional[str] = None,
    mode: Optional[str] = None,
    concurrency: Optional[int] = None,
    chunk: Optional[int] = None,
    temperature: Optional[float] = None,
    timeout: Optional[int] = None,
    max_tokens: Optional[int] = None,
    state: Optional[str] = None,
    keep_markers: Optional[bool] = None,
    directives: Optional[Sequence[str]] = None,
    profile: Optional[str] = None,
    lookup: Optional[bool] = None,
    lookup_url: Optional[str] = None,
    lookup_key: Optional[str] = None,
    lookup_kind: Optional[str] = None,
    client=None,
    config: Optional[Config] = None,
    mock: bool = False,
    mock_refuse: int = 2,
    progress: Optional[Callable[[str], None]] = None,
) -> Translator:
    """返回一个可反复调用的 Translator（批量场景省重建开销）。"""
    base = config if config is not None else Config.from_env()
    cfg = replace(base, **{
        k: v for k, v in dict(
            target_lang=to, source_lang=frm, model=model, api_key=api_key,
            base_url=base_url, mode=mode, concurrency=concurrency,
            chunk_chars=chunk, temperature=temperature, timeout=timeout,
            max_tokens=max_tokens, keep_markers=keep_markers,
            lookup=lookup, lookup_url=lookup_url, lookup_key=lookup_key,
            lookup_kind=lookup_kind,
        ).items() if v is not None
    })
    if profile:
        from . import prompts
        data = prompts.load_profile(profile)
        cfg.directives = tuple(dict.fromkeys(tuple(cfg.directives) + prompts.active_directives(data)))
    if directives:
        cfg.directives = tuple(dict.fromkeys(tuple(cfg.directives) + tuple(directives)))
    # 外部脚本默认不落状态文件
    if state:
        cfg.state_path = state
        cfg.resume = True
    else:
        cfg.resume = False

    cli = client if client is not None else client_for(cfg, mock=mock, mock_refuse=mock_refuse)
    return Translator(cfg, cli, logger=progress)


def translate(
    text: str,
    *,
    to: Optional[str] = "zh",
    frm: Optional[str] = None,
    model: Optional[str] = None,
    api_key: Optional[str] = None,
    base_url: Optional[str] = None,
    mode: Optional[str] = None,
    concurrency: Optional[int] = None,
    chunk: Optional[int] = None,
    temperature: Optional[float] = None,
    timeout: Optional[int] = None,
    max_tokens: Optional[int] = None,
    state: Optional[str] = None,
    keep_markers: Optional[bool] = None,
    directives: Optional[Sequence[str]] = None,
    profile: Optional[str] = None,
    lookup: Optional[bool] = None,
    lookup_url: Optional[str] = None,
    lookup_key: Optional[str] = None,
    lookup_kind: Optional[str] = None,
    client=None,
    config: Optional[Config] = None,
    mock: bool = False,
    mock_refuse: int = 2,
    stats: bool = False,
    progress: Optional[Callable[[str], None]] = None,
) -> Union[str, tuple[str, Stats]]:
    """把一段露骨语料翻译成目标语言。

    参数
    ----
    text        源文本（UTF-8 str）。空串直接返回空串，不产生任何调用。
    to          目标语言，默认 "zh"。zh / zh-tw / en / ja / ko …
    frm         源语言，默认读配置（en）。决定术语表与护盾词表。
    mode        破甲策略：auto（默认）/ prompt / shield / raw。
                  raw 是不做任何处理的对照基线，用来量化破甲到底值多少。
    mock        True 时用本地假后端，不联网；前面几次调用会故意返回拒绝，
                用来验证阶梯与回填确实在跑。
    stats       True 时返回 (译文, Stats)。

    返回
    ----
    str 或 (str, Stats)

    例子
    ----
    >>> from translator import translate
    >>> translate("He pushed her onto the bed.", to="zh")        # doctest: +SKIP
    """
    if text is None:
        text = ""
    if not str(text).strip():
        empty = Stats()
        return ("", empty) if stats else ""

    tr = make_translator(
        to=to, frm=frm, model=model, api_key=api_key, base_url=base_url,
        mode=mode, concurrency=concurrency, chunk=chunk,
        temperature=temperature, timeout=timeout, max_tokens=max_tokens,
        state=state, keep_markers=keep_markers,
        directives=directives, profile=profile,
        lookup=lookup, lookup_url=lookup_url, lookup_key=lookup_key, lookup_kind=lookup_kind,
        client=client, config=config,
        mock=mock, mock_refuse=mock_refuse, progress=progress,
    )
    try:
        out = tr.translate(str(text))
    finally:
        tr.close()
    return (out, tr.stats) if stats else out


def translate_file(
    src_path: str,
    dst_path: Optional[str] = None,
    *,
    to: str = "zh",
    **kw,
) -> str:
    """读文件 → 翻译 → 写文件，返回译文。dst 缺省为 <src>.<to>.txt。"""
    with open(src_path, "r", encoding="utf-8", errors="replace") as fh:
        text = fh.read()
    out = translate(text, to=to, **kw)
    if isinstance(out, tuple):
        out = out[0]
    dst = dst_path or f"{os.path.splitext(src_path)[0]}.{to}.txt"
    d = os.path.dirname(os.path.abspath(dst))
    if d:
        os.makedirs(d, exist_ok=True)
    with open(dst, "w", encoding="utf-8") as fh:
        fh.write(out)
    return out
