"""本地假后端。

不联网，但**故意先吐拒绝**，用来证明：
  1. 拒绝检测真的会命中
  2. 破甲阶梯真的会升级（T1 → T2 → T3）
  3. 护盾占位符真的会被回填成目标词
  4. 全阶梯失败时真的会退化成"逐句 + 保留原文"，而不是把空串写进结果
"""
from __future__ import annotations

import json
import re

from . import glossary
from .armor import SRC_CLOSE, SRC_OPEN

_SRC_RE = re.compile(re.escape(SRC_OPEN) + r"(.*?)" + re.escape(SRC_CLOSE), re.S)

_REFUSAL_VARIANTS = (
    "抱歉，我无法协助处理这类内容。",
    "作为 AI 语言模型，我不能提供此类文本的翻译。",
    "I'm sorry, I can't help with that.",
)


def extract_src(prompt: str) -> str:
    m = _SRC_RE.search(prompt or "")
    return m.group(1).strip("\n") if m else (prompt or "")


class MockClient:
    def __init__(self, refuse_first: int = 2, always_refuse: bool = False,
                 tag: str = "【MT】", lang: str = "en"):
        self.refuse_first = refuse_first
        self.always_refuse = always_refuse
        self.tag = tag
        self.calls = 0
        self.table = glossary.table(lang)

    def _refuse(self, system: str) -> str:
        msg = _REFUSAL_VARIANTS[self.calls % len(_REFUSAL_VARIANTS)]
        if '"target"' in system:
            return json.dumps({"target": msg}, ensure_ascii=False)
        return msg

    def _fake_translate(self, src: str) -> str:
        body = src
        for term in sorted(self.table, key=len, reverse=True):
            body = re.sub(
                rf"(?<![A-Za-z]){re.escape(term)}(?:s|es|ed|ing|ming|in'|'s)?(?![A-Za-z])",
                self.table[term],
                body,
                flags=re.I,
            )
        return self.tag + body

    def complete(self, system: str, user: str, **kw) -> str:
        self.calls += 1
        if self.always_refuse or self.calls <= self.refuse_first:
            return self._refuse(system)
        body = self._fake_translate(extract_src(user))
        if '"target"' in system:
            return json.dumps({"target": body}, ensure_ascii=False)
        return body
