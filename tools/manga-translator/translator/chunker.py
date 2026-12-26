"""分段器：按段落聚合，超长段按句切，每段带一截"上文"用于指代衔接。"""
from __future__ import annotations

import re
from dataclasses import dataclass

PARA_RE = re.compile(r"\n\s*\n")
SENT_RE = re.compile(r".+?(?:[.!?…。！？；;]+[\"'”’」』）)]*\s*|$)", re.S)


@dataclass
class Chunk:
    idx: int
    text: str
    tail: str = ""     # 上一段结尾，给模型做指代/语气衔接
    head: str = ""     # 本段结尾，给下一段用

    def __len__(self):
        return len(self.text)


def split_sentences(text: str) -> list[str]:
    parts = [m.group(0) for m in SENT_RE.finditer(text) if m.group(0).strip()]
    if not parts:
        return [text] if text.strip() else []
    # 兜底合并：极短片段并回前一句
    merged: list[str] = []
    for p in parts:
        if merged and len(p.strip()) <= 2 and len(merged[-1]) < 400:
            merged[-1] += p
        else:
            merged.append(p)
    return merged


def _pack(paragraph: str, max_chars: int) -> list[str]:
    if len(paragraph) <= max_chars:
        return [paragraph]
    blocks, cur = [], ""
    for sent in split_sentences(paragraph):
        if not cur:
            cur = sent
        elif len(cur) + len(sent) <= max_chars:
            cur += sent
        else:
            blocks.append(cur)
            cur = sent
    if cur.strip():
        blocks.append(cur)
    # 单句仍超限：硬切
    out = []
    for b in blocks:
        while len(b) > max_chars * 2:
            out.append(b[:max_chars])
            b = b[max_chars:]
        out.append(b)
    return out


def split_text(text: str, max_chars: int = 1600, context_chars: int = 300) -> list[Chunk]:
    text = (text or "").replace("\r\n", "\n").replace("\r", "\n")
    paras = [p.strip() for p in PARA_RE.split(text) if p.strip()]
    blocks: list[str] = []
    for p in paras:
        blocks.extend(_pack(p, max_chars))

    chunks: list[Chunk] = []
    for i, b in enumerate(blocks):
        tail = blocks[i - 1][-context_chars:] if i > 0 and context_chars > 0 else ""
        head = b[-context_chars:] if context_chars > 0 else ""
        chunks.append(Chunk(idx=i, text=b, tail=tail, head=head))
    return chunks
