#!/usr/bin/env python3
"""
One-time bulk importer for PicACG ('pica') favorites into Keeper's local library.

Uses Keeper's existing HTTP REST API:
  1. GET  /api/v1/manga/library/favorites?source=pica  -> collect existing local comic IDs
     so already-categorized comics are NEVER overwritten.
  2. GET  /api/v1/manga/sources/pica/favorites?page=N  -> fetch remote favorites page by page.
  3. POST /api/v1/manga/library/favorites              -> save missing comics into local library.

Note: PicACG's default `users/favourite` returns oldest-favorited items on page 1 and newest
on the last page. Iterating from page 1 -> pages naturally assigns slightly newer local
`favorited_at` timestamps to newer PicACG favorites so they appear first in local library.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any


def load_defaults_from_config(config_path: Path) -> tuple[str, str]:
    """Read listen URL and auth_token from config.local.yaml if present."""
    if not config_path.is_file():
        return "http://127.0.0.1:8780", ""
    text = config_path.read_text(encoding="utf-8")
    listen = "127.0.0.1:8780"
    token = ""
    try:
        import yaml  # type: ignore

        data = yaml.safe_load(text) or {}
        srv = data.get("server") or {}
        listen = str(srv.get("listen") or listen)
        token = str(srv.get("auth_token") or "")
    except Exception:
        m_listen = re.search(r"^\s*listen:\s*[\"']?([^\"'\s#]+)", text, re.M)
        m_tok = re.search(r"^\s*auth_token:\s*[\"']?([^\"'\s#]+)", text, re.M)
        if m_listen:
            listen = m_listen.group(1)
        if m_tok:
            token = m_tok.group(1)

    if listen.startswith(":"):
        listen = "127.0.0.1" + listen
    elif listen.startswith("0.0.0.0:"):
        listen = "127.0.0.1:" + listen.split(":", 1)[1]
    base_url = listen if listen.startswith(("http://", "https://")) else f"http://{listen}"
    return base_url.rstrip("/"), token


class KeeperClient:
    def __init__(self, base_url: str, token: str, timeout: float = 35.0) -> None:
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.timeout = timeout

    def request_json(
        self,
        method: str,
        path: str,
        body: dict[str, Any] | None = None,
        retries: int = 3,
    ) -> dict[str, Any]:
        url = f"{self.base_url}{path}"
        data = None
        headers = {"Accept": "application/json"}
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        if body is not None:
            data = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json; charset=utf-8"

        last_err: Exception | None = None
        for attempt in range(1, retries + 1):
            req = urllib.request.Request(url, data=data, headers=headers, method=method)
            try:
                with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                    raw = resp.read().decode("utf-8")
                    return json.loads(raw) if raw else {}
            except urllib.error.HTTPError as e:
                err_body = e.read().decode("utf-8", errors="replace")
                # Auth/client errors shouldn't be retried blindly except 429/5xx.
                if e.code in (401, 403, 404):
                    raise RuntimeError(f"HTTP {e.code} on {method} {path}: {err_body}") from e
                last_err = RuntimeError(f"HTTP {e.code} on {method} {path}: {err_body}")
            except Exception as e:
                last_err = e
            if attempt < retries:
                time.sleep(1.5 * attempt)
        assert last_err is not None
        raise last_err


def fetch_existing_local_ids(client: KeeperClient, source_id: str) -> set[str]:
    existing: set[str] = set()
    page = 1
    while True:
        res = client.request_json(
            "GET",
            f"/api/v1/manga/library/favorites?source={urllib.parse.quote(source_id)}&limit=100&page={page}",
        )
        items = res.get("items") or []
        for it in items:
            cid = str(it.get("comic_id") or "").strip()
            if cid:
                existing.add(cid)
        pages = int(res.get("pages") or 1)
        if page >= pages or not items:
            break
        page += 1
    return existing


def save_favorite(client: KeeperClient, source_id: str, item: dict[str, Any], category_ids: list[str]) -> None:
    payload = {
        "source_id": source_id,
        "comic_id": item["id"],
        "title": item.get("title") or "",
        "author": item.get("author") or "",
        "description": "",
        "tags": item.get("tags") or [],
        "cover_url": item.get("cover_url") or "",
        "status": "completed" if item.get("finished") else "unknown",
        "category_ids": category_ids,
        "meta": {
            "pages": int(item.get("pages") or 0),
            "episodes": int(item.get("episodes") or 0),
            "likes": int(item.get("likes") or 0),
            "views": int(item.get("views") or 0),
            "category": item.get("category") or "",
            "finished": bool(item.get("finished")),
            "updated_at": item.get("updated_at") or "",
        },
        "sync_remote": False,
    }
    client.request_json("POST", "/api/v1/manga/library/favorites", body=payload)


def main() -> int:
    default_cfg = Path(__file__).resolve().parents[1] / "config.local.yaml"
    cfg_url, cfg_token = load_defaults_from_config(default_cfg)

    parser = argparse.ArgumentParser(
        description="One-time full importer for PicACG favorites into Keeper local library."
    )
    parser.add_argument("--url", default=os.environ.get("KEEPER_URL") or cfg_url, help="Keeper base URL")
    parser.add_argument(
        "--token",
        default=os.environ.get("KEEPER_AUTH_TOKEN") or cfg_token,
        help="Keeper Bearer token (defaults to KEEPER_AUTH_TOKEN or config.local.yaml)",
    )
    parser.add_argument("--source", default="pica", help="Source ID (default: pica)")
    parser.add_argument("--start-page", type=int, default=1, help="Remote page to start from (default: 1)")
    parser.add_argument("--max-pages", type=int, default=0, help="Stop after N pages (0 = all pages)")
    parser.add_argument(
        "--category",
        default="cat_uncategorized",
        help="Target local category ID for newly imported comics (default: cat_uncategorized)",
    )
    parser.add_argument("--dry-run", action="store_true", help="Fetch and count without writing to local library")
    args = parser.parse_args()

    if not args.token:
        print("error: missing auth token (--token, KEEPER_AUTH_TOKEN, or config.local.yaml)", file=sys.stderr)
        return 1

    client = KeeperClient(args.url, args.token)
    existing_ids = fetch_existing_local_ids(client, args.source)
    print(f"[init] existing local '{args.source}' favorites: {len(existing_ids)}")

    page = max(1, args.start_page)
    fetched_pages = 0
    imported = 0
    skipped = 0
    failed = 0
    seen_this_run: set[str] = set()
    t0 = time.monotonic()

    while True:
        if args.max_pages > 0 and fetched_pages >= args.max_pages:
            print(f"[stop] reached --max-pages={args.max_pages}")
            break

        res = client.request_json(
            "GET",
            f"/api/v1/manga/sources/{urllib.parse.quote(args.source)}/favorites?page={page}",
        )
        items = res.get("items") or []
        total_remote = int(res.get("total") or 0)
        total_pages = int(res.get("pages") or page)
        has_more = bool(res.get("has_more"))
        fetched_pages += 1

        page_imported = 0
        page_skipped = 0
        for it in items:
            cid = str(it.get("id") or "").strip()
            if not cid:
                failed += 1
                continue
            if cid in existing_ids or cid in seen_this_run:
                skipped += 1
                page_skipped += 1
                continue
            seen_this_run.add(cid)
            if not args.dry_run:
                try:
                    save_favorite(client, args.source, it, [args.category])
                except Exception as e:
                    failed += 1
                    print(f"[warn] failed saving {cid} ({it.get('title', '')[:30]}): {e}", file=sys.stderr)
                    continue
            imported += 1
            page_imported += 1

        elapsed = time.monotonic() - t0
        mode_tag = "DRY-RUN " if args.dry_run else ""
        print(
            f"[{mode_tag}page {page}/{total_pages}] remote_total={total_remote} "
            f"+{page_imported} imported (skip {page_skipped}) | "
            f"cum: imported={imported}, skipped={skipped}, failed={failed} ({elapsed:.1f}s)",
            flush=True,
        )

        if not has_more or page >= total_pages or not items:
            break
        page += 1

    print(
        f"[done] pages={fetched_pages}, imported={imported}, skipped={skipped}, "
        f"failed={failed}, elapsed={time.monotonic() - t0:.1f}s"
    )
    return 0 if failed == 0 else 2


if __name__ == "__main__":
    raise SystemExit(main())
