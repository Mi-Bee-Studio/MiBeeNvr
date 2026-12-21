# Stats & Settings API

## System Statistics

**Endpoint:** `GET /api/stats`

Get system statistics including storage usage and recording counts.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/stats"
```

**Response:**
```json
{
  "total_bytes": 1073741824,
  "used_bytes": 536870912,
  "recording_count": 1000,
  "camera_count": 4
}
```

## Stats Trends

**Endpoint:** `GET /api/stats/trends`

Get storage usage trends over time.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/stats/trends"
```

**Response:**
```json
{
  "trends": [
    {
      "date": "2024-01-01",
      "total_bytes": 1000000000,
      "used_bytes": 500000000,
      "recording_count": 950
    }
  ]
}
```

## Per-Camera Storage Statistics

**Endpoint:** `GET /api/stats/cameras`

Segment counts and disk usage per camera (the data source of the dashboard's "Storage trend" tab; 2-minute cache).

**Response:**
```json
[
  {
    "camera_id": "front-door",
    "camera_name": "Front Door",
    "archived": false,
    "recordings": 1204,
    "total_bytes": 68945475584
  }
]
```

## Storage Candidates

### List candidates

**Endpoint:** `GET /api/storage/candidates`

**Response:**
```json
{
  "current": "/var/lib/mibee-nvr",
  "candidates": [
    {"path": "/var/lib/mibee-nvr", "label": "current"},
    {"path": "/media/nvr-recordings", "label": "nvr-recordings"}
  ],
  "restart_hint": "Switching applies immediately: new recordings go to the selected location (no restart)",
  "env_managed": false
}
```

> `env_managed=true` means candidates are managed by the deploy platform (e.g. fnOS authorized dirs, injected via `NVR_STORAGE_CANDIDATES`) — manually added paths defer to the platform list after a restart.

### Add a candidate

**Endpoint:** `POST /api/storage/candidates`

**Request Body:**
```json
{"path": "/mnt/newdisk"}
```

**Response (200 OK):** `{"status": "added", "path": "/mnt/newdisk"}`

Validation: the path must be an absolute existing writable directory; the current root and paths in use as per-camera overrides are rejected (400).

### Remove a candidate

**Endpoint:** `DELETE /api/storage/candidates?path=/mnt/newdisk`

**Response:** `{"status": "removed", "path": "/mnt/newdisk"}` (the current root cannot be removed)

## Batch Recording Migration

### One-shot disk swap

**Endpoint:** `POST /api/storage/migrate`

Hot-switches the default storage root + clears all per-camera overrides + enqueues every camera with history (no restart at any point).

**Request Body:**
```json
{"target": "/mnt/newdisk", "delete_source": true}
```

**Response (202 Accepted):**
```json
{
  "status": "updated",
  "target": "/mnt/newdisk",
  "jobs_enqueued": 3
}
```

### Migration status

**Endpoint:** `GET /api/storage/migrate/status`

**Response:**
```json
{
  "state": "running",
  "jobs": [
    {
      "camera_id": "backyard",
      "to_root": "/mnt/newdisk",
      "state": "running",
      "total_files": 1200,
      "done_files": 512,
      "total_bytes": 20971520000,
      "done_bytes": 8928000000
    }
  ]
}
```

Job `state`: `queued` / `running` / `paused` (waiting for the migration window) / `done` / `failed`.

> Per-camera storage roots: see the [Cameras API](cameras.md#per-camera-storage-root); the full picture lives in [Storage Management](../storage-management.md).

## Get Settings

**Endpoint:** `GET /api/settings`

Get current configuration settings.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/settings"
```

**Response:**
```json
{
  "cleanup": {
    "retention_days": 30,
    "check_interval": "1h",
    "disk_threshold_percent": 85
  },
  "webdav": {
    "enabled": true,
    "path_prefix": "/dav",
    "read_write": false
  },
  "auth": {
    "username": "admin",
    "auth_configured": true
  },
  "mibeevision": {
    "api_keys": [
      {
        "name": "vision",
        "prefix": "mbv_1a2b…",
        "revoked": false,
        "last_used": "2026-08-17T02:00:00Z"
      }
    ]
  },
  "timezone": "Local",
  "timezone_display": "CST (UTC+8)",
  "server": {
    "listen": ":9090"
  },
  "gb28181": {
    "enabled": false,
    "sip_listen": ":5060",
    "server_id": "34020000002000000001",
    "realm": "3402000000",
    "password_configured": true,
    "port_range": "30000-30050",
    "allowed_device_ids": [],
    "heartbeat_interval": "60s",
    "catalog_interval": "30m",
    "tcp_mode": false,
    "tcp_framing": "auto",
    "media_transport": "udp",
    "sip_transport": "udp",
    "subscribe_catalog": true,
    "subscribe_alarm": false,
    "subscribe_mobile_position": false,
    "subscribe_expires": "3600s"
  },
  "doorbell": {
    "enabled": true,
    "listen": ":5070",
    "realm": "mibee-nvr",
    "transport": "udp",
    "tls_cert": "",
    "tls_key": "",
    "lan_only": true,
    "ring_timeout": "60s",
    "users": [
      {
        "username": "front-door",
        "name": "Front door",
        "camera_id": "cam-xxxx",
        "secret_configured": true
      }
    ],
    "outbound": {
      "server": "192.0.2.10:5060",
      "username": "nvr",
      "expires": "300s",
      "secret_configured": true
    }
  },
  "dlna": {
    "enabled": false,
    "port": 49152,
    "interfaces": [],
    "friendly_name": ""
  }
}
```

`doorbell` secrets never round-trip: per-user and outbound secrets surface
as `secret_configured` booleans, and `outbound` is `null` when PBX mode is
off.

`mibeevision.api_keys` never returns full secrets (prefix only); `last_used` is the
UTC time that key was last used (minute granularity), omitted when never used.
Unused keys can be bulk-purged with `POST /api/settings/api-keys/cleanup`
(revoked keys plus never-used keys not referenced by a consumer instance;
returns `{"removed": N, "names": [...]}` and takes effect immediately).

## MiBeeVision Integration Status

### Query Vision consumer health

**Endpoint:** `GET /api/vision/status`

Report the health of the external AI processing consumer (MiBeeVision), as shown in
the web UI. Returns `{"enabled": false}` when the integration is not enabled.

**Request:**
```bash
curl -u username:password   "http://localhost:9090/api/vision/status"
```

**Response:**
```json
{
  "enabled": true,
  "healthy": true,
  "device": "jetson-orin",
  "queue_depth": 0,
  "processed": 12841,
  "skip_cameras": [],
  "last_seen": "2026-08-17T12:00:00Z",
  "drops_marked_total": 5,
  "instances": [
    {
      "name": "default",
      "url": "http://127.0.0.1:8080",
      "healthy": true,
      "device": "jetson-orin",
      "queue_depth": 0,
      "processed": 12841,
      "last_seen": "2026-08-17T12:00:00Z",
      "drops_marked_total": 5,
      "push_state": "closed",
      "push_fails": 0
    }
  ]
}
```

Top-level fields keep their single-instance-era shape (the `default` instance);
multi-instance deployments additionally carry an `instances[]` array expanded per
instance (including the push-breaker state `push_state`: `closed` / `open` /
`half-open`, and the consecutive-failure count `push_fails`). `last_seen` is
omitted when no heartbeat has ever been received. The NVR only pushes
video segments to Vision while `healthy` is `true`; after a heartbeat returns, missed
segments are automatically re-pushed as compensation.

### Vision heartbeat

**Endpoint:** `POST /api/vision/heartbeat` (auth required: API key / BasicAuth / session token — the heartbeat carries state writes such as SkipCameras and drops)

The Vision service reports every 30 seconds. Request body:

```json
{
  "status": "ok",
  "device": "jetson-orin",
  "queue_depth": 0,
  "processed_count": 12841
}
```

**Response:**
```json
{
  "ok": true,
  "push_enabled": true
}
```

> Heartbeat v2 adds two optional request blocks: `drops` (a batch drop report; the response carries `ack_drops` to acknowledge consumption, and affected recordings are marked `ai_status=skipped`) and `metrics` (a runtime metrics snapshot, fed into the history ring queried via `GET /api/vision/metrics`).

### Vision Runtime Metrics

**Endpoint:** `GET /api/vision/metrics`

Query the heartbeat history ring (kept in memory, roughly 24 hours at one heartbeat per 30 seconds) for the dashboard trend charts. Returns `{"enabled": false, "points": [], "marked_total": 0}` when the Vision integration is not enabled.

**Query Parameters:**

| Parameter | Type | Required | Description | Example |
|-----------|------|----------|-------------|---------|
| `hours` | integer | No | Lookback window (1–168, default 24; clamped when out of range) | `12` |
| `instance` | string | No | Instance name (for multi-instance deployments; default `default`) | `jetson-orin` |

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/vision/metrics?hours=12"
```

**Response:**
```json
{
  "enabled": true,
  "instance": "default",
  "points": [
    {
      "ts": "2026-08-17T11:30:00Z",
      "queue_depth": 2,
      "processed_count": 12841,
      "dropped_total": 0,
      "decode_workers": 2,
      "workers_busy": 1,
      "events_emitted": 3104
    }
  ],
  "marked_total": 5
}
```

Each entry in `points` is one heartbeat sample; `marked_total` is the number of recordings the instance has marked skipped (`ai_status=skipped`) cumulatively. An unknown instance name yields empty `points`.

## RTSP Output Settings

Switch, port, and credentials for the built-in RTSP output server (`rtsp://<host>:<port>/<camera_id>` pull URLs that third-party platforms use as camera sources).

### Get RTSP Output Settings

**Endpoint:** `GET /api/settings/rtsp-output`

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/settings/rtsp-output"
```

**Response:**
```json
{
  "enabled": true,
  "port": 8554,
  "username": "viewer",
  "password_configured": true
}
```

The password is never returned — only the `password_configured` flag.

### Update RTSP Output Settings

**Endpoint:** `PUT /api/settings/rtsp-output`

All fields are optional; partial updates are supported.

**Request Body:**

| Field | Type | Description |
|-------|------|-------------|
| `enabled` | bool | Enable / disable the RTSP output server (defaults to enabled) |
| `port` | integer | Listen port (1–65535, otherwise 400) |
| `username` | string | Pull-auth username (blank = keep current) |
| `password` | string | Pull-auth password (**blank = keep the current password**; GET never returns it, so the UI round-trips an empty field when unchanged) |
| `clear_credentials` | bool | Wipe username + password in one shot (open access); the `password` field alone cannot express "clear" |

**Request:**
```bash
curl -u username:password \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{
    "enabled": true,
    "port": 8554,
    "username": "viewer",
    "password": "new-secret"
  }' \
  "http://localhost:9090/api/settings/rtsp-output"
```

**Response:**
```json
{
  "status": "updated",
  "restart_required": true
}
```

> The RTSP server reads its config copy at construction, so every change **takes effect after a restart** — the response always carries `restart_required: true` for the UI hint.

## Update Settings

**Endpoint:** `PUT /api/settings`

Update configuration settings.

**Request Body:**
```json
{
  "cleanup": {
    "retention_days": 60,
    "disk_threshold_percent": 90,
    "check_interval": "30m"
  }
}
```

**Request:**
```bash
curl -u username:password \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{
    "cleanup": {
      "retention_days": 60,
      "disk_threshold_percent": 90,
      "check_interval": "30m"
    }
  }' \
  "http://localhost:9090/api/settings"
```

**Response:**
```json
{
  "status": "updated"
}
```

Section-scoped bodies work the same way — every field is optional
(nil = unchanged). The `doorbell` and `dlna` sections follow
partial-PUT semantics with two conventions:

- Blank secrets keep the stored ones (per-user and outbound): the GET never
  returns them, so the UI round-trips empty fields when unchanged.
  `doorbell.users` is replaced as a whole table;
  `doorbell.outbound.enabled: false` removes PBX mode (null on GET).
- Both services snapshot their config at boot, so any change answers
  `{"status": "updated", "restart_required": true}` (same as the RTSP
  output server above).

**Request (doorbell + DLNA example):**
```bash
curl -u username:password \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{
    "doorbell": {
      "enabled": true,
      "listen": ":5070",
      "users": [
        {"username": "front-door", "name": "Front door", "camera_id": "cam-xxxx", "secret": ""}
      ],
      "outbound": {"enabled": false}
    },
    "dlna": {
      "enabled": true,
      "port": 49152,
      "interfaces": ["eth0"],
      "friendly_name": "Home NVR"
    }
  }' \
  "http://localhost:9090/api/settings"
```

## Get Merge Settings

**Endpoint:** `GET /api/settings/merge`

Get global merge settings configuration.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/settings/merge"
```

**Response:**
```json
{
  "enabled": true,
  "check_interval": "1h",
  "window_size": "1h",
  "batch_limit": 200,
  "min_segment_age": "10m",
  "min_segments_to_merge": 3
}
```

## Update Merge Settings

**Endpoint:** `PUT /api/settings/merge`

Update global merge settings.

**Request Body:**
```json
{
  "enabled": true,
  "check_interval": "30m",
  "window_size": "2h",
  "batch_limit": 100,
  "min_segment_age": "15m",
  "min_segments_to_merge": 5
}
```

**Request:**
```bash
curl -u username:password \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{
    "enabled": true,
    "check_interval": "30m",
    "batch_limit": 100
  }' \
  "http://localhost:9090/api/settings/merge"
```

**Response:**
```json
{
  "status": "updated"
}
```

## Streaming & Transcoding Settings API

## Get Streaming Settings

**Endpoint:** `GET /api/settings/streaming`

Get the current streaming configuration including default protocol, WebRTC, FLV, and HLS low-latency settings.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/settings/streaming"
```

**Response:**
```json
{
  "default_protocol": "webrtc",
  "webrtc": {
    "enabled": true,
    "max_viewers": 10,
    "idle_timeout": "5m"
  },
  "flv": {
    "enabled": true,
    "max_viewers": 10,
    "idle_timeout": "5m",
    "gop_cache_size": 25
  },
  "hls": {
    "low_latency": true
  }
}
```

## Update Streaming Settings

**Endpoint:** `PUT /api/settings/streaming`

Update the streaming configuration. All fields are optional for partial updates.

**Request Body:**
```json
{
  "default_protocol": "flv",
  "webrtc": {
    "enabled": true,
    "max_viewers": 5,
    "idle_timeout": "10m"
  },
  "flv": {
    "enabled": true,
    "max_viewers": 5,
    "idle_timeout": "10m",
    "gop_cache_size": 50
  },
  "hls": {
    "low_latency": false
  }
}
```

**Request:**
```bash
curl -u username:password \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{
    "default_protocol": "flv",
    "webrtc": {
      "max_viewers": 5
    }
  }' \
  "http://localhost:9090/api/settings/streaming"
```

**Response:**
```json
{
  "status": "updated"
}
```

## Get Transcoding Settings

**Endpoint:** `GET /api/settings/transcoding`

Get the global transcoding configuration.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/settings/transcoding"
```

**Response:**
```json
{
  "enabled": true,
  "max_workers": 2
}
```

## Update Transcoding Settings

**Endpoint:** `PUT /api/settings/transcoding`

Update the global transcoding configuration.

**Request Body:**
```json
{
  "enabled": true,
  "max_workers": 2
}
```

**Request:**
```bash
curl -u username:password \
  -X PUT \
  -H "Content-Type: application/json" \
  -d '{
    "enabled": true,
    "max_workers": 2
  }' \
  "http://localhost:9090/api/settings/transcoding"
```

**Response:**
```json
{
  "status": "updated"
}
```
