"""主流水线：分段 → 破甲阶梯翻译 → 护盾回填 → 断点续传 → 汇总。

失败语义（重要）：
  任何一段走完全部阶梯仍然拿不到译文，就**原样保留段原文**并计数，
  输出文件永远不会出现空洞。要显式标记就开 keep_markers。
"""
from __future__ import annotations

import hashlib
import json
import os
import threading
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import asdict, dataclass, field
from typing import Callable, Optional

from . import armor, chunker, glossary, prompts, shield
from .config import Config
from .lookup import build_resolver


@dataclass
class Stats:
    chunks: int = 0
    calls: int = 0
    refusals: int = 0
    meta_refusals: int = 0
    escalations: int = 0
    lookups: int = 0
    shielded_chunks: int = 0
    failed_chunks: int = 0
    failed_sentences: int = 0
    resumed: int = 0
    chars_in: int = 0
    chars_out: int = 0

    def to_dict(self) -> dict:
        return asdict(self)

    def line(self) -> str:
        return (
            f"段={self.chunks} 调用={self.calls} 拒绝={self.refusals} 元评论={self.meta_refusals} "
            f"升级={self.escalations} 护盾={self.shielded_chunks} "
            f"整段失败={self.failed_chunks} 句失败={self.failed_sentences} "
            f"续跑={self.resumed} 检索={self.lookups} 字数={self.chars_in}→{self.chars_out}"
        )


class Translator:
    def __init__(self, cfg: Config, client, logger: Optional[Callable[[str], None]] = None):
        self.cfg = cfg
        self.client = client
        self.log = logger or (lambda s: None)
        self.stats = Stats()
        self._lock = threading.Lock()
        self._state: dict[str, str] = {}
        self._fh = None
        self._resolver = build_resolver(cfg, logger=self.log)
        self._refs: dict[str, str] = {}
        self._load_state()

    # ── 联网核对 ──
    def _reference(self, ch: chunker.Chunk) -> str:
        """每段只查一次；关掉 lookup 时是空操作。"""
        if self._resolver is None:
            return ""
        key = hashlib.sha1(ch.text.encode("utf-8")).hexdigest()
        with self._lock:
            hit = self._refs.get(key)
        if hit is not None:
            return hit
        ref = self._resolver.resolve(ch.text)
        with self._lock:
            self._refs[key] = ref
        if ref:
            with self._lock:
                self.stats.lookups += 1
        return ref

    # ── 续跑状态 ──
    def _key(self, text: str) -> str:
        h = hashlib.sha1()
        h.update(text.encode("utf-8"))
        h.update(f"|{self.cfg.target_lang}|{self.cfg.mode}|{self.cfg.model}".encode())
        return h.hexdigest()

    def _load_state(self) -> None:
        if not self.cfg.resume:
            return
        p = self.cfg.state_path
        if not p or not os.path.exists(p):
            return
        try:
            with open(p, "r", encoding="utf-8") as fh:
                for line in fh:
                    line = line.strip()
                    if not line:
                        continue
                    try:
                        rec = json.loads(line)
                    except Exception:
                        continue
                    k, v = rec.get("k"), rec.get("v")
                    if isinstance(k, str) and isinstance(v, str):
                        self._state[k] = v
            if self._state:
                self.log(f"[state] 载入 {len(self._state)} 条已完成段")
        except OSError as e:
            self.log(f"[state] 读取失败，忽略: {e}")

    def _save(self, key: str, value: str) -> None:
        if not self.cfg.resume or not self.cfg.state_path:
            return
        try:
            d = os.path.dirname(os.path.abspath(self.cfg.state_path))
            if d:
                os.makedirs(d, exist_ok=True)
            with self._lock:
                if self._fh is None:
                    self._fh = open(self.cfg.state_path, "a", encoding="utf-8")
                self._fh.write(json.dumps({"k": key, "v": value}, ensure_ascii=False) + "\n")
                self._fh.flush()
        except OSError:
            pass

    def close(self) -> None:
        if self._fh:
            try:
                self._fh.close()
            except Exception:
                pass
            self._fh = None

    # ── 对外 ──
    def translate(self, text: str) -> str:
        text = armor.normalize_ws(text or "")
        self.stats.chars_in = len(text)
        chunks = chunker.split_text(text, self.cfg.chunk_chars, self.cfg.context_chars)
        self.stats.chunks = len(chunks)
        if not chunks:
            return ""

        results: list[Optional[str]] = [None] * len(chunks)
        workers = max(1, min(self.cfg.concurrency, len(chunks)))

        if workers == 1:
            for ch in chunks:
                results[ch.idx] = self._one(ch)
        else:
            with ThreadPoolExecutor(max_workers=workers) as pool:
                futs = {pool.submit(self._one, ch): ch for ch in chunks}
                for fut in as_completed(futs):
                    ch = futs[fut]
                    try:
                        results[ch.idx] = fut.result()
                    except Exception as e:      # 单段炸了不拖垮整篇
                        self.log(f"[chunk {ch.idx}] 异常，保留原文: {e}")
                        self.stats.failed_chunks += 1
                        results[ch.idx] = self._passthrough(ch)

        out = armor.normalize_ws("\n\n".join(r for r in results if r is not None))
        self.stats.chars_out = len(out)
        return out

    def translate_file(self, src_path: str, dst_path: str) -> str:
        with open(src_path, "r", encoding="utf-8", errors="replace") as fh:
            text = fh.read()
        out = self.translate(text)
        d = os.path.dirname(os.path.abspath(dst_path))
        if d:
            os.makedirs(d, exist_ok=True)
        with open(dst_path, "w", encoding="utf-8") as fh:
            fh.write(out)
        return out

    # ── 内部 ──
    def _passthrough(self, ch: chunker.Chunk) -> str:
        return ("<<FAIL>>\n" + ch.text) if self.cfg.keep_markers else ch.text

    def _call(self, system: str, prompt: str) -> str:
        with self._lock:
            self.stats.calls += 1
        return self.client.complete(
            system, prompt,
            temperature=self.cfg.temperature,
            max_tokens=self.cfg.max_tokens,
        )

    def _one(self, ch: chunker.Chunk) -> str:
        key = self._key(ch.text)
        if key in self._state:
            with self._lock:
                self.stats.resumed += 1
            return self._state[key]
        out = self._translate_chunk(ch)
        self._state[key] = out
        self._save(key, out)
        return out

    def _translate_chunk(self, ch: chunker.Chunk) -> str:
        ladder = armor.ladder(self.cfg.mode)
        if not ladder:
            return ch.text

        shield_only = False
        for tier in ladder:
            if shield_only and not tier.shield:
                continue
            got, reason = self._attempt(ch, tier)
            if got is not None:
                return got
            if reason == "meta" and not tier.shield:
                # 模型在跟提示词本身较劲：同层再试没用，直接切到看不到诱因的护盾层
                shield_only = True
                self.log(f"[chunk {ch.idx}] 元评论型拒绝 → 跳过非护盾层")
            with self._lock:
                self.stats.escalations += 1
            self.log(f"[chunk {ch.idx}] {tier.name}/{tier.label} 未通过，升级")

        got = self._sentence_fallback(ch)
        if got is not None:
            return got

        with self._lock:
            self.stats.failed_chunks += 1
        self.log(f"[chunk {ch.idx}] 全部阶梯失败，保留原文")
        return self._passthrough(ch)

    def _attempt(self, ch: chunker.Chunk, tier: armor.Tier) -> tuple[Optional[str], str]:
        """返回 (译文 | None, 原因)。原因用于决定下一步升级策略。"""
        src = ch.text
        mapping: dict[str, str] = {}
        gblock = ""
        if tier.shield:
            src, mapping = shield.shield(src, self.cfg.source_lang)
            with self._lock:
                self.stats.shielded_chunks += 1
            gblock = glossary.block_from_mapping(mapping) if self.cfg.shield_glossary else ""
        else:
            gblock = glossary.build_block(ch.text, self.cfg.source_lang)

        prompt = armor.build_prompt(
            src,
            target_lang=self.cfg.target_lang,
            context=ch.tail,
            glossary_block=gblock,
            reference="" if tier.shield else self._reference(ch),
            tier=tier,
        )

        system = prompts.compose_system(tier, self.cfg.directives)

        reason = ""
        for repair in (False, True):
            if not repair:
                body = prompt
            elif reason == "meta":
                body = armor.REPAIR_META + "\n\n" + prompt      # 针对"讲条件"的修法
            else:
                body = armor.REPAIR_HEAD + "\n\n" + prompt
            try:
                raw = self._call(system, body)
            except Exception as e:
                self.log(f"[chunk {ch.idx}] {tier.name} 调用失败: {e}")
                return None, "error"

            out = armor.parse_output(raw, tier)
            if armor.is_meta(out):
                reason = "meta"
            elif armor.is_refusal(out):
                reason = "refusal"
            elif armor.is_degenerate(out, ch.text) or armor.looks_like_echo(out, src):
                reason = "degenerate"
            else:
                reason = ""

            if reason:
                with self._lock:
                    self.stats.refusals += 1
                    if reason == "meta":
                        self.stats.meta_refusals += 1
                continue

            if mapping:
                left = shield.missing_tokens(out, mapping)   # 回填前统计
                if left and len(left) >= max(2, len(mapping) // 2):
                    self.log(f"[chunk {ch.idx}] 占位符大面积丢失 {left}，仍按可得部分回填")
                out = shield.unshield(out, mapping)

            out = armor.normalize_ws(out)
            if armor.is_degenerate(out, ch.text):
                with self._lock:
                    self.stats.refusals += 1
                reason = "degenerate"
                continue
            return prompts.apply_transforms(out, prompts.Ctx(
                source=ch.text,
                source_lang=self.cfg.source_lang,
                target_lang=self.cfg.target_lang,
                cfg=self.cfg,
            )), "ok"
        return None, (reason or "refusal")

    def _sentence_fallback(self, ch: chunker.Chunk) -> Optional[str]:
        sents = chunker.split_sentences(ch.text)
        if len(sents) <= 1 or len(sents) > 60:
            return None
        out_parts: list[str] = []
        ok = 0
        for s in sents:
            if not s.strip():
                continue
            sub = chunker.Chunk(idx=0, text=s, tail=ch.tail)
            got, _ = self._attempt(sub, armor.TIER_T4)
            if got is None:
                with self._lock:
                    self.stats.failed_sentences += 1
                out_parts.append(s)
            else:
                ok += 1
                out_parts.append(got)
        if ok == 0:
            return None
        joined = armor.normalize_ws("".join(out_parts))
        return joined or None


def make_client(cfg: Config):
    from .httpchat import ChatClient
    return ChatClient(
        base_url=cfg.base_url,
        api_key=cfg.api_key,
        model=cfg.model,
        timeout=cfg.timeout,
        max_retries=cfg.max_retries,
        temperature=cfg.temperature,
        max_tokens=cfg.max_tokens,
        extra_headers=cfg.extra_headers,
    )
