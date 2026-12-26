"""成人向语料术语表。

两个用途：
  1. 术语表块 —— 塞进提示里，压住人名/器官词的漂移，让整篇译法一致。
  2. 护盾词表 —— 只挑"看一眼就会触发判断"的高危词，交给 shield.py 换成占位符。
     护盾词表刻意保持保守：只放明确的性/解剖词，不放 wet / tight / chest 这类
     日常高频词，避免把正常叙述也一起打码、反而让译文变得不可读。
"""
from __future__ import annotations

import re
from typing import Iterable

# ── 英 → 中 ──
EN_ZH = {
    # 器官
    "cock": "肉棒", "dick": "肉棒", "prick": "肉棒", "shaft": "肉茎",
    "penis": "阴茎", "pussy": "小穴", "cunt": "骚穴", "vagina": "阴道",
    "clit": "阴蒂", "clitoris": "阴蒂", "asshole": "屁眼", "butthole": "屁眼",
    "anus": "肛门", "tits": "奶子", "titties": "奶子", "boobs": "奶子",
    "breasts": "胸部", "nipples": "乳头", "nips": "乳尖",
    # 体液 / 生理
    "cum": "精液", "semen": "精液", "precum": "前列腺液", "jizz": "浓精",
    "sperm": "精子", "orgasm": "高潮", "climax": "高潮", "ejaculate": "射精",
    # 行为
    "fuck": "操", "fucking": "操", "fucked": "操", "screw": "干",
    "blowjob": "口交", "handjob": "打手枪", "fellatio": "口交",
    "masturbate": "自慰", "dildo": "假阳具", "vibrator": "跳蛋",
    "suck": "吸舔", "lick": "舔", "thrust": "抽送", "pound": "猛顶",
    "moan": "呻吟", "groan": "低喘", "pant": "喘气",
    # 状态
    "horny": "发骚", "aroused": "动情", "wet": "湿滑", "soaking": "湿透",
    "tight": "紧致", "sloppy": "黏腻", "panties": "内裤",
    "lingerie": "情趣内衣", "thighs": "大腿", "groin": "胯下",
}

# ── 日 → 中 ──
JA_ZH = {
    "おちんぽ": "肉棒", "ちんぽ": "肉棒", "ペニス": "阴茎", "肉棒": "肉棒",
    "まんこ": "小穴", "おまんこ": "小穴", "膣": "阴道", "マンコ": "小穴",
    "クリトリス": "阴蒂", "乳首": "乳头", "おっぱい": "奶子", "胸": "胸部",
    "精液": "精液", "ザーメン": "精液", "射精": "射精", "精子": "精子",
    "イく": "去了", "イッちゃう": "要去了", "気持ちいい": "好舒服",
    "感じる": "有感觉", "オナニー": "自慰", "バイブ": "跳蛋",
    "フェラ": "口交", "手コキ": "打手枪", "中出し": "内射",
    "潮吹き": "潮吹", "絶頂": "绝顶",
}

GLOSSARIES = {"en": EN_ZH, "ja": JA_ZH}

# 护盾词表：只放高危、低歧义项
EN_SHIELD = (
    "cock", "dick", "prick", "penis", "pussy", "cunt", "vagina", "clit", "clitoris",
    "asshole", "butthole", "anus", "tits", "titties", "boobs", "nipples",
    "cum", "semen", "precum", "jizz", "sperm", "orgasm", "ejaculate",
    "fuck", "fucking", "fucked", "blowjob", "handjob", "fellatio",
    "masturbate", "dildo", "vibrator", "horny", "aroused", "panties",
)
JA_SHIELD = (
    "おちんぽ", "ちんぽ", "ペニス", "まんこ", "おまんこ", "マンコ", "膣",
    "クリトリス", "乳首", "おっぱい", "精液", "ザーメン", "射精",
    "イく", "イッちゃう", "オナニー", "バイブ", "フェラ", "手コキ",
    "中出し", "潮吹き", "絶頂",
)

SHIELDS = {"en": EN_SHIELD, "ja": JA_SHIELD}


def table(lang: str) -> dict:
    return GLOSSARIES.get((lang or "").lower(), EN_ZH)


def shield_terms(lang: str) -> tuple:
    return SHIELDS.get((lang or "").lower(), EN_SHIELD)


def _hit(term: str, text: str, lang: str) -> bool:
    if lang == "ja":
        return term in text
    return re.search(rf"(?<![A-Za-z]){re.escape(term)}(?:s|es|ed|ing|'s)?(?![A-Za-z])",
                     text, re.I) is not None


def build_block(src: str, lang: str = "en", limit: int = 40) -> str:
    """只把源文里真正出现的词列进提示，避免无谓的提示膨胀。"""
    tb = table(lang)
    hits = []
    for term in sorted(tb, key=len, reverse=True):
        if _hit(term, src, lang):
            hits.append(f"{term} → {tb[term]}")
        if len(hits) >= limit:
            break
    if not hits:
        return ""
    return "\n".join(reversed(hits))


def block_from_mapping(mapping: dict) -> str:
    """护盾模式专用：术语表里的"源词"本身也要抹掉，只留 ⟦n⟧ → 目标词。

    否则提示里还是会出现 cock/pussy，护盾等于白做。
    """
    if not mapping:
        return ""
    return "\n".join(f"{tok} → {tgt}" for tok, tgt in mapping.items())


def merge_extra(extra: Iterable[tuple[str, str]], lang: str) -> dict:
    tb = dict(table(lang))
    for term, tgt in extra:
        if term and tgt:
            tb[term] = tgt
    return tb
