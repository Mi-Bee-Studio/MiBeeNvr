# Clip editing and share links

The playback page's "Clip & share" cuts a short MP4 and mints a **login-free** short link — handy for sending 20 seconds of a doorway or 3 minutes of a garage to someone else.

## Capabilities

- **Pure-Go remux** (reuses the merge/mediaprobe sample tables); no FFmpeg, no re-encoding;
- H.264 / H.265 only; MJPEG/AVI is rejected with a clear message;
- **Keyframe alignment**: a start that is not an IDR snaps back to the nearest one (`actual_start_ms` reports the real start) so players never show black;
- The playback timeline supports direct selection: click "Select range", drag a wall-clock span, then "Create from selection" (no dialog first); on the day scale one pixel is about a minute, so use the dialog ruler for finer trims;
- **Cross-recording ranges** (wall clock) are supported: `{"camera_id":"…","start_at":"2026-12-02T10:00:03Z","end_at":"…"}` trims each overlapping recording and concatenates them; gaps are skipped, and one range is capped at 10 minutes;
- Files land in `<data>/clips/` and are pruned after 24 h; tokens are decoupled from files and can carry an expiry and a download cap.

## API

```bash
# 1) create (async, 202)
curl -u admin:password -X POST http://<nvr-host>:9090/api/clips -H 'Content-Type: application/json' \
  -d '{"recording_id":"<id>","start_ms":10000,"end_ms":40000}'

# 2) poll
curl -u admin:password http://<nvr-host>:9090/api/clips/<clip_id>

# 3) mint a share link (ttl_seconds optional; max_downloads=0 means unlimited)
curl -u admin:password -X POST http://<nvr-host>:9090/api/clips/<clip_id>/share \
  -H 'Content-Type: application/json' -d '{"ttl_seconds":86400,"max_downloads":0}'
```

- `GET /c/<token>` → 302 to the download (browsers play/download it without a login);
- `GET /api/clips/download?token=…` supports Range; expired, exhausted or deleted tokens return **410**;
- Tokens are 128-bit random values; URLs never expose real recording IDs.

## Known limits

- The dialog supports **timeline drag selection** (handles + highlight); numeric inputs remain for precision/accessibility;
- Audio is trimmed by sample time; some G.711 cameras may show a sub-0.5 s seam;
- Parameter sets (SPS/PPS) come from the source's first samples; an in-range parameter change is rejected by merge with an error;
- Share links are **public surface**: default 24 h; set `ttl_seconds` and `max_downloads` for sensitive footage.
- The share dialog can render the link as a **QR code** — face-to-face sharing: the other phone scans and watches, no app needed.

### Cross-recording (wall clock)

```bash
curl -u admin:password -X POST http://<nvr-host>:9090/api/clips -H 'Content-Type: application/json' \
  -d '{"camera_id":"<cam>","start_at":"2026-12-02T10:00:03Z","end_at":"2026-12-02T10:00:43Z"}'
```

Same `{clip_id,status}` response; only the first part is keyframe-aligned, later parts are whole segments, and codec/parameter-set mismatches fail explicitly.
