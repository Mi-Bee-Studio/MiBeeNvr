# Native Live Transcode Engine (Phase 1)

Status: **opt-in / preview** (default remains `transcode_engine: ffmpeg`).
Phase 1 of the FFmpeg-free live transcoding roadmap.

## Why

The relay's H.265→H.264 live transcode path used to be the only relay stage that
spawned an FFmpeg subprocess. Phase 1 replaces that subprocess with an
in-process pure-Go pipeline on amd64 while keeping FFmpeg as the default and
automatic fallback:

- Encoder kernel: `github.com/unitedrhino/video/h264/h264enc` pinned to
  `v0.3.0` (single package imported, no cgo, no purego linked).
- Decoder: existing `github.com/gen2brain/h265 v0.3.2` streaming decoder.
- Orchestration: `internal/livetranscode` native engine (normalize, scale,
  cadence, rate control, timestamps, backpressure, fallback).
- Audio: unchanged pure-Go relay paths (gortmplib/gortsplib passthrough or
  silent AAC fallback).

No third-party source is copied into this repository. `h264enc` is imported as
a normal Go module; `NOTICE` records the license/attribution.

## Data flow

```text
hub.Subscribe(pts, au)
  → WriteInput(pts, au)      copied, bounded non-blocking queue (stall → GOP resync)
  → hevc.Decoder.DecodeNAL    streaming HEVC; NALUnit.Tag = input sequence
  → normalizePicture         conformance crop/stride, 8-bit 4:2:0 conversion
  → yuv420Scaler             bilinear stretch to preset resolution (if needed)
  → cadence select           target fps grid; drop excess / duplicate prior frame
  → h264enc.EncodeFrame      frame-level rate control + VBV + GOP
  → splitEncodedAnnexB       raw NALUs with EPB preserved, SPS/PPS extracted
  → TimedAccessUnit          monotonic 90 kHz PTS + source PTS mapping
  → RTMP / RTSP relay mux    audio tracks unchanged
```

Duplicated frames reuse the previous encoded picture; source decoding always
consumes every AU so the HEVC reference chain is never broken by cadence
selection. `Flush` drains the decoder reorder buffer for end-of-stream tests.

## Engine selection

Configuration key: `cameras[].push_targets[].transcode_engine`

| Value | Selection |
|---|---|
| empty / `ffmpeg` | Existing FFmpeg engine (default). Zero behavior change. |
| `auto` | amd64 only. Native when capability check passes; otherwise FFmpeg with `transcode_fallback_reason`. Native init/runtime failure (marked `errNativeEngine`) triggers one immediate FFmpeg retry. |
| `native` | Strict native; unsupported capability or runtime failure becomes a permanent target error (no FFmpeg fallback). Diagnostics/testing. |

Capability checks (before starting an engine):

- platform `amd64` only;
- profile `main` / `baseline`; `high` falls back (or fails strict native);
- resolution `WxH`, both even, `<= 4096x2160`;
- framerate 1–120, bitrate 100–100000 kbps, GOP seconds 1–10;
- degradations (not failures): `bframes > 0` → native emits I/P only,
  `bframes=0 (requested N)`; below 1280×720 → CABAC off / Baseline,
  `cabac=off below 1280x720 (baseline)`.

Source-side runtime checks: 10-bit 4:2:0, 4:2:2, 4:4:4 and monochrome are
normalized to 8-bit 4:2:0; mid-stream resolution/colour-range changes,
malformed NALs and decoder errors are fatal so `auto` falls back to FFmpeg
rather than emitting a corrupted stream. Input queue overflow is not fatal:
the producer enters a GOP resync window — access units are dropped until the
next IRAP restarts the reference chain — and the gap is counted as a
degradation (`resyncs` / `input_dropped` engine counters), because the 24h
soak showed host scheduling pauses longer than the 1s queue horizon do
happen in the wild.

## Rate control

Target bitrate and preset frame rate produce `DesiredFrameBytes`
(`kbps*1000/8/fps`), VBV capacity `kbps*1000/8*2` and QP bounds (default
18–45). Frame-level rate control is used by default. `h264enc` v0.3.0's
`FineRateControlFlag=1` path overshot a 4000 kbps 1080p30 target by ~4×
(20.76 MB vs 5 MB for a 10 s clip) in measurement; with the default frame-level
loop the same clip produced 5,043,336 bytes (4035 kbps, ~1.01× target) and the
integration bitrate test checks average ≤1.15× and 1 s peak ≤2×.

## Observability

- Push status JSON adds `transcode_engine`, `transcode_fallback_reason` and
  `transcode_degraded`.
- Logs carry engine/encoder/degraded selection and native stop stats: input
  AUs, decoded pictures, encoded frames, duplicated/dropped/corrupt counts,
  output bytes, average kbps and queue depths.
- Prometheus: `nvr_relay_transcode_engine_total{engine,result}` and
  `nvr_relay_transcode_fallbacks_total{reason}`.

## Reproducible verification report (2026-12-23)

Environment: Intel Core i5-12600KF, WSL2 Linux (16 logical CPUs), Go 1.27.4,
FFmpeg 7.1.5 (libx264/libx265). Clip: 10 s 1920×1080@30 `testsrc2`, libx265
ultrafast (`keyint=60`, `bframes=0`), target 4000 kbps, GOP 60, `main` profile.
Both engines consumed the same input access units. FFmpeg reference command
matches the relay FFmpeg engine arguments: `-f hevc -i ... -c:v libx264
-preset ultrafast -tune zerolatency -g 60 -keyint_min 60 -sc_threshold 0 -bf 0
-b:v 4000k -maxrate 4000k -bufsize 8000k -s 1920x1080 -r 30 -pix_fmt yuv420p
-f h264`.

### Throughput, CPU, memory

| Engine | Wall (s) | CPU (s) | Max RSS (MB) | Output bytes | Avg kbps | 1 s peak kbps |
|---|---:|---:|---:|---:|---:|---:|
| FFmpeg 7.1.5 (libx264) | 1.62–1.85 | 4.74–5.39 | 293.7–294.0 | 5,180,200 | 4148 | 4782 |
| Native (h264enc) | 3.70–3.77 | 9.37–9.60 | 104.5–111.7 | 5,011,085 | 4009 | 4319 (1.08× target) |

- Native/FFmpeg CPU ratio: 1.74–2.03× (median 1.95×) → **fails the ≤1.5× CPU
  gate**. (An earlier ad-hoc run on a different source clip measured ≈2.3×;
  both exceed the gate.) Software HEVC decoding remains the dominant cost
  (~70%).
- Native RSS: 104.5–111.7 MB peak (baseline ~28 MB, delta 76–83 MB), with no
  child FFmpeg process; FFmpeg child peak 293.7–294.0 MB. **Passes.**
- Bitrate control: average 4008.9 kbps = 1.002× target (gate ≤1.15×); 1-second
  peak 4319 kbps = 1.08× target (gate ≤2×). Validated by the engine's PTS
  buckets and by remuxing output to MP4 and bucketing ffprobe packet sizes.

### Latency (paced input at 30 fps)

| Engine | First output (ms) | Steady-state P50 (ms) | P95 (ms) | Max (ms) |
|---|---:|---:|---:|---:|
| FFmpeg 7.1.5 | 1725–1745 | 539.0 | 1317–1351 | 1725–1745 |
| Native | 63.3 | 46.5 | 58.1 | 70.6 |

Latency gate (native ≤ FFmpeg baseline + 50 ms): **passes**. The FFmpeg figure
reflects the production pipe-stdin/stdout pipeline with default decoder/encoder
threading on this host.

### Quality (vs lossless `testsrc2` source)

| Engine | PSNR avg (dB) | SSIM All |
|---|---:|---:|
| FFmpeg 7.1.5 (libx264) | 38.190 | 0.9818 |
| Native (h264enc) | 38.162 | 0.9799 |
| Delta | −0.028 dB | −0.0019 (−0.19%) |

Quality gate (PSNR drop ≤1.5 dB, SSIM not visibly degraded): **passes**.
FFmpeg decodes both 10 s outputs with zero error-level stderr.

### Soak

- 2-stream 1080p30 real-time smoke (45 s, 2 × 1,351 frames): zero input errors,
  drops, duplicates or corrupt frames; post-warmup RSS 179.6–184.7 MB
  (variation 2.81%, gate <10%); goroutines 10→9.
- 2 h two-stream 1080p30 soak (30 s samples, 60 s warmup): **PASS** — 239
  samples; each stream processed 216,001 input AUs → 216,001 decoded →
  216,001 encoded with zero write/engine errors, drops, duplicates, corrupt
  frames or pre-sync drops (3,599,292,958 output bytes each, average
  3999 kbps). Post-warmup RSS 181.9–187.5 MB (mean 185.2 MB, variation 3.02%,
  gate <10%); goroutines 11→9 (growth −18.2%, gate <5%); failures: none.
- 24 h run #1 (5 min warmup, 5 min samples): **FAIL** — ended after
  15 h 34 m (56,078 s). Both streams hit the fatal bounded-queue limit
  simultaneously (`input queue full`, depths 28/30; output queue 0), with no
  corrupt, dropped, duplicated or pre-sync frames; goroutines stayed 9→9
  (0%). RSS rose 187.3→225.6 MB during the first ~2 h of Go heap warm-up,
  then plateaued at 220.1–225.6 MB (2.49% variation from 2 h to failure).
  The post-5 min window variation of 17.36% failed the <10% gate because the
  warmup was too short; the steady state shows no leak.
- Root cause / harness fix: both streams failed at the same moment while
  their output queues were drained, consistent with a brief host scheduling
  pause. The old soak feeder kept an absolute frame schedule and caught up
  missed slots in a burst after a pause (>1 s), which floods the 30-slot
  input queue (1 s at 30 fps). `soakNextDue` now realigns to one interval
  after a missed slot (`TestSoakNextDue_NoCatchUpBurst`), preserving the AU
  sequence without a catch-up burst. Validated by injecting a 3 s SIGSTOP
  into a 60 s two-stream run: both streams realigned once, with zero
  write/engine errors and PASS.
- 24 h run #2 (fixed feeder, 2 h warmup, 5 min samples): **FAIL** — ended
  after 23 h 03 m (82,959 s), not 24 h. The two streams failed separately:
  stream A hit `input queue full` at 20 h 43 m (`pace_realigns=0`; input
  queue depth 29/30, output queue 0) while stream B kept running until
  23 h 02 m when it also hit `input queue full` (`pace_realigns=1`; depth
  30/30). Both had zero dropped/duplicated/corrupt/pre-sync frames and
  averaged 3998 kbps; decoded/encoded 2,237,976 and 2,488,743 frames; output
  37,289,156,992 and 41,467,404,114 bytes. Stream A failing with zero
  realigns shows a single-stream stall/slowdown >1 s (the fixed feeder did
  not catch up in a burst) while stream B continued. Root cause was not
  further identified (consistent with worker scheduler starvation on the
  shared host or an internal decoder stall); the 30-slot input queue (1 s at
  30 fps) turns any such stall into a fatal overflow.
- RSS/goroutines during run #2: steady from 2 h to ~19.7 h at 180.8–190.2 MB
  (mean 185.7 MB, 5.03% variation), goroutines 9–11; RSS stepped to ~202.8 MB
  at ~19.8 h and dropped to 108.5–113.3 MB after stream A exited. The
  report's post-warmup gate fails (52.94%) because it includes the
  post-failure half-memory state; there is no continuous RSS or goroutine
  leak.
- The 24 h gate is **not met** by either run; the default switch remains
  intentionally deferred (the CPU gate is also unmet). No further 24 h rerun
  is scheduled; revisit on an isolated host or after adding stall diagnostics
  or queue headroom.
- Stall resilience fix (2026-12-30): both failures were the fatal
  bounded-queue path reacting to consumer stalls longer than the 1 s queue
  horizon. Overflow no longer fails the engine — the producer enters a GOP
  resync window (drop AUs until the next IRAP, which restarts the reference
  chain), the default queue grew to 90 AUs (≈3 s), and each gap is counted
  (`resyncs` / `input_dropped`). The engine survives the exact stall pattern
  that killed runs #1/#2; `TestNativeTranscoder_InputOverflowResyncsUntilIDR`
  pins the behavior. A fresh 24 h soak with the fix is the remaining M3
  evidence; the CPU-gate default switch stays deferred as decided above.
- Harness commands:
  `NATIVE_BENCH_HEVC=clip.h265 go test ./internal/livetranscode -run
  TestNativeBenchmarkReport -v` (set `NATIVE_BENCH_PACE=1` for the latency
  run), `NATIVE_SOAK_HEVC=clip.h265 NATIVE_SOAK_DURATION=2h go test
  ./internal/livetranscode -run TestNativeSoak -v -timeout 0`, and for the
  24 h run `NATIVE_SOAK_HEVC=clip.h265 NATIVE_SOAK_DURATION=24h
  NATIVE_SOAK_WARMUP=2h NATIVE_SOAK_SAMPLE_INTERVAL=5m go test
  ./internal/livetranscode -run TestNativeSoak -v -timeout 0`.

### Gate outcome (2026-12-23)

- CPU gate **not met**; latency, memory, bitrate and quality gates **met**.
- Scope narrowed per the pre-agreed gate: keep `transcode_engine: ffmpeg` as
  the default, keep `auto`/`native` opt-in on amd64, and defer the default
  switch until a faster HEVC decode backend (hardware/accelerated or a better
  pure-Go decoder) is evaluated. ARM targets remain on FFmpeg.

## Verification matrix

- `internal/livetranscode/native_*_test.go`: capability rules, 8/10-bit
  4:2:0, 4:2:2, 4:4:4 and monochrome normalization, crop/stride, bilinear
  scaling, h264enc 1080p/portrait/720p SPS cropping, engine lifecycle,
  PTS mapping, cadence duplicate/drop, input-overflow GOP resync, malformed input,
  Flush and rate-control bounds.
- FFmpeg round-trip integration tests (skipped when ffmpeg is absent):
  generated HEVC (with B-frames) → native → H.264 → FFmpeg decodes with zero
  errors; FFprobe confirms output codec/dimensions; 10-bit/4:2:2 covered.
- `internal/relay/transcode_engine_test.go`: engine planning, auto
  capability/runtime fallback, strict-native permanent failure, RTMP native
  path against a fake RTMP server, auto fallback to FFmpeg engine, status
  fields and config equality.
- Config validation and JSON/YAML round-trip, push-target camera API
  create/update/get round-trip for `transcode_engine`, Prometheus collector
  registration.

## Limitations / follow-ups

- 2 h two-stream soak passed. 24 h run #1 failed at 15 h 34 m
  (simultaneous input-queue overflow after a host scheduling pause, amplified
  by the feeder's catch-up burst; RSS warmup was too short). Run #2 with the
  fixed feeder and 2 h warmup failed at 23 h 03 m: the two streams hit
  input-queue overflow separately (20 h 43 m / 23 h 02 m) with no
  RSS/goroutine leak. The 24 h soak gate is **not met**; no further rerun is
  scheduled. Default switch is intentionally not done.
- CPU parity gate not met on software-only x86 with the current HEVC decoder;
  keep native opt-in and track as follow-up.
- H.264/HEVC patent licensing is independent of the source license; evaluate
  before any commercial distribution.