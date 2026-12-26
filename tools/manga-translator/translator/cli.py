"""命令行入口。

    # 单文件
    python -m translator.cli -i novel_en.txt -o out/novel_zh.txt --to zh

    # 内联文本
    python -m translator.cli --text "She grabbed his cock and—" --to zh

    # 只看会发出去的提示（不烧额度）
    python -m translator.cli -i in.txt --dry-run

    # 本地自检：假后端先吐拒绝，验证阶梯与护盾
    python -m translator.cli -i in.txt --mock --stats

    # 起 HTTP 服务给 Mek-Station 的其他服务调
    python -m translator.cli --serve --host 0.0.0.0 --port 8080
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import time

from . import __version__
from .config import Config, mask_key
from .pipeline import Translator, make_client


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        prog="translator.cli",
        description="轻量文本翻译工具（OpenCode / OpenAI 兼容接口）",
        formatter_class=argparse.ArgumentDefaultsHelpFormatter,
    )
    p.add_argument("-i", "--input", help="源文本文件（UTF-8）")
    p.add_argument("-o", "--output", help="输出文件；缺省为 <input>.zh.txt")
    p.add_argument("--text", help="直接传入源文本")
    p.add_argument("--stdin", action="store_true", help="从标准输入读源文本")

    p.add_argument("--from", dest="source_lang", default=None, help="源语言：en/ja/…")
    p.add_argument("--to", dest="target_lang", default=None, help="目标语言：zh/zh-tw/en/ja")
    p.add_argument("--mode", default=None, choices=["auto", "prompt", "shield", "raw"],
                   help="处理模式，默认 auto；raw 为不做处理的透传基线")
    p.add_argument("--profile", default=None, help="JSON 场景包路径（附加提示层 / 指令 / 术语）")
    p.add_argument("--directive", action="append", metavar="NAME",
                   help="启用已注册的指令块，可重复")
    p.add_argument("--list-prompts", action="store_true", help="打印各模式下的提示阶梯后退出")
    p.add_argument("--lookup", action="store_true", help="联网核对专有名词（默认关）")
    p.add_argument("--lookup-kind", default=None, choices=["searx", "brave"], help="检索后端")
    p.add_argument("--lookup-url", default=None, help="SearXNG 地址，如 http://127.0.0.1:8888")
    p.add_argument("--lookup-key", default=None, help="检索服务 key（brave 必填）")

    p.add_argument("--base-url", default=None, help=f"服务商 base_url（默认 OpenCode Go）")
    p.add_argument("--api-key", default=None, help="API key；也可用 OPENCODE_API_KEY")
    p.add_argument("--model", default=None, help="模型 ID，如 deepseek-v4.1-flash")

    p.add_argument("--concurrency", type=int, default=None, help="并发段数")
    p.add_argument("--chunk", type=int, default=None, help="单段最大字符数")
    p.add_argument("--temperature", type=float, default=None)
    p.add_argument("--timeout", type=int, default=None)
    p.add_argument("--retries", type=int, default=None)
    p.add_argument("--state", default=None, help="断点续传状态文件")
    p.add_argument("--no-resume", action="store_true", help="忽略既有状态，全部重跑")

    p.add_argument("--mock", action="store_true", help="本地假后端（不联网），用于联调")
    p.add_argument("--mock-refuse", type=int, default=2, help="假后端前 N 次返回空结果，模拟不稳定服务")
    p.add_argument("--dry-run", action="store_true", help="只打印将要发送的提示，不发请求")

    p.add_argument("--stats", action="store_true", help="结束时打印统计")
    p.add_argument("--json", action="store_true", help="以 JSON 输出结果与统计")

    p.add_argument("--serve", action="store_true", help="启动 HTTP 服务")
    p.add_argument("--host", default="0.0.0.0")
    p.add_argument("--port", type=int, default=8080)

    p.add_argument("-v", "--verbose", action="store_true")
    p.add_argument("--version", action="version", version=f"mek-armor-xtrans {__version__}")
    return p


def cfg_from_args(a) -> Config:
    cfg = Config.from_env().with_overrides(
        source_lang=a.source_lang,
        target_lang=a.target_lang,
        mode=a.mode,
        base_url=a.base_url,
        api_key=a.api_key,
        model=a.model,
        concurrency=a.concurrency,
        chunk_chars=a.chunk,
        temperature=a.temperature,
        timeout=a.timeout,
        max_retries=a.retries,
        state_path=a.state,
        verbose=a.verbose or None,
    )
    if a.lookup:
        cfg.lookup = True
    if a.no_resume:
        cfg.resume = False
    for attr, val in (("lookup_kind", a.lookup_kind), ("lookup_url", a.lookup_url),
                      ("lookup_key", a.lookup_key)):
        if val is not None:
            setattr(cfg, attr, val)
    if cfg.lookup and not (cfg.lookup_url or cfg.lookup_key):
        print("[warn] --lookup 已开但没给 --lookup-url / --lookup-key，检索会被跳过", file=sys.stderr)
    return cfg


def _read_input(a) -> str:
    if a.text is not None:
        return a.text
    if a.stdin or (not a.input and not sys.stdin.isatty()):
        return sys.stdin.read()
    if a.input:
        with open(a.input, "r", encoding="utf-8", errors="replace") as fh:
            return fh.read()
    raise SystemExit("没有输入：用 -i / --text / --stdin 指定")


def main(argv=None) -> int:
    a = build_parser().parse_args(argv)
    cfg = cfg_from_args(a)

    from . import prompts

    profile = prompts.load_profile(a.profile) if a.profile else {}
    active = tuple(profile.get("active") or ())
    if active or a.directive:
        cfg.directives = tuple(dict.fromkeys(tuple(cfg.directives) + active + tuple(a.directive or ())))

    if a.list_prompts:
        from . import armor
        for mode, names in prompts.list_tiers(armor.LADDERS).items():
            print(f"{mode:8s} " + " → ".join(names or ("(空)",)))
        registered = prompts.list_directives()
        print("\n已注册指令: " + (", ".join(sorted(registered)) or "(无)"))
        print("已启用指令: " + (", ".join(cfg.directives) or "(无)"))
        return 0

    unknown = [d for d in cfg.directives if d not in prompts.list_directives()]
    if unknown:
        print(f"[warn] 指令未注册，已忽略: {', '.join(unknown)}", file=sys.stderr)

    if a.serve:
        from .server import serve
        return serve(cfg, a.host, a.port, verbose=a.verbose)

    logger = (lambda s: print(s, file=sys.stderr, flush=True)) if (a.verbose or a.stats) else None

    if a.dry_run:
        from .httpchat import DryRunClient
        client = DryRunClient(sink=lambda s: print(s, file=sys.stderr))
    elif a.mock:
        from .mock import MockClient
        client = MockClient(refuse_first=a.mock_refuse, lang=cfg.source_lang)
    else:
        if not cfg.api_key:
            print("[warn] 未提供 API key（OPENCODE_API_KEY / --api-key），请求大概率 401", file=sys.stderr)
        client = make_client(cfg)

    tr = Translator(cfg, client, logger=logger)
    t0 = time.time()

    try:
        if a.input and a.output:
            out = tr.translate_file(a.input, a.output)
            dst = a.output
        else:
            text = _read_input(a)
            out = tr.translate(text)
            dst = a.output
            if dst:
                d = os.path.dirname(os.path.abspath(dst))
                if d:
                    os.makedirs(d, exist_ok=True)
                with open(dst, "w", encoding="utf-8") as fh:
                    fh.write(out)
            else:
                sys.stdout.write(out + ("\n" if not out.endswith("\n") else ""))
    finally:
        tr.close()

    dt = time.time() - t0
    if a.stats:
        print(f"[stats] {tr.stats.line()} 用时={dt:.1f}s", file=sys.stderr)
    if a.json:
        print(json.dumps({
            "target": dst or None,
            "chars": tr.stats.chars_out,
            "seconds": round(dt, 2),
            "stats": tr.stats.to_dict(),
        }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
