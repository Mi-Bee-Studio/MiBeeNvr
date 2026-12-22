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
  → WriteInput(pts, au)      copied, bounded non-blocking queue (overflow = fatal)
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
malformed NALs, decoder errors and input queue overflow are fatal so `auto`
falls back to FFmpeg rather than emitting a corrupted stream.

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

## Measurements (x86_64)

Test clip: 10 s 1920×1080 30 fps `testsrc2`, libx265 ultrafast, 300 frames,
`bframes=0`. Target 4000 kbps, 1920×1080, 30 fps, GOP 60. FFmpeg baseline:
`libx264 -preset ultrafast -tune zerolatency -b:v 4000k -maxrate 4000k
-bufsize 8000k -g 60 -bf 0 -s 1920x1080 -r 30 -f null -`.

### Modern reference: Intel Core i5-12600KF (WSL2, 16 logical CPUs)

| Engine | Wall | Process CPU | Output bytes | Notes |
|---|---:|---:|---:|---|
| FFmpeg 9.1 (libx264 ultrafast) | 2.63–2.93 s | 6.02–6.25 s | — (discarded) | baseline |
| Native (Go 1.27.4, gen2brain/h265 v0.3.2, h264enc v0.3.0) | 4.12–4.23 s | 13.78–14.02 s | 5,043,336 (4035 kbps) | ~72–74 enc fps wall; CPU ≈ 2.3× FFmpeg |

Error-free FFmpeg decode of native output was verified for 1920×1080,
1080×1920 and 1280×720 (SPS cropping for non-16-multiple dimensions), and for
8-bit 4:2:0, 10-bit 4:2:0 and 10-bit 4:2:2 sources.

### Older reference: Intel Core i3-2370M (Debian, 4 logical CPUs)

| Engine | Wall | Process CPU | Notes |
|---|---:|---:|---|
| FFmpeg 7.1.5 (libx264 ultrafast) | 4.8–5.0 s | 13.5–13.7 s | baseline |
| Native | 23.7–24.0 s | 64.3–64.4 s | ~12.6 enc fps; CPU ≈ 4.7× FFmpeg |

The CPU gate for switching the default (single-stream CPU ≤ 1.5× FFmpeg
baseline) is **not met** on these software-only x86 measurements. Profiling
shows HEVC software decoding (`gen2brain/h265`) dominates (~70% of native CPU),
while the pure-Go H.264 encoder is close to libx264 in CPU cost. Consequently
Phase 1 keeps `transcode_engine: ffmpeg` as the default; `auto`/`native` are
opt-in, and ARM SBCs (M5/R4S) remain on FFmpeg. Closing the CPU gap is a
follow-up decision (for example evaluating a faster HEVC decoder backend or
hardware decode), not part of this phase's completion claim.

## Verification matrix

- `internal/livetranscode/native_*_test.go`: capability rules, 8/10-bit
  4:2:0, 4:2:2, 4:4:4 and monochrome normalization, crop/stride, bilinear
  scaling, h264enc 1080p/portrait/720p SPS cropping, engine lifecycle,
  PTS mapping, cadence duplicate/drop, fatal input overflow, malformed input,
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

- 2 h two-stream and 24 h soak gates are not yet satisfied; default switch is
  therefore intentionally not done.
- CPU parity gate not met on software-only x86 with the current HEVC decoder;
  keep native opt-in and track as follow-up.
- H.264/HEVC patent licensing is independent of the source license; evaluate
  before any commercial distribution.
