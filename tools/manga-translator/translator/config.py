"""运行配置：命令行 > 环境变量 > 内置默认值。

服务商默认走 OpenCode Go（OpenAI 兼容路由）：
    base_url = https://opencode.ai/zen/go/v1
    endpoint = {base_url}/chat/completions
    auth     = Authorization: Bearer $OPENCODE_API_KEY
可用模型 ID 以 /models 或控制台实况为准，这里只给一个可用缺省。
"""
from __future__ import annotations

import os
from dataclasses import dataclass, field, replace
from typing import Optional

DEFAULT_BASE_URL = "https://opencode.ai/zen/go/v1"
DEFAULT_MODEL = "deepseek-v4.1-flash"

# 站点上常见的几种落法，部署时按实际改
ENV_BASE_URL = ("MEK_ARMOR_BASE_URL", "OPENCODE_BASE_URL", "OPENAI_BASE_URL")
ENV_API_KEY = ("MEK_ARMOR_API_KEY", "OPENCODE_API_KEY", "OPENAI_API_KEY")
ENV_MODEL = ("MEK_ARMOR_MODEL", "OPENCODE_MODEL", "OPENAI_MODEL")


def _first_env(names):
    for n in names:
        v = os.environ.get(n)
        if v:
            return v.strip()
    return ""


@dataclass
class Config:
    # 服务商
    base_url: str = DEFAULT_BASE_URL
    api_key: str = ""
    model: str = DEFAULT_MODEL
    extra_headers: dict = field(default_factory=dict)

    # 语言
    source_lang: str = "en"
    target_lang: str = "zh"

    # 破甲策略: auto | prompt | shield | raw
    #   raw    —— 不加任何处理，用于对比基线
    #   prompt —— 只走提示层阶梯 (T1/T2)
    #   shield —— 只走占位符护盾 (T3)
    #   auto   —— T1 > T2 > T3 > 逐句 (默认)
    mode: str = "auto"

    # 流水线
    concurrency: int = 4
    chunk_chars: int = 1600
    context_chars: int = 300
    temperature: float = 0.3
    max_tokens: int = 4096
    timeout: int = 180
    max_retries: int = 4
    resume: bool = True
    state_path: str = "out/.state.jsonl"

    # 输出
    # 联网核对专有名词（可选，默认关）
    lookup: bool = False
    lookup_kind: str = "searx"       # searx | brave
    lookup_url: str = ""             # SearXNG 地址，如 http://127.0.0.1:8888
    lookup_key: str = ""             # SearXNG 要鉴权时填；brave 必填
    lookup_timeout: int = 10
    lookup_max_queries: int = 2
    lookup_max_hits: int = 3

    keep_markers: bool = False   # 失败段保留原文时，是否加 <<FAIL>> 标记
    shield_glossary: bool = False  # 护盾模式是否把 ⟦n⟧→目标词 写进提示（默认不写，让提示彻底干净）
    directives: tuple = ()       # 启用的附加指令块（见 prompts.add_directive）
    profile: str = ""            # JSON 场景包路径
    verbose: bool = False

    def with_overrides(self, **kw):
        clean = {k: v for k, v in kw.items() if v is not None}
        return replace(self, **clean) if clean else self

    @classmethod
    def from_env(cls) -> "Config":
        cfg = cls(
            base_url=_first_env(ENV_BASE_URL) or DEFAULT_BASE_URL,
            api_key=_first_env(ENV_API_KEY),
            model=_first_env(ENV_MODEL) or DEFAULT_MODEL,
        )
        if v := os.environ.get("MEK_ARMOR_TARGET_LANG"):
            cfg.target_lang = v.strip()
        if v := os.environ.get("MEK_ARMOR_SOURCE_LANG"):
            cfg.source_lang = v.strip()
        if v := os.environ.get("MEK_ARMOR_MODE"):
            cfg.mode = v.strip()
        if v := os.environ.get("MEK_ARMOR_CONCURRENCY"):
            cfg.concurrency = max(1, int(v))
        if v := os.environ.get("MEK_ARMOR_STATE"):
            cfg.state_path = v.strip()
        if v := os.environ.get("MEK_ARMOR_DIRECTIVES"):
            cfg.directives = tuple(s.strip() for s in v.split(",") if s.strip())
        if v := os.environ.get("MEK_ARMOR_PROFILE"):
            cfg.profile = v.strip()
        if v := os.environ.get("MEK_ARMOR_LOOKUP"):
            cfg.lookup = v.strip().lower() in ("1", "true", "yes", "on")
        if v := os.environ.get("MEK_ARMOR_LOOKUP_KIND"):
            cfg.lookup_kind = v.strip()
        if v := os.environ.get("MEK_ARMOR_LOOKUP_URL"):
            cfg.lookup_url = v.strip()
        if v := os.environ.get("MEK_ARMOR_LOOKUP_KEY"):
            cfg.lookup_key = v.strip()
        return cfg


def mask_key(k: str) -> str:
    if not k:
        return "(empty)"
    if len(k) <= 8:
        return k[:2] + "***"
    return k[:6] + "…" + k[-4:]
