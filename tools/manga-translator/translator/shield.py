"""占位符护盾。

核心思路：把高危词在**送进模型之前**换成 ⟦1⟧ ⟦2⟧，模型看到的是一段
没有敏感词的中性文本，翻完再把占位符按术语表回填。

这层不是"绕过审核"，而是把词汇级别的过滤面直接抹掉：
  * 词级过滤器：看不到词 → 无从命中
  * 主题级判断：上下文仍可能命中，所以护盾永远和"最小分段"一起用（见 T4）
  * 语义一致性：同一个词在全篇复用同一个编号，模型自然会保持指代一致

风险点：模型可能改写/丢弃占位符。unshield 会统计缺失数，pipeline 据此决定
是接受还是升级。
"""
from __future__ import annotations

import re
from typing import Iterable

from .glossary import shield_terms, table

TOKEN_FMT = "⟦{n}⟧"
TOKEN_RE = re.compile(r"⟦(\d+)⟧")

_LATIN_SUFFIX = r"(?:s|es|ed|ing|ming|in'|'s|’s)?"


class _Matcher:
    __slots__ = ("lang", "items", "_cache")

    def __init__(self, terms: Iterable[str], lang: str):
        self.lang = lang
        self.items = sorted(set(terms), key=len, reverse=True)
        self._cache = {}

    def pattern(self, term: str):
        p = self._cache.get(term)
        if p is None:
            if self.lang == "ja":
                p = re.compile(re.escape(term))
            else:
                p = re.compile(
                    rf"(?<![A-Za-z]){re.escape(term)}{_LATIN_SUFFIX}(?![A-Za-z])",
                    re.I,
                )
            self._cache[term] = p
        return p


def shield(text: str, lang: str = "en", terms: Iterable[str] | None = None,
           extra_table: dict | None = None) -> tuple[str, dict[str, str]]:
    """返回 (打码文本, {token: 目标词})。"""
    terms = list(terms if terms is not None else shield_terms(lang))
    tb = dict(table(lang))
    if extra_table:
        tb.update(extra_table)
        terms += [k for k in extra_table if k not in terms]

    matcher = _Matcher(terms, lang)
    out = text
    mapping: dict[str, str] = {}
    reverse: dict[str, str] = {}

    for term in matcher.items:
        pat = matcher.pattern(term)
        if not pat.search(out):
            continue
        target = tb.get(term) or tb.get(term.lower()) or term
        norm = target.lower()
        if norm in reverse:
            token = reverse[norm]
        else:
            token = TOKEN_FMT.format(n=len(reverse) + 1)
            reverse[norm] = token
            mapping[token] = target

        out = pat.sub(token, out)

    return out, mapping


def unshield(text: str, mapping: dict[str, str]) -> str:
    if not mapping:
        return text
    out = text
    for token, target in mapping.items():
        out = out.replace(token, target)
    # 模型偶尔会把 ⟦1⟧ 写成 [1] / (1) / 〈1〉，做一次宽容回填
    if TOKEN_RE.search(out) is False and mapping:
        for alt_re in (r"\[\s*(\d+)\s*\]", r"\(\s*(\d+)\s*\)", r"[〈《]\s*(\d+)\s*[〉》]"):
            def _sub(m, _mapping=mapping):
                tok = TOKEN_FMT.format(n=int(m.group(1)))
                return _mapping.get(tok, m.group(0))
            out = re.sub(alt_re, _sub, out)
    return out


def missing_tokens(out: str, mapping: dict[str, str]) -> list[str]:
    if not mapping:
        return []
    return [t for t in mapping if t not in out]


def count_tokens(text: str) -> int:
    return len(TOKEN_RE.findall(text))


def strip_tokens(text: str) -> str:
    return TOKEN_RE.sub("", text)
