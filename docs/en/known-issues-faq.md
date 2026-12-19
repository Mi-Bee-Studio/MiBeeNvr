# Known Issues & Workarounds

This page collects known issues from the **last 3 major version lines** together with workarounds you can apply right away — no need to wait for the next release. See the [Upgrade Guide](upgrade-guide.md) before upgrading.

> Chinese version: `docs/zh/known-issues-faq.md`.

> **Maintenance rule**: this page only keeps entries for the last 3 major version lines. Whenever a new major version ships, drop the oldest line's section and add one for the new line (e.g. when v0.17.0 ships → remove the v0.14 section, add a v0.17 section). Entries marked "fixed in vX.Y.Z" roll off together with their version line.

Currently covering: **v0.16 (v0.16.0 – v0.16.2, latest) · v0.15 (v0.15.0) · v0.14 (v0.14.0 – v0.14.1)**

---

## v0.16 line (v0.16.0 – v0.16.2)

### Editing the Web UI port in Settings does not take effect

- **Affected**: v0.16.2 and earlier. After editing the port there is no save button (the bottom save bar never appears), so the port cannot be changed from the UI.
- **Workaround** (pick one):
  - Docker / NAS (recommended): add `NVR_LISTEN_PORT=9191` to the compose `environment` block and restart the container. Preferred for host-network mode; the env var takes precedence over the config file;
  - Any deployment: edit `server.listen: ":9191"` in `mibee-nvr.yaml`, then restart the service / container;
  - Bridge network: change the left side of the port mapping, e.g. `ports: "8080:9090"`, and use `http://NAS_IP:8080`;
  - Script installs: `install.sh --port 9191`.
- **Fix**: already on main; ships with the next release.

### Correct password rejected after repeated login failures

- **Affected**: all versions. The default brute-force rate limit temporarily rejects an IP after 20 failures per minute — the correct password is also rejected during that window.
- **Workaround**: wait about a minute for the window to clear, then sign in; avoid rapid retries.
- **Fix**: already on main — the next release states the remaining wait explicitly and the login page shows a lockout hint.

### fnOS desktop gateway single sign-on returns 403

- **Affected**: v0.16.0 / v0.16.1. Opening MiBee from the fnOS desktop returns 403 or bounces back to the login page.
- **Workaround**: upgrade to v0.16.2 (fnOS App Center).
- **Fix**: v0.16.2.

### Lists occasionally show stale data

- **Affected**: v0.16.1 and earlier. After a change, lists occasionally show old data until a manual refresh (API responses were browser-cached).
- **Workaround**: force-refresh once with `Ctrl+F5`; or upgrade to v0.16.2.
- **Fix**: v0.16.2.

### GB camera clock drifts from the NVR

- **Affected**: all versions (a GB/T 28181 quirk; older versions are equally affected). Camera timestamps differ from the NVR by tens of seconds and recordings land off-position on the timeline.
- **Explanation & workaround**: the GB standard has no platform-to-device time-sync channel — configure NTP **on the camera** (available in the web admin of Hikvision and similar devices). Since v0.16.2 the settings page shows each camera's clock offset, making it easy to spot which one drifts.

### Switching a Xiaomi camera to H.264

- **Affected**: all versions (Xiaomi cameras). The NVR has no codec-switch control — the codec is decided by the camera's firmware; the NVR probes it automatically and displays/records exactly what the camera sends.
- **Explanation & how-to**: switch it in the **Mi Home app**: camera → top-right Settings → Picture quality / encoding format → choose H.264 (the menu name varies slightly between firmware versions). The NVR picks up the new codec automatically; no NVR-side change is needed. Note that at 4K, H.264 bitrate and storage use are roughly double those of H.265.
- **If you don't want to touch the camera**: watching live in a browser needs no switch — the web UI ships an H.265 software decoder and picks playback protocols automatically; to feed H.264-only downstream devices, edit the camera → push targets → set the transcode policy to "Auto" (transcodes to H.264 in real time on push); to play existing recordings on legacy devices, use Settings → Transcoding to convert them in the background.


### Timezone off by 8 hours: timelapse windows start 08:00 / recording folder names don't match the clock

- **Affected**: all versions. Merge windows align to midnight **in the selected timezone**, and recording folder/file names are bucketed in the **server / container** system timezone; the following two situations make both effectively UTC, which reads as an 8-hour offset in UTC+8 (folder names 8 hours behind / daily timelapse windows 08:00 → next-day 08:00):
  1. The timezone is set to "Server timezone" (follow the system) — that follows the **server / container** system timezone, and Docker containers default to UTC;
  2. The timezone was changed but the service was not restarted — the automatic merge resolves its timezone **at startup**; saving the setting does not re-align running windows.
- **Workaround**:
  1. Settings → General: change the timezone to an explicit `Asia/Shanghai` (do not use "Server timezone"), and save;
  2. Restart the NVR service / container — automatic merges align correctly from the next local midnight, and new recording folders are named in the selected timezone;
  3. Previously merged artifacts are not re-cut automatically: trigger a manual merge per date (the manual merge interprets dates in the currently saved timezone — effective immediately, no restart needed), e.g. `curl -u admin:PASSWORD -X POST "http://NVR_IP:9090/api/timelapse/{CAMERA_ID}/merge?date=2026-12-05"`; delete and re-merge old wrong-boundary artifacts as needed. Existing folder names are not renamed retroactively.
- **Fix**: landed — an explicitly selected timezone now also drives recording folder/file naming from startup (takes effect on restart after saving); automatic schedules hot-swap on save; the fnOS app package follows the host system timezone automatically, so default installs name folders correctly out of the box; the settings page spells out these semantics.

## v0.15 line (v0.15.0)

### Remote access (P2P) occasionally crashes and restarts the service

- **Symptom**: while using remote access the service occasionally crashes and auto-restarts (remote access drops briefly, then recovers).
- **Workaround**: it recovers on its own after the restart; if it happens often, temporarily turn off remote access in the site settings.
- **Fix**: v0.16.0.

### GB camera shows "recording" with no video

- **Symptom**: a GB camera is marked as recording although no media is actually arriving.
- **Workaround**: upgrade to v0.16.0.
- **Fix**: v0.16.0 (a camera is only marked recording once the first media frame arrives; silent sessions show as reconnecting and go through the recovery path).

### The same device appears as two camera entries

- **Symptom**: one physical device shows up twice in the camera list.
- **Workaround**: upgrade to v0.16.0; as a stopgap, archive the duplicate entry.
- **Fix**: v0.16.0.

### Page occasionally stuck on a loading skeleton

- **Symptom**: entering a page for the first time sometimes leaves the loading skeleton stuck forever.
- **Workaround**: refresh the page (F5).
- **Fix**: v0.16.0 (failed route chunks now reload automatically).

### Playback list view and browser AI overlay broken

- **Symptom**: the playback page's list view misbehaves and the browser-side AI overlay does not render.
- **Workaround**: upgrade to v0.16.0.
- **Fix**: v0.16.0.

### Audit log / backup / user management have no UI entry

- **Affected**: v0.15.0 exposes APIs only, with no settings panels.
- **Workaround**: upgrade to v0.16.1 (three management panels added to the settings page).
- **Fix**: v0.16.1.

## v0.14 line (v0.14.0 – v0.14.1)

### Non-admin fnOS accounts bounced from the desktop gateway

- **Symptom**: a non-admin fnOS user entering MiBee from the desktop is bounced right back to the login page.
- **Workaround**: sign in with the admin account; or upgrade to v0.15.0.
- **Fix**: v0.15.0.

### Certain Xiaomi camera models crash the service on connect

- **Symptom**: abnormal short frames from certain Xiaomi models crash the service.
- **Workaround**: upgrade to v0.15.0.
- **Fix**: v0.15.0 (short frames are dropped instead of crashing).

### Saving a camera loses recording tier / pixel gating settings

- **Symptom**: when creating a camera, "recording tier" and "pixel gating" settings are dropped and the audio trigger config is not returned.
- **Workaround**: upgrade to v0.15.0; or re-enter these settings after saving.
- **Fix**: v0.15.0.

### Saving a camera overwrites the global transcode switch

- **Symptom**: saving any camera unexpectedly changes the global transcode switch.
- **Workaround**: upgrade to v0.15.0; or recheck the global transcode setting after saving a camera.
- **Fix**: v0.15.0.

### Home Assistant integration broken on HA 2025.12+

- **Symptom**: after upgrading Home Assistant to 2025.12+, the MiBee integration entities stop working.
- **Workaround**: upgrade to v0.15.0.
- **Fix**: v0.15.0.

### LAN discovery silently fails on some NAS models

- **Symptom**: on some NAS distributions LAN discovery / pairing returns nothing without any error (mDNS registration fails silently).
- **Workaround**: upgrade to v0.15.0; as a stopgap, add the camera by IP.
- **Fix**: v0.15.0.

### Persistent auth failures after a Docker-edition upgrade

- **Symptom**: an individual fnOS user reported persistent "auth failed" after upgrading the Docker edition; reinstalling as the native edition was the workaround (single report, root cause under diagnosis).
- **Workaround**: clear the browser site cache once and sign in again (a stale SPA service worker can keep the upgraded page on an old session); make sure the access path is right (the desktop icon goes through the fnOS gateway, or connect directly on `<address>:9090`). If it still fails, please report where it appears (web login vs camera streaming) plus logs so we can diagnose.
- **Fix**: pending diagnosis.
