#!/usr/bin/env python3
"""Benchmark baseline snapshot + comparison (#1232).

Runs the repository's Go benchmarks under a forced resource tier, records the
numbers as JSON, and compares a later run against the stored baseline with an
explicit regression budget. Standard library only.

    python tests/bench/baseline.py run --tier normal --benchtime 100x \
        --out tests/bench/baselines/normal.json
    python tests/bench/baseline.py compare --base tests/bench/baselines/normal.json \
        --current /tmp/current.json --max-regress 15
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import time

BENCH_RE = re.compile(
    r'^(Benchmark\S+)\s+(\d+)\s+([0-9.]+)\s+ns/op(?:\s+([0-9.]+)\s+MB/s)?'
    r'(?:\s+([0-9.]+)\s+B/op)?(?:\s+([0-9.]+)\s+allocs/op)?'
)
# The merge benchmarks need >1s of iterations before they generate keyframes
# (a known quirk); the default set stays fast and deterministic for CI use.
PACKAGES = ["./internal/storage/", "./internal/muxer/"]


def parse_bench(text: str) -> dict:
    out = {}
    for line in text.splitlines():
        m = BENCH_RE.match(line.strip())
        if not m:
            continue
        name = m.group(1)
        entry = {"ns_per_op": float(m.group(3))}
        if m.group(4):
            entry["mb_per_s"] = float(m.group(4))
        if m.group(5):
            entry["b_per_op"] = float(m.group(5))
        if m.group(6):
            entry["allocs_per_op"] = float(m.group(6))
        out[name] = entry
    return out


def compare(base: dict, current: dict, max_regress_pct: float) -> tuple[list, list]:
    """Returns (failures, warnings). Latency/allocs up or throughput down beyond
    the budget is a failure; missing benchmarks are warnings."""
    failures, warnings = [], []
    for name, b in base.items():
        c = current.get(name)
        if not c:
            warnings.append(f"{name}: missing from current run")
            continue
        limit = 1 + max_regress_pct / 100
        if c["ns_per_op"] > b["ns_per_op"] * limit:
            failures.append(
                f"{name}: ns/op {b['ns_per_op']:.0f} -> {c['ns_per_op']:.0f} "
                f"(+{(c['ns_per_op'] / b['ns_per_op'] - 1) * 100:.1f}%, budget {max_regress_pct}%)")
        if "mb_per_s" in b and "mb_per_s" in c and c["mb_per_s"] < b["mb_per_s"] / limit:
            failures.append(
                f"{name}: MB/s {b['mb_per_s']:.1f} -> {c['mb_per_s']:.1f} "
                f"(-{(1 - c['mb_per_s'] / b['mb_per_s']) * 100:.1f}%, budget {max_regress_pct}%)")
        if b.get("allocs_per_op") and c.get("allocs_per_op", 0) > b["allocs_per_op"] * limit:
            failures.append(
                f"{name}: allocs/op {b['allocs_per_op']:.0f} -> {c['allocs_per_op']:.0f} exceeds budget")
    return failures, warnings


def run_benchmarks(tier: str, benchtime: str, packages: list) -> dict:
    env = dict(os.environ)
    env["NVR_RESOURCE_TIER"] = tier
    cmd = ["go", "test", "-run", "^$", "-bench", ".", "-benchtime", benchtime] + packages
    proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
    if proc.returncode != 0:
        sys.stderr.write(proc.stdout + proc.stderr)
        raise SystemExit(f"benchmark run failed (exit {proc.returncode})")
    parsed = parse_bench(proc.stdout)
    if not parsed:
        raise SystemExit("no benchmark lines parsed — check the packages/pattern")
    return {
        "tier": tier,
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "benchtime": benchtime,
        "packages": packages,
        "benchmarks": parsed,
        "raw_lines": [ln for ln in proc.stdout.splitlines() if ln.startswith("Benchmark")],
    }


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(description="Benchmark baseline snapshot/compare")
    sub = ap.add_subparsers(dest="cmd", required=True)
    run = sub.add_parser("run")
    run.add_argument("--tier", default="normal", choices=["tiny", "small", "normal", "large"])
    run.add_argument("--benchtime", default="100x")
    run.add_argument("--out", required=True)
    run.add_argument("--packages", nargs="*", default=PACKAGES)
    cmp_ = sub.add_parser("compare")
    cmp_.add_argument("--base", required=True)
    cmp_.add_argument("--current", required=True)
    cmp_.add_argument("--max-regress", type=float, default=15.0)
    args = ap.parse_args(argv)

    if args.cmd == "run":
        data = run_benchmarks(args.tier, args.benchtime, args.packages)
        os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
        with open(args.out, "w", encoding="utf-8") as fh:
            json.dump(data, fh, indent=2, sort_keys=True)
        print(f"wrote {args.out}: {len(data['benchmarks'])} benchmarks (tier={data['tier']})")
        return 0

    with open(args.base, encoding="utf-8") as fh:
        base = json.load(fh)["benchmarks"]
    with open(args.current, encoding="utf-8") as fh:
        current = json.load(fh)["benchmarks"]
    failures, warnings = compare(base, current, args.max_regress)
    for w in warnings:
        print(f"WARN {w}")
    for f in failures:
        print(f"FAIL {f}")
    if failures:
        print(f"{len(failures)} regression(s) beyond {args.max_regress}%")
        return 1
    print(f"OK: no regression beyond {args.max_regress}% ({len(base)} benchmarks compared)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
