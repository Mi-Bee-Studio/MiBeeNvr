#!/usr/bin/env python3
"""Blocking scan for content that must never enter the public repo.

The repo's hard rules (AGENTS.md / CONTRIBUTING.md / CONVENTIONS.md) forbid
credentials, internal host addresses, private repo names, production
identifiers and commercial intent. This script turns those rules into a CI
gate. It is intentionally conservative: only high-confidence patterns are
errors, so a legitimate example does not make the check noisy.

Usage:
    python3 tests/check_sensitive_content.py              # tracked files
    python3 tests/check_sensitive_content.py --paths DIR  # built artifacts too
"""

from __future__ import annotations

import argparse
import os
import re
import subprocess
import sys
from pathlib import Path

# Split so the scanner's own source never contains a full forbidden literal
# (otherwise it reports itself on the next run).
_PRIVATE_REPOS = [
    "MiBeeP2P" + "Server",
    "mibee-license" + "-ops",
    "MiBeeNvr" + "P2P",
]
_COMMERCIAL_TERMS = [
    "商业化" + "收费授权",
    "商业化" + "授权",
    "商业" + "收费授权",
    "定价" + "策略",
    "定价" + "语义",
    "为企业用户提供" + "商业支持",
    "Commercial support available for " + "enterprise users",
]

# High-confidence patterns only. Each entry is (label, regex, hint).
PATTERNS: list[tuple[str, re.Pattern[bytes], str]] = [
    (
        "private key",
        re.compile(rb"-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----"),
        "remove the key and rotate it; never commit private keys",
    ),
    (
        "GitHub token",
        re.compile(rb"\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}\b|\bgithub_pat_[A-Za-z0-9_]{30,}\b"),
        "revoke the token; use a secret store instead",
    ),
    (
        "AWS access key",
        re.compile(rb"\bAKIA[0-9A-Z]{16}\b"),
        "revoke the key; use a secret store instead",
    ),
    (
        "MiBee API key",
        re.compile(rb"\bmbv_[0-9a-f]{40}\b"),
        "revoke the key; document a placeholder instead",
    ),
    (
        "internal host address",
        re.compile(rb"\b192\.168\.(?:62|63)\.\d{1,3}\b"),
        "use a documentation address (RFC 5737) or a generic example",
    ),
    (
        "private repo name",
        re.compile(rb"\b(?:" + b"|".join(re.escape(n).encode() for n in _PRIVATE_REPOS) + rb")\b"),
        "private repositories must not be named in public content",
    ),
    (
        "commercial wording",
        re.compile("|".join(re.escape(t) for t in _COMMERCIAL_TERMS).encode()),
        "describe the capability, not commercial intent/pricing/offers",
    ),
]

# Deliberate placeholders used in config examples and API docs.
PLACEHOLDER_ALLOWLIST = {
    b"mbv_0123456789abcdef0123456789abcdef01234567",
    b"mbv_a1b2c3d4e5f67890123456789012345678901234",
}

MAX_PATTERN_LEN = max(len(p.pattern) for _, p, _ in PATTERNS)
CHUNK = 4 * 1024 * 1024


def tracked_files() -> list[Path]:
    out = subprocess.check_output(["git", "ls-files", "-z"])
    return [Path(os.fsdecode(p)) for p in out.split(b"\0") if p]


def walk_paths(paths: list[str]) -> list[Path]:
    files: list[Path] = []
    for raw in paths:
        p = Path(raw)
        if p.is_file():
            files.append(p)
        elif p.is_dir():
            files.extend(x for x in p.rglob("*") if x.is_file())
    return files


def scan_file(path: Path) -> list[tuple[str, int, str]]:
    hits: list[tuple[str, int, str]] = []
    try:
        size = path.stat().st_size
    except OSError:
        return hits
    if size == 0:
        return hits

    carry = b""
    offset = 0
    with path.open("rb") as f:
        while True:
            chunk = f.read(CHUNK)
            if not chunk:
                break
            data = carry + chunk
            for label, pattern, hint in PATTERNS:
                for m in pattern.finditer(data):
                    value = m.group(0)
                    if any(value.startswith(a) for a in PLACEHOLDER_ALLOWLIST):
                        continue
                    pos = offset - len(carry) + m.start()
                    hits.append((label, pos, hint))
                    if len(hits) >= 20:
                        return hits
            carry = data[-MAX_PATTERN_LEN:]
            offset += len(chunk)
    return hits


def scan_text_lines(path: Path) -> list[tuple[str, int, str]]:
    """Line-accurate findings for text files (more useful than byte offset)."""
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return []
    hits: list[tuple[str, int, str]] = []
    for lineno, line in enumerate(text.splitlines(), 1):
        raw = line.encode()
        for label, pattern, hint in PATTERNS:
            for m in pattern.finditer(raw):
                value = m.group(0)
                if any(value.startswith(a) for a in PLACEHOLDER_ALLOWLIST):
                    continue
                hits.append((label, lineno, hint))
                break
        if len(hits) >= 20:
            break
    return hits


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--paths", nargs="+", help="additional files/directories to scan")
    args = ap.parse_args()

    files = tracked_files()
    if args.paths:
        files += walk_paths(args.paths)

    failures = 0
    for path in sorted(set(files)):
        if not path.exists():
            continue
        # Line-accurate for likely text, byte-offset for anything else.
        try:
            path.read_text(encoding="utf-8")
            hits = scan_text_lines(path)
        except (UnicodeDecodeError, OSError):
            hits = scan_file(path)
        for label, where, hint in hits:
            failures += 1
            print(f"{path}:{where}: {label}: {hint}", file=sys.stderr)

    if failures:
        print(f"\n{failures} sensitive-content finding(s); see the rules in CONTRIBUTING.md.", file=sys.stderr)
        return 1
    print(f"sensitive-content scan OK ({len(files)} files)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
