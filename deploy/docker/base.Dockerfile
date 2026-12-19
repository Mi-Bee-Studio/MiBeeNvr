# MiBee NVR base runtime image — Alpine + FFmpeg + toolchain
#
# This image is built DAILY (cron or manual trigger) via
# .github/workflows/base-image.yml, NOT on every release.
# It eliminates the need for QEMU in the release Docker build.
#
# Contains: su-exec, tzdata, ffmpeg (+ ffprobe), xz
#
# FFmpeg is an OPTIONAL dependency, included here so Docker users get
# out-of-the-box transcoding. The NVR runs fully without it — FFmpeg only
# powers H.265↔H.264 transcoding (storage optimization + live relay transcode).
# All other features (recording, playback, live streaming, timelapse, merge)
# are pure Go and need no external binary.

# alpine:3.24 — latest stable branch, supported to ~2028-06. 3.21 went EOL
# 2026-11: its repos no longer receive security fixes, so the fixable CVEs
# Docker Scout reports on release images (zlib, busybox, …) can never be
# picked up while pinned to it. Major ffmpeg version may differ on this
# branch — smoke-test H.265↔H.264 transcoding after the base rebuild.
FROM alpine:3.24
# `apk upgrade` first: `apk add` alone never touches the packages the alpine
# image already ships (busybox, openssl, zlib — exactly the ones that collect
# CVEs), and that image lags the apk repo by however long since its own build.
# The workflow builds this layer with caching disabled for the same reason: a
# reused layer would silently freeze the package set.
RUN apk upgrade --no-cache && apk add --no-cache su-exec tzdata ffmpeg xz
