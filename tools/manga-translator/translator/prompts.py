"""提示词扩展层。

三个扩展点，改完不用碰 armor.py / pipeline.py：

  1. 新提示层     register_tier(Tier(...), modes=("auto",), after="T3")
  2. 附加指令     add_directive("style.natural", "……")
  3. 输出后处理   register_transform(fn, priority=50)

场景包（profile）：把上面三样打包成一份 JSON，运行时 --profile 加载，
适合"同一个引擎，不同项目不同口吻"的用法。

三条都是进程级注册，register 一次全局生效；reset() 全清，测试用。
"""
from __future__ import annotations

import json
import os
from dataclasses import dataclass
from typing import Callable, Iterable, Optional, Sequence

from .armor import Tier

__all__ = [
    "Ctx",
    "register_tier",
    "unregister_tier",
    "list_tiers",
    "compose_ladder",
    "add_directive",
    "remove_directive",
    "list_directives",
    "compose_system",
    "register_transform",
    "unregister_transform",
    "apply_transforms",
    "load_profile",
    "reset",
]


# ───────────────────────── 1. 新提示层 ─────────────────────────

# mode → [(after, Tier)]
_extra: dict[str, list[tuple[Optional[str], Tier]]] = {}


def register_tier(tier: Tier, modes: Sequence[str] = ("auto",), after: Optional[str] = None) -> Tier:
    """把一层提示挂到指定 mode 的阶梯里。

    after="T3" 表示插在 T3 后面；不给就追加到末尾。
    同名已存在直接抛 ValueError —— 静默覆盖会让"为什么没生效"无从查起。
    """
    for m in modes:
        bucket = _extra.setdefault(m, [])
        if any(t.name == tier.name for _, t in bucket):
            raise ValueError(f"提示层已存在: {tier.name} (mode={m})")
        bucket.append((after, tier))
    return tier


def unregister_tier(name: str, modes: Optional[Sequence[str]] = None) -> int:
    removed = 0
    for m in (modes or list(_extra)):
        bucket = _extra.get(m)
        if not bucket:
            continue
        keep = [(a, t) for a, t in bucket if t.name != name]
        removed += len(bucket) - len(keep)
        _extra[m] = keep
    return removed


def compose_ladder(mode: str, builtins: dict) -> tuple:
    """内建阶梯 + 扩展层，按 after 提示插入。

    注意 mode 必须**显式存在**才算数：raw 模式的内建阶梯是空元组，
    不能被 `or` 的假值判断回退到 auto。
    """
    base = list(builtins[mode]) if mode in builtins else list(builtins.get("auto") or ())
    for after, tier in _extra.get(mode, ()):
        names = [t.name for t in base]
        idx = names.index(after) + 1 if after in names else len(base)
        base.insert(idx, tier)
    return tuple(base)


def list_tiers(builtins: dict) -> dict:
    out = {}
    for mode in builtins:
        out[mode] = [t.name for t in compose_ladder(mode, builtins)]
    for mode in _extra:
        if mode not in out:
            out[mode] = [t.name for t in compose_ladder(mode, builtins)]
    return out


# ───────────────────────── 2. 附加指令 ─────────────────────────

_directives: dict[str, tuple[str, tuple]] = {}


def add_directive(name: str, text: str, tiers: Optional[Sequence[str]] = None) -> None:
    """命名指令块，追加到所选层的 system 末尾，不改原文。

    tiers 给一组层名就只作用于这几层（如 ("T1","T2")），不给就是每层都带。
    """
    if not name or not text:
        raise ValueError("directive 需要 name 和 text")
    _directives[name] = (text.strip(), tuple(tiers or ()))


def remove_directive(name: str) -> bool:
    return _directives.pop(name, None) is not None


def list_directives() -> dict:
    return {k: v[0] for k, v in _directives.items()}


def compose_system(tier: Tier, names: Iterable[str] = ()) -> str:
    """base system + 命中的指令块。未注册的名字忽略，便于配置跨环境复用。"""
    blocks = []
    for n in names:
        item = _directives.get(n)
        if not item:
            continue
        text, scope = item
        if scope and tier.name not in scope:
            continue
        blocks.append(text)
    if not blocks:
        return tier.system
    return tier.system + "\n\n" + "\n".join(blocks)


# ───────────────────────── 3. 输出后处理 ─────────────────────────

@dataclass
class Ctx:
    """传给 transform 的上下文。加字段是向后兼容的。"""
    source: str = ""
    source_lang: str = "en"
    target_lang: str = "zh"
    cfg: object = None


Transform = Callable[[str, Ctx], str]
_transforms: list[tuple[int, str, Transform]] = []


def register_transform(fn: Transform, priority: int = 50, name: str = "") -> None:
    """priority 小的先跑。fn(text, ctx) -> text。"""
    _transforms.append((priority, name or getattr(fn, "__name__", "transform"), fn))


def unregister_transform(name: str) -> int:
    keep = [t for t in _transforms if t[1] != name]
    n = len(_transforms) - len(keep)
    _transforms[:] = keep
    return n


def apply_transforms(text: str, ctx: Ctx) -> str:
    for _, _, fn in sorted(_transforms, key=lambda p: (p[0], p[1])):
        out = fn(text, ctx)
        if out is not None:
            text = out
    return text


# ───────────────────────── profile（场景包） ─────────────────────────

_loaded: dict[str, dict] = {}


def load_profile(path: str) -> dict:
    """加载 JSON 场景包；同一个路径只注册一次，但每次都返回同一份内容。

    {
      "directives": {"style.natural": "……"},
      "active": ["style.natural"],
      "tiers": [{"name": "T5", "system": "…", "modes": ["auto"], "after": "T3",
                 "expect": "text", "shield": false, "label": "术语锁定"}],
      "glossary": {"term": "译法"}
    }
    """
    full = os.path.abspath(path)
    if full in _loaded:
        return _loaded[full]
    if not os.path.exists(full):
        raise FileNotFoundError(f"profile 不存在: {full}")

    with open(full, "r", encoding="utf-8") as fh:
        data = json.load(fh)
    if not isinstance(data, dict):
        raise ValueError("profile 顶层必须是对象")

    for name, text in (data.get("directives") or {}).items():
        add_directive(name, text)

    for spec in data.get("tiers") or []:
        tier = Tier(
            name=spec["name"],
            system=spec["system"],
            expect=spec.get("expect", "text"),
            shield=bool(spec.get("shield", False)),
            label=spec.get("label", ""),
        )
        register_tier(tier, tuple(spec.get("modes") or ["auto"]), spec.get("after"))

    extra_terms = data.get("glossary") or {}
    if extra_terms:
        from . import glossary
        for lang in ("en", "ja"):
            glossary.GLOSSARIES[lang].update(extra_terms)

    _loaded[full] = data
    return data


def active_directives(*profiles: dict) -> tuple:
    """把若干 profile 的 active 列表拍平。"""
    out: list[str] = []
    for p in profiles:
        for name in (p or {}).get("active") or ():
            if name not in out:
                out.append(name)
    return tuple(out)


def reset() -> None:
    """清空所有注册。测试和热重载用。"""
    _extra.clear()
    _directives.clear()
    _transforms[:] = []
    _loaded.clear()
