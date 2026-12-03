# Performance baselines

Numbers produced here are **machine-specific**. They exist to answer one
question: "did this change make anything slower?" — nothing more.

## Record a baseline (once per machine)

```bash
make bench                      # writes benchmarks/latest.txt (3 runs per benchmark)
cp benchmarks/latest.txt benchmarks/base.txt
```

Run it on an idle machine. A CI runner is too noisy to be a baseline; this is a
local gate, not a CI gate.

## Compare a change

```bash
make bench                      # after the change
make bench-install              # once: installs benchstat
make bench-compare              # benchstat base.txt latest.txt
```

Paste the `benchstat` table into the PR. A change without a comparison is a
guess, and guesses do not land (see #1232).

## What is covered

| Package | Benchmarks |
|---|---|
| `internal/merge` | segment parse, MP4 merge, large-NAL merge, rolling-merge simulation |
| `internal/storage` | insert / list / count / merge-status updates (temp SQLite DB) |
| `internal/muxer` | MP4 sample write, close |
| `internal/recorder` | Annex-B NALU split, AVCC conversion |

Not covered yet: browser-side WASM decode (measured separately with a real
browser; see the rendering notes in the issue tracker) and end-to-end recording
throughput (belongs to the soak job, #1222).

## Thresholds

- A claimed win needs **≥20%** on its primary metric, or **≥30%** fewer false
  positives for a detection change.
- Memory must not grow by more than **5%** (`-benchmem` B/op or the soak RSS
  check, whichever applies).
- Anything inside ±5% is noise: do not call it a win, do not call it a
  regression, and do not tune a threshold to make it look like one.

## Stability tips

- `BENCH_COUNT=1` for a quick look, default 3 for anything you will quote.
- Close other work first (recording, transcoding, browser tabs).
- Keep the Go version fixed between base and latest; toolchain changes get
  their own baseline.
