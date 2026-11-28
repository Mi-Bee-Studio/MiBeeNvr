#!/usr/bin/env python3
"""Validate the SPA tree that will be embedded into the Go binary.

The 2026-09-25 outage was a fresh binary embedding a weeks-old SPA: the
version string looked new while the UI was stale. `web/vite.config.js` now
emits `build-info.json` (git describe + timestamp); this script makes the
embed pipeline fail closed instead of shipping an unverifiable tree.

Checks:
  * index.html exists and looks like the built document (app mount + hashed assets)
  * every referenced hashed asset exists on disk
  * build-info.json exists, is parseable, and carries a git fingerprint
  * optionally, the fingerprint equals the expected release tag

Usage:
    python3 tests/check_spa_embed.py
    python3 tests/check_spa_embed.py --static internal/ui/static --expect-git v0.15.0
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

ASSET_RE = re.compile(r"(?:src|href)=[\"'](\./)?(assets/[^\"']+)[\"']")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--static", default="internal/ui/static")
    ap.add_argument("--expect-git", default="")
    args = ap.parse_args()

    root = Path(args.static)
    index = root / "index.html"
    info_path = root / "build-info.json"
    errors: list[str] = []

    if not index.is_file():
        errors.append(f"{index} is missing — run the frontend build and copy web/dist")
    else:
        doc = index.read_text(encoding="utf-8", errors="replace")
        if 'id="app"' not in doc or "assets/index-" not in doc:
            errors.append(f"{index} does not look like the built SPA (missing app mount or assets/index-*)")
        for m in ASSET_RE.finditer(doc):
            asset = m.group(2)
            if not (root / asset).is_file():
                errors.append(f"{index} references missing asset {asset}")

    info = {}
    if not info_path.is_file():
        errors.append(f"{info_path} is missing — the vite build-info plugin did not run")
    else:
        try:
            info = json.loads(info_path.read_text(encoding="utf-8"))
        except (json.JSONDecodeError, OSError) as exc:
            errors.append(f"{info_path} is not valid JSON: {exc}")
        else:
            git = str(info.get("git", "")).strip()
            if not git or git == "unknown":
                errors.append(f"{info_path} has no git fingerprint (got {git!r})")
            elif args.expect_git and git != args.expect_git:
                errors.append(f"{info_path} git={git!r} does not match expected {args.expect_git!r}")

    if errors:
        for err in errors:
            print(f"SPA embed check: {err}", file=sys.stderr)
        return 1

    print(
        "SPA embed check OK: "
        f"{index} -> {info.get('git', '?')} @ {info.get('built_at', '?')}"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
