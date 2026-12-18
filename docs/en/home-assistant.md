# Home Assistant Integration

> Applies to MiBeeNvr v0.16.0 (built-in RTSP output, MQTT triggers and status publishing); the bundled custom integration ships with v0.13.0+; includes compatibility fixes for Home Assistant 2025.12+ / 2026.x

MiBee NVR ships an optional Home Assistant custom integration (Option 0: discovery plus per-camera entities and switches); skipping it is equally viable — the RTSP output, REST API, MQTT trigger, and status publishing capabilities combine into a complete setup. This guide splits the paths by purpose — each can be enabled independently.

## Overview

| Purpose | Path | Dependencies |
|---------|------|--------------|
| All-in-one (discovery + entities + switch) | Bundled custom integration (Option 0) | HACS install (or manual copy) |
| View (H.264/H.265 cameras) | RTSP output + Generic Camera | None (HA native) |
| View (MJPEG/JPEG cameras) | `stream.mjpeg` + MJPEG Camera | None (HA native) |
| Trigger (HA → NVR) | MQTT trigger | MQTT broker |
| State (NVR → HA) | MQTT status publishing (recommended) or REST polling | None / MQTT broker |
| Low-latency view | HACS WebRTC card | HACS |

The simplest combination is "RTSP for viewing + MQTT trigger + MQTT state" — HA-native integrations only.

## Prerequisites

- NVR REST endpoints use the web-login credentials as Basic Auth (except `/api/health`, `/api/events`, and `/api/metrics`, which are public).
- The camera ID is the `id` configured in the NVR (kebab-case, e.g. `front-door`).
- Never hardcode passwords into version-controlled YAML — use HA `secrets`.

## Option 0: Bundled Custom Integration (recommended)

The repository ships a Home Assistant custom integration ([source and entity list](../../deploy/home-assistant/README.md)). Once installed it discovers NVRs on the LAN automatically and creates, per camera:

- **Camera entity** — H.264/H.265 via the NVR's built-in RTSP output (HA `stream`, 1–3 s latency); MJPEG/JPEG cameras via the `stream.mjpeg` passthrough (HA-native MJPEG camera).
- **Binary sensors ×2** — *Connected* (connectivity) and *Recording* (segment writer active).
- **Switch** — toggles the camera's `recording_enabled` flag.

Install via **HACS** (recommended): *HACS → ⋮ → Custom repositories* → add `Mi-Bee-Studio/MiBeeNvr` (category: *Integration*) → download **MiBee NVR** — HACS fetches the flat-root `mibee_nvr.zip` asset from the releases. Restart Home Assistant afterwards.

Manual copy (~1 minute) also works:

```bash
git clone https://github.com/Mi-Bee-Studio/MiBeeNvr.git /tmp/mibee-nvr
mkdir -p <HA-config-dir>/custom_components
cp -r /tmp/mibee-nvr/custom_components/mibee_nvr \
      <HA-config-dir>/custom_components/
```

After restarting Home Assistant: Settings → Devices & Services → Add Integration → **MiBee NVR**. NVRs on the LAN are auto-discovered via `_mibee-nvr._tcp` mDNS; enter the web-login credentials. Credentials, the RTSP port (default `8554`), and the polling interval (default `30 s`) are adjustable in the integration options.

## Option A: RTSP Output + Generic Camera (H.264/H.265 cameras)

The NVR ships a built-in RTSP output server (enabled by default), one pull URL per camera:

```text
rtsp://<NVR-IP>:8554/<camera_id>
```

- H.264/H.265 native distribution only — no transcoding, video only (no audio); **MJPEG/JPEG cameras are not served** — use Option A' instead.
- No authentication by default (open on the LAN); optional username/password:

```yaml
# mibee-nvr.yaml
server:
  rtsp:
    enabled: true
    port: 8554
    username: ""     # optional; with auth set, use rtsp://user:pass@<NVR-IP>:8554/<camera_id>
    password: ""
```

Docker deployments must publish port 8554 (the official compose file already does).

Add one Generic Camera per camera in HA's `configuration.yaml`:

```yaml
camera:
  - platform: generic
    name: "Front Door"
    still_image_url: "http://192.0.2.30:9090/api/cameras/front-door/snapshot"
    stream_source: "rtsp://192.0.2.30:8554/front-door"
    username: admin
    password: "!secret nvr_password"
```

About `still_image_url`:

- `GET /api/cameras/{id}/latest-frame` returns the latest frame directly for JPEG-family cameras (HTTP-JPEG/MJPEG); for H.264/H.265 cameras it returns a decoded JPEG when the optional FFmpeg is installed on the NVR host (~10s cache), and 404 otherwise.
- H.264/H.265 cameras without FFmpeg can use `GET /api/cameras/{id}/snapshot` (proxies the camera's own snapshot URL; requires a device with ONVIF snapshot support) or the vendor's snapshot URL directly.

## Option A': MJPEG/JPEG Cameras (e.g. ESP32 cameras)

MJPEG/JPEG cameras bypass the RTSP output — use HA's native MJPEG Camera against the NVR's MJPEG stream instead:

```yaml
camera:
  - platform: mjpeg
    name: "Yard ESP32"
    mjpeg_url: "http://192.0.2.30:9090/api/cameras/yard-esp32/stream.mjpeg"
    username: admin
    password: "!secret nvr_password"
    verify_ssl: false
```

For a static thumbnail add `still_image_url: "http://.../api/cameras/{id}/latest-frame"` (works for JPEG-family cameras, ETag 304 supported).

## Option B: MQTT Trigger (HA → NVR)

Have the NVR start recording the moment a motion sensor fires. Configure MQTT on the NVR side first (see [MQTT Integration](./mqtt-integration.md)):

```yaml
# mibee-nvr.yaml
mqtt:
  enabled: true
  broker: "tcp://192.0.2.1:1883"
  client_id: "mibee-nvr"
  topic: "mibee"
  username: "mqtt_user"
  password: "mqtt_password"
```

The NVR subscribes to `mibee/trigger/{camera_id}` and supports `record` (start the camera; whether segments are written follows the camera's `recording_enabled` toggle — add a `duration` to open a timed forced-recording window that ignores the toggle), `stop` (stop recording), and `snapshot` (persist a snapshot and publish a `camera.snapshot` event). HA automation example (prefer `duration` on live-only cameras so motion actually lands on disk — see [MQTT Integration](./mqtt-integration.md)):

```yaml
automation:
  - alias: "Record front door on motion"
    trigger:
      - platform: state
        entity_id: binary_sensor.front_door_motion
        to: "on"
    action:
      - service: mqtt.publish
        data:
          topic: "mibee/trigger/front-door"
          payload: '{"action": "record", "duration": "60s"}'
```

## Option C: State Feed (NVR → HA)

### C1: MQTT Status Publishing (recommended)

Two publishing channels (see [MQTT Integration — Status Publishing](./mqtt-integration.md#status-publishing)):

- `{prefix}/health/{camera_id}`: health alerts (connection lost/freeze/restored). Requires `mqtt.enabled: true` plus `health.alerts.mqtt: true`.
- `{prefix}/event/{topic}`: recording and camera events (`segment.completed`, `camera.added`, `camera.quality`, `storage.health.changed`). Requires `mqtt.enabled: true` plus `mqtt.status_events: true`.

HA-side example — update a sensor whenever a recording segment completes:

```yaml
mqtt:
  sensor:
    - name: "Front Door last recording"
      state_topic: "mibee/event/segment.completed"
      value_template: "{{ value_json.camera_id }}"
      json_attributes_topic: "mibee/event/segment.completed"
```

> Note: `segment.completed` is one topic for the whole NVR (cameras are distinguished by the `camera_id` field). To filter per camera, use a condition template on `trigger.payload_json.camera_id` in automations.

### C2: REST Polling (no MQTT needed)

For low-frequency values, poll NVR endpoints with HA's RESTful integration. The per-camera stats endpoint returns `recording_count` and `total_size`:

```yaml
restful:
  - resource: "http://192.0.2.30:9090/api/cameras/front-door/stats"
    username: admin
    password: "!secret nvr_password"
    scan_interval: 60
    sensor:
      - name: "Front Door recording count"
        value_template: "{{ value_json.recording_count }}"
      - name: "Front Door storage used"
        value_template: "{{ value_json.total_size }}"
```

`GET /api/health` (public) can be polled for overall status and the `device_id`.

### C3: SSE Event Stream (requires middleware)

The NVR exposes SSE event streams: `GET /api/events` (whole NVR, public, rate-limited to 60 req/min) and `GET /api/cameras/{id}/events` (per camera, auth required). HA has no native SSE consumer — bridge it via Node-RED or a small script into MQTT. If C1's MQTT status publishing is already enabled, this path is usually unnecessary.

## Option D: Low-Latency View (HACS WebRTC Card)

Generic Camera over RTSP has 1–3 s latency. For sub-second latency install the community card ([AlexxIT/WebRTC](https://github.com/AlexxIT/WebRTC), via HACS):

```yaml
type: custom:webrtc-camera
url: rtsp://192.0.2.30:8554/front-door
muted: true
```

The card runs an embedded go2rtc to convert RTSP→WebRTC (it does not consume the NVR's WHEP endpoint directly) — low latency with audio support. H.264/H.265 cameras only, same as Option A.

## Known Limitations & Security Notes

- RTSP output has no authentication by default — anyone on the LAN can pull streams. Either configure `server.rtsp.username/password` or keep the NVR on a trusted network.
- The MQTT-triggered `snapshot` action persists snapshots to `{storage_root}/snapshots/{camera_id}/` and publishes a `camera.snapshot` event when `mqtt.status_events` is enabled.
- `latest-frame` works directly for JPEG-family cameras; H.264/H.265 cameras need the optional FFmpeg on the NVR host (otherwise use the `snapshot` endpoint or the vendor's snapshot URL).
- Neither the RTSP output nor the WebRTC card covers MJPEG/JPEG cameras (use Option A').
- There is no app-level push-notification loop from NVR to HA; build notification automations in HA (e.g. triggered by the health topic).

## Next Steps

- [MQTT Integration](./mqtt-integration.md) — full reference for triggers and status publishing
- [Configuration Reference](./configuration.md) — all fields including `server.rtsp`, `mqtt`, `health.alerts`
- [API Overview](./api.md) — REST endpoints and authentication
