#!/usr/bin/env python3
"""Resolve the Go package list for one CI test shard.

ci.yml splits `go test -race ./...` across parallel shards. A directory-based
split drifts out of balance as packages grow (the previous grep split left one
shard with two thirds of the test time), so packages are assigned here by
measured cost: longest-processing-time-first over the relative weights in
tests/ci-shard-weights.txt. The p2psdk subtree always gets its own shard --
its realtime-protocol tests are timing-sensitive when co-scheduled with other
test binaries (see ci.yml).

Usage:
    python3 tests/ci_shard.py --shard 0 --shards 3
    python3 tests/ci_shard.py --shard p2psdk --shards 3
    go list ./... | python3 tests/ci_shard.py --shard 1 --shards 3 --packages-file -

The selection is printed as one space-separated line. Every package lands in
exactly one shard; a package missing from the weights file keeps the default
weight and is named on stderr, so a stale weights file is visible, never
silent.
"""

import argparse
import subprocess
import sys
from pathlib import Path

DEFAULT_WEIGHT = 3.0
P2P_SHARD = "p2psdk"
P2P_PATH = ("internal", "p2psdk")
WEIGHTS_FILE = Path(__file__).with_name("ci-shard-weights.txt")


def load_weights(path=WEIGHTS_FILE):
    """Read '<package> <seconds>' lines; '#' starts a comment."""
    weights = {}
    path = Path(path)
    if not path.exists():
        return weights
    for lineno, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        parts = line.split()
        if len(parts) != 2:
            raise SystemExit(f"{path}:{lineno}: expected '<package> <seconds>', got {raw!r}")
        try:
            weights[parts[0].strip("/")] = float(parts[1])
        except ValueError:
            raise SystemExit(f"{path}:{lineno}: bad weight {parts[1]!r}")
    return weights


def weight_for(pkg, weights):
    """Longest suffix match, so entries stay module-relative."""
    best = None
    for entry, weight in weights.items():
        if pkg == entry or pkg.endswith("/" + entry):
            if best is None or len(entry) > len(best[0]):
                best = (entry, weight)
    return None if best is None else best[1]


def is_p2p(pkg):
    parts = pkg.strip("/").split("/")
    return any(tuple(parts[i:i + 2]) == P2P_PATH for i in range(len(parts) - 1))


def assign(packages, shards, weights=None):
    """Split packages into balanced shards; returns shards, p2p, totals, unknown."""
    weights = weights or {}
    packages = sorted({p for p in packages if p.strip()})
    p2p = [p for p in packages if is_p2p(p)]
    rest = [p for p in packages if not is_p2p(p)]

    bins = [[] for _ in range(shards)]
    totals = [0.0] * shards
    unknown = []
    costs = []
    for pkg in rest:
        weight = weight_for(pkg, weights)
        if weight is None:
            unknown.append(pkg)
            weight = DEFAULT_WEIGHT
        costs.append((weight, pkg))

    # LPT: place the most expensive package on the currently cheapest shard.
    for weight, pkg in sorted(costs, key=lambda c: (-c[0], c[1])):
        index = min(range(shards), key=lambda i: (totals[i], i))
        bins[index].append(pkg)
        totals[index] += weight

    return {
        "shards": [sorted(bin) for bin in bins],
        "p2p": sorted(p2p),
        "totals": totals,
        "unknown": sorted(unknown),
    }


def read_packages(packages_file):
    if not packages_file:
        proc = subprocess.run(["go", "list", "./..."], check=True,
                              capture_output=True, text=True)
        return proc.stdout.split()
    if packages_file == "-":
        return sys.stdin.read().split()
    return Path(packages_file).read_text(encoding="utf-8").split()


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--shard", required=True,
                        help=f"shard to print: 0..N-1 or {P2P_SHARD!r}")
    parser.add_argument("--shards", type=int, default=3,
                        help="number of balanced shards besides p2psdk (default 3)")
    parser.add_argument("--packages-file",
                        help="read the package list from a file ('-' = stdin) "
                             "instead of running 'go list ./...'")
    parser.add_argument("--weights", default=str(WEIGHTS_FILE),
                        help="weights file (default: tests/ci-shard-weights.txt)")
    args = parser.parse_args(argv)

    if args.shards < 1:
        parser.error("--shards must be >= 1")
    result = assign(read_packages(args.packages_file), args.shards,
                    load_weights(args.weights))

    if args.shard == P2P_SHARD:
        selected = result["p2p"]
    else:
        try:
            index = int(args.shard)
        except ValueError:
            parser.error(f"unknown shard {args.shard!r}: use 0..{args.shards - 1} "
                         f"or {P2P_SHARD!r}")
        if not 0 <= index < args.shards:
            parser.error(f"shard index {index} out of range 0..{args.shards - 1}")
        selected = result["shards"][index]

    for pkg in result["unknown"]:
        print(f"::warning::no weight for {pkg}; using default {DEFAULT_WEIGHT}s",
              file=sys.stderr)
    if not selected:
        print(f"shard {args.shard!r} is empty", file=sys.stderr)
    print(" ".join(selected))


if __name__ == "__main__":
    main()
