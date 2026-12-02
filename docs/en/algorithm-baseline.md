# Algorithm baseline and external-adoption gate

Goal: every performance change has a ruler, and every "new algorithm" must pass a gate.

## Baseline snapshots

```bash
make bench            # writes tests/bench/baselines/{normal,tiny}.json (storage + muxer, 20x)
make bench-compare CURRENT=/tmp/current.json   # compares against normal, 15% budget
```

- Baseline JSON is committed as the shared ruler (with `benchtime`), so refreshing it needs a PR note;
- The compare command exits non-zero when ns/op or allocs/op grow or MB/s drops beyond 15% — usable as a merge gate for performance PRs;
- The `internal/merge` benchmarks only generate keyframes with the default `-benchtime=1s` (20x fails with "no keyframe-bearing segments"); run them separately: `--packages ./internal/merge/ --benchtime 1s`.

## Adoption gate (all four)

1. ≥20% improvement on the baseline corpus, or ≥30% fewer false positives;
2. peak RSS growth ≤5%;
3. an A/B switch with a one-step rollback;
4. regression tests for the new path (TDD) while the old path stays green.

Otherwise: record the verdict, do not adopt.

## Quarterly candidate list (tracked in an issue, not in code)

- decode: libde265 SIMD/threaded builds, WebCodecs coverage, faster HEVC wasm;
- detection: lightweight detectors (YOLO / RT-DETR family) on ONNX Runtime Web; ViBe / MOG2 vs the compressed-domain scorer;
- backend: pure-Go H.265 decode, `copy_file_range`/reflink on the merge path, SQLite alternatives (turso);
- engineering: new Go stdlib/GC/scheduler gains.

Cadence: 2026-Q4 is done; **2027-Q1 (the second quarter) is tracked in #1288**, target `tests/bench/reports/2027-Q1.md` before 2027-03-31 with a re-check of the M5/R4S baseline representativeness.

Each quarter produces a report under `tests/bench/reports/YYYY-QN.md` (candidates, method, numbers, verdict; first one: `tests/bench/reports/2026-Q4.md`); an "adopt" verdict must attach the before/after `make bench-compare` output.
