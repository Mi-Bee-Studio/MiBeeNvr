# Configuration Reference

> Applies to MiBeeNvr v0.17.0

MiBee NVR uses a YAML configuration file to control all aspects of its operation. Below is a comprehensive reference of all available options, their defaults, and usage examples.

![General settings page](images/settings-general.webp)

## Configuration File Structure

```yaml
server:
  listen: ":9090"
storage:
  root_dir: "/var/lib/mibee-nvr"
  segment_duration: "30s"
  # remote:                        # S3-compatible object-storage offload (#874)
  #   enabled: false               # see "Object-Storage Offload" (storage-offload.md)
auth:
  username: "admin"
  password_hash: ""
  password: ""
  local_bypass: false             # Skip login for browsers on the NVR host machine (localhost) (default off)
cameras:
  - id: "cam1"
    name: "Camera Name"
    protocol: "rtsp"
    encoding: "h264"
    url: "rtsp://..."
    recording_enabled: true       # false = live-only (no segments written); replaced the old non-existent `enabled` key
    audio_enabled: false
    onvif_endpoint: ""           # ONVIF specific
    profile_token: ""            # ONVIF specific  
    stream_encoding: ""          # ONVIF auto-detect (H264/H265)
    sub_stream_url: "rtsp://..."  # Sub-stream for live preview
    snapshot_url: "http://..."    # JPEG snapshot for thumbnails
    sample_interval: 1            # MJPEG frame sampling
    hls_max_fps: 0               # HLS frame rate limit
    vendor: ""                   # Xiaomi transport vendor
    did: ""                      # Xiaomi device ID
    frame_watchdog_timeout: "30s" # Per-camera frame watchdog
    merge:                       # Per-camera merge overrides
      enabled: false
      check_interval: "1h"
      window_size: "1h"
      batch_limit: 150
      min_segment_age: "5m"
      min_segments_to_merge: 2
    transcoding:                 # Per-camera transcoding overrides
      enabled: false
      target_codec: "h264"
      preset: "ultrafast"
      bitrate: "2M"
    timelapse:                   # Per-camera timelapse recording
      enabled: false
      interval: "30s"
      delete_original: false
    health_overrides:            # Per-camera health threshold overrides
      min_fps: 10
      offline_threshold: "15s"
recording:
  default_enabled: true          # Global gate for cameras without explicit recording_enabled (nil = record)
cleanup:
  retention_days: 30
  check_interval: "1h"
  disk_threshold_percent: 85
merge:
  enabled: false
  check_interval: "1h"
  window_size: "1h"
  batch_limit: 200
  min_segment_age: "10m"
  min_segments_to_merge: 3
  rolling_bucket_retain: 2       # buckets kept per camera, keyed by parameter set (#764)
  rolling_bucket_idle_ttl: "10m" # finalize a bucket with no append for this long; "0" disables
  rolling_fragment_hold_s: 300    # batch <30s fragments into ONE fold (#852); 0 = off
  rolling_append_bucket: false    # sequential-append bucket (#853, experimental); default off
memory:
  soft_limit_bytes: 0             # GOMEMLIMIT override; 0 = auto heuristic (#756)
  disable_auto_limit: false
  auto_physical_percent: 45
  auto_cap_bytes: 1073741824      # 1GiB
  auto_cgroup_percent: 80
io:
  budget_bytes_per_sec: 0         # Background I/O token bucket; 0 = off (#751)
  delete_unlinks_per_sec: 200     # Metadata-storm guardrail (active when budgeting)
  recording_writes_budgeted: false # Gray switch (#886)
  playback_reads_budgeted: false  # Gray switch (#886)
ftp:
  enabled: true
  port: 2121
  passive_port_range: "2122-2140"
  username: ""                    # Dedicated FTP credentials (#879); empty = admin fallback
  password: ""
mqtt:
  enabled: false
  broker: "tcp://localhost:1883"
  topic: "mibee"
  client_id: "mibee-nvr"
  username: ""
  password: ""
webdav:
  enabled: true
  path_prefix: "/dav"
  read_write: false
hls:
  write_buffer_size: 100         # Async frame buffer per stream
  segment_max_size_mb: 10        # HLS segment max size in MB
  segment_count: 7               # Segments per stream (range: 3-10)
  max_streams: 4                 # Max concurrent streams (range: 1-20, RPi constraint: 4)
  low_latency: true              # Low-Latency HLS, on by default; false = classic segment playlists
  part_min_duration: "200ms"     # LL-HLS partial segment duration
xiaomi:
  user_id: ""                    # Xiaomi account user ID (from auth response)
  token: ""                      # Xiaomi passToken for API access
  region: "cn"                   # Region code: cn, sg, de, etc.
observability:
  log_level: "info"              # Log level: debug, info, warn, error
  log_format: "text"             # Log format: json or text
  stdlog_throttle: "10s"         # Rate-limit interval for third-party stdlib-log noise ("off" disables)
  enable_pprof: false            # Enable pprof debug endpoints
  tracing:                       # OpenTelemetry distributed tracing (off by default)
    enabled: false
    endpoint: ""                 # OTLP trace ingest, e.g. http://collector:4318/v1/traces
    sample_ratio: 0.1            # Head-sampling ratio (0-1, default 0.1)
streaming:
  webrtc:
    enabled: true
    max_viewers: 2               # Range: 1-10
    idle_timeout: "60s"
  flv:
    enabled: true
    max_viewers: 10              # Range: 1-50
    idle_timeout: "60s"
    gop_cache_size: 1
websocket:
  max_viewers: 10
  write_buf_size: 100
  idle_timeout: 60s
health:
  enabled: false
  events_retention: "720h"       # 30 days
  events_max_count: 10000        # max retained health events
  alerts:
    cooldown: "5m"
    mqtt: false
  layer1:
    offline_threshold: "30s"
  layer2:
    bitrate_change_threshold: 0.5
    min_fps: 5
    max_idr_interval: "60s"
  layer2_5:
    freeze_timeout: "10s"
  auto_remediation:
    enabled: false
    max_restarts_per_hour: 3
    cooldown_minutes: 5
    blacklist_hours: 1
    global_max_per_min: 10
remote_log:
  enabled: false
  endpoint: ""                   # VictoriaLogs URL when enabled
  format: "jsonline"             # jsonline, loki or otlp
transcoding:
  enabled: false
  max_workers: 1                 # Range: 1-4
  job_timeout: "30m"
  history_retention: "168h"      # 7 days
  min_segment_duration_s: 0      # Skip auto-enqueue below this floor; 0 = off (#848)
  download_mirror: ""            # FFmpeg static-build mirror base URL
ai:
  model_url: "/models/yolo11n.onnx" # Browser-side ONNX Runtime Web model
  frame_skip_rate: 10
  confidence_threshold: 0.5
rtmp:
  enabled: false
  port: 1935
  # stream_keys:                  # Map camera_id to stream key
  #   cam1: "my-stream-key"
srt:
  enabled: false
  port: 9000
  # streams:                      # SRT stream mappings
  #   - camera_id: "cam1"
  #     mode: "listener"
metrics_auth:
  username: ""
  password: ""
update:
  enabled: true                  # In-app version check (sensing only)
  channel: "stable"
  check_interval: "1h"
  auto_apply: false              # Bare-metal systemd only; desktop/Docker never self-update
version: "1.0"
```

## Server Configuration

### `server.listen`
- **Type**: string
- **Default**: `":9090"`
- **Description**: The address and port for the web server to listen on
- **Example**: `":8080"` or `"192.168.1.100:9090"`
- **Env override**: The `NVR_LISTEN_PORT` environment variable overrides the port portion at startup (e.g. `NVR_LISTEN_PORT=8080`). Useful for NAS host-networking deployments where you can't edit the config file. You can also set it via `install.sh --port <port>` or the Web UI Settings page.
- **Host override**: `NVR_LISTEN_HOST` replaces the host part (e.g. `0.0.0.0` to bind IPv4 only, `::` for IPv6). The fnOS package sets `0.0.0.0` unless public IPv6 is enabled in the install wizard. The same host applies to the RTSP-output and FTP listeners.

### `server.tls_listen` / `server.cert_file` / `server.key_file`
- **Type**: string
- **Default**: `tls_listen` empty — no HTTPS listener (plain HTTP only)
- **Description**: An additional HTTPS listener that runs alongside `server.listen` (the plaintext port stays open, so HTTPS can be added or removed at any time). All three keys must be set together: `tls_listen` (e.g. `":9443"`) plus a PEM `cert_file` (use `fullchain` for CA-issued certificates, including intermediates) and `key_file`. Setting only `tls_listen` fails startup validation. Serving the UI over HTTPS makes it a **secure context**, which enables WebCodecs hardware decoding (4K / H.265 stops degrading to one frame per GOP), `getUserMedia` (two-way audio, doorbell calls) and Service Workers. Certificates **hot-reload per handshake** — renewals and in-app self-signed generation take effect without a restart. Not needed when a reverse proxy terminates TLS.
- **Example**: self-signed generation, client trust and proxy configuration: [HTTPS Deployment](https.md)

### `server.device_id` / `server.device_name`
- **Type**: string
- **Default**: `device_id` is generated automatically on first start (UUIDv4, persisted); `device_name` defaults to the system hostname
- **Description**: Stable LAN identity exposed by `GET /api/health` so clients (e.g. mobile apps) can anchor on an ID instead of a changeable IP. Both are optional; an explicit `device_name` overrides the hostname.
- **Example**: `device_name: "garage-nvr"`

### `server.discovery.mdns.enabled` / `server.discovery.udp.*`
- **Type**: bool / (bool, int)
- **Default**: both `true`; UDP port `49090`
- **Description**: LAN self-announcement. mDNS/DNS-SD registers the `_mibee-nvr._tcp` service; the UDP responder answers `MIBEE-NVR-DISCv1?` broadcast probes with a JSON identity payload (covers multicast-restricted Wi-Fi). Bind failures are logged, never fatal.

### `server.rtsp.enabled` / `server.rtsp.port`
- **Type**: bool / int
- **Default**: `true` / `8554`
- **Description**: Built-in RTSP output server — every camera gets a stable pull URL `rtsp://<NVR-IP>:8554/<camera_id>` that third-party platforms (e.g. Synology Surveillance Station) can use directly as a camera source. H.264/H.265 served natively (no transcoding, video only; MJPEG/JPEG cameras are not served). Credentials optional (`username`/`password`; empty = open on the LAN; setting both enables Basic/Digest auth — URL becomes `rtsp://user:pass@<NVR-IP>:8554/<camera_id>`). Docker deployments must publish the port (`-p 8554:8554`); a bind failure only logs an error — the rest of the NVR keeps working. See [Home Assistant Integration](./home-assistant.md).
- **See**: [Sub-streams · RTSP output](sub-stream.md#rtsp-output-third-party-platforms)

### `server.substream.idle_timeout_s` / `server.substream.ready_timeout_s`
- **Type**: int / int
- **Default**: `30` / `8`
- **Description**: On-demand sub-stream pull parameters — `idle_timeout_s` is how long an idle pull stays warm before recycling; `ready_timeout_s` is how long a `quality=sub` request waits for first video. See [Sub-streams](sub-stream.md).

### `server.unix_socket`
- **Type**: string
- **Default**: empty (no Unix socket listener)
- **Description**: Unix domain socket listener path for the fnOS gateway deployment topology. The gateway process validates its own login session, then forwards authenticated requests to this socket with trusted `X-Trim-*` user headers; the gateway-auth middleware is mounted ONLY on this listener, so those headers are ignored on the TCP port. Overridable via `NVR_UNIX_SOCKET`
- **Example**: `"/run/mibee-nvr/nvr.sock"`

### `server.base_path`
- **Type**: string
- **Default**: empty (served at `/`)
- **Description**: URL prefix for reverse-proxy/gateway sub-path deployments (e.g. the fnOS app center's `/app/mibee-nvr`). Request paths carrying the prefix are stripped before routing; the prefix is also injected into `index.html` so the SPA can build absolute URLs (assets, API, stream endpoints). Overridable via `NVR_BASE_PATH`
- **Example**: `"/app/mibee-nvr"`

## Storage Configuration

The `storage.remote` block uploads merged recordings to an S3-compatible object store (MinIO / AWS S3 / R2 / B2 / OSS) as a background side channel, with verified local eviction and remote playback. See [Object-Storage Offload](./storage-offload.md) for the full guide.

### `storage.root_dir`
- **Type**: string
- **Default**: `/var/lib/mibee-nvr` (binary) or `/data` (Docker)
- **Description**: Root directory for storing recordings, database, and temporary files. All camera recordings are stored under `{root_dir}/{camera_id}/`.
- **Docker**: When running in Docker, this is set via the `NVR_DATA_DIR` environment variable. The volume mount and `NVR_DATA_DIR` must match.
- **Binary**: Can be set via `--data-dir` flag with `mibee-nvr init`, or directly in the YAML config.
- **Example**: `/var/lib/mibee-nvr`, `/mnt/external/nvr`, `/data`

### `storage.segment_duration`
- **Type**: string
- **Default**: `"30s"`
- **Description**: Duration of video segments (memory intensive)
- **Important**: Each segment holds all video data in RAM until completion
- **Rollover**: H.264/H.265 RTSP and ONVIF cameras close a segment at the first keyframe after this duration, so the next segment starts on that keyframe with no gap; a segment is therefore up to one GOP longer than configured. A stream that sends no keyframe for twice this duration is cut there anyway.
- **Memory Usage**:
  - 30s segments: ~15-20MB per segment
  - 60s segments: ~30-40MB per segment
  - 120s segments: ~60-80MB per segment
- **Platform-aware cap (auto-applied at startup)**: to keep the MP4 muxer's RAM usage safe, the configured value is clamped based on available RAM:
  - **≤2 GB available RAM** (e.g. Raspberry Pi 3B): capped at **30s**
  - **>2 GB available RAM** (e.g. Banana Pi M5, x86): up to **2m** (120s), which halves the fragment count rolling merge must process
  - Values above the platform cap are **silently clamped** with a warning in the logs (they do not fail startup). On non-Linux hosts or if `/proc/meminfo` cannot be read, the conservative 30s cap applies.

### `storage.durability`
- **Type**: string
- **Default**: `""` (= `strict`)
- **Values**:
  - `strict` (default) — every raw segment finalize performs an explicit `fsync` before the temp→final rename. Strongest crash guarantee: after a power loss, everything the NVR acknowledged exists on media.
  - `relaxed` — raw segments skip the proactive `fsync` and rely on the filesystem's commit interval (typically 5s on ext4). The temp→final **rename stays atomic**: a crash leaves either the complete pre-crash bytes or no final file — never a truncated/half segment. The trade-off: the last seconds (~up to 1 minute) of raw rolling footage may be lost on power loss.
- **Always strict regardless of tier**: merged recordings, timelapse products, the database (WAL+NORMAL) and config writes — long-term assets keep their fsync.
- **Who benefits**: flash boards (SD/eMMC) where per-segment fsync is both a latency spike and write-amplification source (~26 fsync/min at 13 cameras × 30s segments); HDD arrays recording continuously.
- **Example**: `durability: "relaxed"` under the `storage:` section.
### `storage.prealloc_enabled`
- **Type**: boolean
- **Default**: `true` (leaving it unset counts as enabled)
- **Description**: whole-segment preallocation (fallocate) — the previous segment's final size estimates this one, reserved up front as one contiguous extent. This removes per-append inode metadata transactions, cuts write amplification on SD/eMMC, and improves merge/playback read locality. The reservation is a hint, not a bound — writes past it grow the file normally; filesystems without fallocate degrade to plain append writes. `false` restores pure append-write growth (takes effect after restart)
- **Example**: `true`, `false`

### `storage.prealloc_headroom_percent`
- **Type**: int
- **Default**: `10`
- **Description**: growth margin over the previous segment's size (absorbs bitrate drift without re-growing mid-segment); range 0–400
- **Example**: `10`, `25`

### `storage.prealloc_min_bytes`
- **Type**: int
- **Default**: `4194304` (4MiB)
- **Description**: preallocation floor — segments whose predecessor was smaller than this skip preallocation (tiny segments don't churn extents enough to matter); must not exceed `prealloc_max_bytes`
- **Example**: `4194304`

### `storage.prealloc_max_bytes`
- **Type**: int
- **Default**: `536870912` (512MiB)
- **Description**: per-segment reservation cap so a pathological segment cannot reserve absurd space for its successors
- **Example**: `536870912`

### `storage.segment_duration_warn_below`
- **Type**: string
- **Default**: `"60s"`
- **Description**: Short-rotation guard warning threshold (#758) — when the global `segment_duration` is below this value and a continuous-mode camera lacks a per-camera override, startup/validation emit a warning (`mibee-nvr validate-config` shows it too). Set `"0s"` to disable.
- **Example**: `"60s"`, `"0s"`

#### Rotation cadence is an I/O switch

Every rotation pays a fixed metadata cost — segment create, temp→final
rename, fsync, and two DB rows. The shorter the global duration, the more
often EVERY camera pays it: at 30s a 13-camera fleet rotates ~26
times/minute; at 120s, ~6.5. For continuous recording prefer **60–120s
globally**; when a single camera genuinely needs short rotation (e.g.
high-time-resolution timelapse sampling), give it a **per-camera override**
instead of shortening the global:

```yaml
storage:
  segment_duration: "120s"
cameras:
  - id: timelapse-cam
    segment_duration: "15s"   # this camera only (#758)
```

A `config.Validate()` warning fires when the global value is below 60s and
at least one continuous-mode camera has no override — `mibee-nvr
validate-config` surfaces it too.

> For systematic storage & memory tuning (fsync durability tiers, preallocation, GOMEMLIMIT, background I/O budgeting) see [Performance Tuning](performance.md).

### `storage.periodic_temp_grace_s`
- **Type**: integer
- **Optional**: Yes
- **Default**: `86400` (24h)
- **Description**: Startup-sweep grace period for periodic-merge temp directories (`periodic_extract_*` / `periodic_go_merge_*` under `<root>/periodic-merge/tmp`). Crashed or Ctrl-C'd merges leak these dirs (the happy path cleans via defer); sweeps at startup and at each merge run reclaim leftovers older than the grace. **Setting it too small risks deleting a LIVE merge's inputs** — on slow ARM + USB HDD a natural-day window merge can run for hours, so the grace must exceed your longest merge; too large leaks longer. Global key (the tmp dir is shared across cameras).
- **Example**: `86400`, `172800`

### `storage.db_path`
- **Type**: string
- **Optional**: yes
- **Default**: `mibee-nvr.db` in the data directory
- **Description**: SQLite database location. **Decoupled from the recording root** — switching `root_dir` / migrating recordings never moves the database (auto-pinned on bare-metal first boot, preventing an empty-DB foot-gun after a root switch). Docker deployments pin it to `NVR_DATA_DIR`.
- **Generally leave unset**.

### `storage.camera_roots`
- **Type**: map (cameraID → path)
- **Optional**: yes
- **Description**: Per-camera recording-root overrides — mapped cameras record to the given directory, the rest to the default root. **Hot for new segments**; history moves via the background migrator. Also manageable at runtime via API / Web UI (see [Storage Management](storage-management.md)).
- **Example**: `backyard: "/mnt/bigdisk/recordings"`

### `storage.migration_rate_mb` / `storage.migration_window`
- **Type**: int / string
- **Default**: `15` / empty (always)
- **Description**: The background migrator's copy rate cap (MB/s — never competes with recording IO) and its local-time window (e.g. `"22:00-06:00"`; empty = always, rate-limited).
- **RPi Constraint**: Maximum 30 seconds on Raspberry Pi 3B
- **Example**: `"30s"`, `"1m"`, `"5m"`

## Remote Object-Storage Offload

`storage.remote` offloads merged recordings to an S3-compatible object store (AWS S3 / MinIO / Cloudflare R2 / B2 / OSS / COS) — local recording keeps working unchanged; uploads run asynchronously after a merge completes, and local copies can be evicted after verified upload. The whole subsystem (client, uploader, evict CLI) is inert unless `enabled`. See [Object-Storage Offload](storage-offload.md) for the full guide.

### `storage.remote.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable the S3 offload subsystem. When enabled, `endpoint_url`, `bucket`, `access_key_id` and `secret_access_key` are required (validation fails otherwise).

### `storage.remote.endpoint_url`
- **Type**: string
- **Required**: Yes (when enabled)
- **Description**: S3 API endpoint URL, e.g. `"https://s3.example.com"`. Every supported target has one — there is no AWS-default resolution.

### `storage.remote.region`
- **Type**: string
- **Default**: `"auto"`
- **Description**: S3 region. `"auto"` works for R2/MinIO and most S3-compatible stores.

### `storage.remote.bucket`
- **Type**: string
- **Required**: Yes (when enabled)
- **Description**: Target bucket name.

### `storage.remote.path_style`
- **Type**: boolean
- **Default**: `true`
- **Description**: Path-style addressing (`<endpoint>/<bucket>/<key>`), required by MinIO and most self-hosted stores. AWS with virtual-hosted buckets sets it `false`.

### `storage.remote.access_key_id` / `storage.remote.secret_access_key`
- **Type**: string
- **Required**: Yes (when enabled)
- **Description**: Static S3 credentials. Both support `${VAR}` environment-variable references (expanded when the client is constructed — the in-memory config keeps the literal `${S3_ACCESS_KEY}` so a Settings-UI save round-trips the reference instead of writing the plaintext secret to disk; unset variables expand to empty and fail validation loudly). `secret_access_key` is additionally auto-encrypted at rest when `NVR_ENCRYPTION_KEY` is set (`${VAR}` references are never encrypted).
- **Example**: `"${S3_ACCESS_KEY_ID}"`, `"${S3_SECRET_ACCESS_KEY}"`

### `storage.remote.prefix`
- **Type**: string
- **Default**: `"recordings"`
- **Description**: Object-key root for all uploaded objects (`<prefix>/<camera>/<date>/<id>.<ext>`).

### `storage.remote.upload.max_concurrency`
- **Type**: integer
- **Default**: `1`
- **Range**: 1-8 (0 = default 1)
- **Description**: Bound on parallel PUTs. Home uplinks are the bottleneck, not CPU.

### `storage.remote.upload.scan_interval_s`
- **Type**: integer
- **Default**: `60`
- **Range**: 0-3600 (0 = default 60)
- **Description**: Discovery sweep cadence for upload candidates.

### `storage.remote.upload.min_age_s`
- **Type**: integer
- **Default**: `900` (15m)
- **Range**: 60-86400
- **Description**: How long a merged recording must have been closed (`ended_at`) before it is eligible for upload — covers the rolling-merge debounce + backfill latency so a still-growing window bucket is never uploaded; a late append that still slips through is caught by the stale-requeue check (file size vs uploaded size).

### `storage.remote.upload.backlog_limit`
- **Type**: integer
- **Default**: `5000`
- **Description**: Cap on pending+uploading outbox rows. When upstream bandwidth can't keep up with production, enqueueing stops and warns instead of silently queueing forever. `0` = unlimited.

### `storage.remote.evict.after_days`
- **Type**: integer
- **Default**: `0`
- **Description**: Days to keep the local file after upload confirmation before auto-eviction. `0` = upload-only, never evict (the manual `mibee-nvr offload evict` CLI is the batch-1 path).

## Memory Configuration

GOMEMLIMIT auto-heuristics (#756) — the heap ceiling is derived from the deployment environment. Every value is operator-tunable; wiring code reads concrete config values only.

### `memory.soft_limit_bytes`
- **Type**: integer
- **Default**: `0` (automatic heuristic)
- **Description**: Overrides the automatic GOMEMLIMIT computation with an explicit value. Must be at least 64MiB when set — below that the Go runtime itself would thrash. The native `GOMEMLIMIT` env var always wins over everything.
- **Example**: `536870912` (512MiB)

### `memory.disable_auto_limit`
- **Type**: boolean
- **Default**: `false`
- **Description**: Turns the automatic GOMEMLIMIT heuristic off, restoring the Go runtime default.

### `memory.auto_physical_percent`
- **Type**: integer
- **Default**: `45`
- **Description**: On bare metal, the share (as % of physical RAM) used to derive the heap ceiling

### `memory.auto_cap_bytes`
- **Type**: integer
- **Default**: `1073741824` (1GiB)
- **Description**: Cap (bytes) for the physical-RAM derivation path on big hosts

### `memory.auto_cgroup_percent`
- **Type**: integer
- **Default**: `80`
- **Description**: When running under a cgroup memory ceiling (container deployments: fnOS/Docker), the share (as %) taken from the cgroup ceiling

## IO Configuration

Background jobs (segment merge, cleanup/repair deletes, timelapse frame extraction) share one kernel I/O queue with foreground work (recording writes, API file serving, SQLite); by default they compete as equals, which on busy media starves the foreground into multi-second stalls. A configured byte budget paces them instead. See [Performance Tuning](performance.md) for systematic guidance.

### `io.budget_bytes_per_sec`
- **Type**: integer (bytes/sec)
- **Default**: `0` (budgeting disabled — identical to previous releases)
- **Description**: Shared token-bucket rate for background I/O. A sensible deployment value is ~25% of the storage medium's sequential write throughput (e.g. 8-16 MiB/s for a slow SD card, 40-60 MiB/s for a HDD on USB).
- **Example**: `12582912` (12 MiB/s)

### `io.budget_burst_bytes`
- **Type**: integer (bytes)
- **Default**: `0` → one second of `budget_bytes_per_sec`
- **Description**: Token-bucket burst capacity — the maximum bytes a single burst can consume without waiting.

### `io.delete_unlinks_per_sec`
- **Type**: integer
- **Default**: `0` → `200` (applied when a budget is configured)
- **Description**: Cap on recursive frame-tree (MJPEG/timelapse) unlinks per second while the I/O budget is enabled (#755) — a metadata-storm guardrail so the ext4 journal (jbd2) cannot saturate and self-sustain after the deleting process exits. Only meaningful together with `budget_bytes_per_sec > 0`; without a budget the legacy fixed time-slice pacing stays active.

### `io.recording_writes_budgeted`
- **Type**: boolean
- **Default**: `false` (gray-release switch, #886)
- **Description**: Opts the recording write path INTO the shared budget as the "recording" tenant — segment-sample writes are charged per NALU byte and block on the bucket when it is starved. Off by default: pacing the reliability-critical recorder can drop frames under a tight budget; only makes sense on media where unbounded recording writes themselves are the latency problem. Requires `budget_bytes_per_sec > 0`.

### `io.playback_reads_budgeted`
- **Type**: boolean
- **Default**: `false` (gray-release switch, #886)
- **Description**: Opts API media serving (playback/downloads) into the shared budget as the "playback" tenant — file reads are charged in `ServeContent`-sized chunks. Requires `budget_bytes_per_sec > 0`.

## Authentication Configuration

### `auth.username`
- **Type**: string
- **Required**: Yes (for web UI and FTP)
- **Description**: Username for authentication
- **Example**: `"admin"`

### `auth.password_hash`
- **Type**: string
- **Required**: Yes (for web UI and FTP)
- **Description**: bcrypt hashed password. Use `mibee-nvr hash-password <password>` to generate.
- **Priority**: `password_hash` takes precedence if both `password` and `password_hash` are set
- **Note**: If only `auth.password` (plaintext) is provided, the server auto-generates the hash on startup and persists it back to the config file
- **Example**: `$2a$10$N9qo8uLOickgx2ZMRZoMy...`

### `auth.password`
- **Type**: string
- **Optional**: Yes
- **Description**: Plaintext password for convenient initial setup. On first run, the server auto-hashes this value and writes it to `password_hash`, then clears the `password` field.
- **Priority**: Only used when `password_hash` is empty
- **Example**: `"admin123"`

### `auth.local_bypass`
- **Type**: boolean
- **Default**: `false`
- **Description**: Allows browsers running on the NVR host machine itself (loopback connections `127.0.0.1` / `::1` with no proxy/gateway headers) to skip the login page. The frontend learns this via the `local_access` field of `/api/health`.
- **Security warning**: For **bare-metal (systemd / native binary) deployments only**. **NEVER enable behind a reverse proxy (Caddy/nginx) or Docker published ports** — in those topologies every request arrives from `127.0.0.1`, so enabling this would let ALL remote clients bypass authentication.
- **Required conditions** (all three): `local_bypass: true`, the request originates from loopback (RemoteAddr 127.0.0.1/::1), **the Host header is `localhost` / `127.0.0.1` / `[::1]` after stripping the port**, and no `X-Forwarded-For` / `X-Real-IP` / `Forwarded` proxy header is present. Access via the host LAN IP or hostname does NOT bypass (intentionally conservative; also blocks malicious web pages and DNS rebinding).
- **Example**: `local_bypass: true`

### `auth.rate_limit.enabled` / `auth.rate_limit.max_failures` / `auth.rate_limit.window_minutes`
- **Type**: boolean / integer / integer
- **Default**: `false` / `20` / `1`
- **Description**: Login-failure rate limiting. When enabled, `max_failures` authentication failures within a `window_minutes` window trigger the limiter — an online brute-force guard. Off by default
- **Example**: `true`, `20`, `1`

## Recording Configuration

### `recording.default_enabled`
- **Type**: boolean (nullable)
- **Default**: `null` (record — preserves pre-existing behavior)
- **Description**: Global recording gate for cameras that never set an explicit [`recording_enabled`](#camerasrecording_enabled). Resolution order: explicit per-camera `true`/`false` always wins, then this global default, then record. Primary use: pure view-only deployments (e.g. an fnOS test box under a ≤24h-retention rule) that want every channel live-only without flipping each camera by hand.
- **Example**: `false` (all unset cameras become live-only)

## Camera Configuration

### Camera Structure
Each camera configuration requires these basic fields:

```yaml
cameras:
  - id: "cam1"
    name: "Camera Name"
    protocol: "rtsp"
    encoding: "h264"
    url: "camera_url"
    recording_enabled: true
```

### `cameras[].id`
- **Type**: string
- **Required**: Yes
- **Description**: Unique identifier for the camera (auto-generated if not provided)
- **Format**: Alphanumeric, recommended kebab-case (e.g., "front-door")
- **Example**: `"front-door"`, `"cam-01"`

### `cameras[].name`
- **Type**: string
- **Required**: Yes
- **Description**: Human-readable camera name
- **Example**: `"Front Door Camera"`, `"Back Yard"`

### `cameras[].protocol`
- **Type**: string
- **Required**: Yes
- **Description**: Camera transport protocol
- **Options**: `"rtsp"`, `"http"`, `"onvif"`, `"xiaomi"`, `"timelapse"`, `"srt"`, `"rtmp"`
- **Push protocols**: `"srt"` and `"rtmp"` are push/ingest protocols — a remote publisher pushes a stream INTO the NVR. The `url` field is not used; instead configure `stream_key` (RTMP) or `srt_stream_id` / `srt_passphrase` (SRT). See [Push Cameras](./camera-guide.md#push-cameras-srt--rtmp--cross-network-ingest).
- **Legacy Format**: Not supported — combined strings like `"rtsp_h264"`, `"rtsp_h265"`, `"rtsp_mjpeg"`, `"http_jpeg"` are rejected with a validation error since 0.10.0
- **Note**: Use the separate `protocol` + `encoding` fields instead (see `cameras[].encoding` below)
- **Compatibility**: Only the separate `protocol` + `encoding` format is supported

### `cameras[].encoding`
- **Type**: string
- **Optional**: Yes (auto-detected from legacy protocol or defaults based on protocol)
- **Description**: Video encoding format
- **Options**: `"h264"`, `"h265"`, `"mjpeg"`, `"jpeg"`
- **Valid Combinations**:
  - `protocol: "rtsp"` → `encoding: "h264"`, `"h265"`, or `"mjpeg"`
  - `protocol: "http"` → `encoding: "jpeg"`
  - `protocol: "onvif"` → `encoding: "h264"` or `"h265"` (auto-detect if not specified)
  - `protocol: "xiaomi"` → `encoding: "h264"` or `"h265"` (auto-detect)
  - `protocol: "srt"` → `encoding: "h264"` or `"h265"` (H.264 only in current SRT demux)
  - `protocol: "rtmp"` → `encoding: "h264"` (RTMP carries H.264 only)

### `cameras[].url`
- **Type**: string
- **Required**: Yes (except for ONVIF and Xiaomi cameras)
- **Description**: Camera URL or stream endpoint
- **Examples**:
  - RTSP: `"rtsp://192.168.1.100:554/stream"`
  - HTTP: `"http://192.168.1.101/capture"`
  - ONVIF: `"http://192.168.1.102:80/onvif/device_service"` (or use `onvif_endpoint`)
- **Validation**: Must have valid scheme (http/rtsp) and host

### `cameras[].username`
- **Type**: string
- **Optional**: Yes
- **Description**: Username for camera authentication
- **Example**: `"admin"`

### `cameras[].password`
- **Type**: string
- **Optional**: Yes
- **Description**: Password for camera authentication
- **Example**: `"camera-password"`

### `cameras[].recording_enabled`
- **Type**: boolean (nullable)
- **Default**: `null` (record normally)
- **Description**: Whether this camera writes segments to disk. `null` or `true` = record normally. `false` = **live-only mode**: the recorder stays connected and feeds the StreamHub (live preview, relay, health all work) but writes NO segments — useful when the NVR is used purely as a live/relay gateway and SD-card writes must be avoided.
- **Note**: There is no `cameras[].enabled` key — it never existed in the YAML schema (an unknown key is silently ignored); `recording_enabled` is the recording gate. Cameras that leave this unset inherit the global [`recording.default_enabled`](#recording-configuration).
- **Example**: `true` or `false`

### `cameras[].onvif_endpoint`
- **Type**: string
- **Optional**: Yes (required for ONVIF cameras if no URL provided)
- **Description**: ONVIF device service endpoint URL
- **Example**: `"http://192.168.1.100:80/onvif/device_service"`
- **Note**: If URL is set for ONVIF camera, it's automatically copied to onvif_endpoint

### `cameras[].profile_token`
- **Type**: string
- **Optional**: Yes
- **Description**: ONVIF media profile token for specific stream selection
- **Example**: `"profile_1"`
- **Note**: Optional, uses default profile if not specified

### `cameras[].stream_encoding`
- **Type**: string
- **Optional**: Yes
- **Description**: Stream encoding for ONVIF cameras (H264 or H265)
- **Options**: `"H264"`, `"H265"`
- **Note**: Empty = auto-detect from ONVIF device capabilities

### `cameras[].sub_stream_url`
- **Type**: string
- **Optional**: Yes
- **Description**: Manual RTSP address of the camera's low-resolution sub-stream — pulled on demand for explicit `quality=sub` viewing (grid "Smooth", live quality switcher, sub-stream cascade), see [Sub-streams](sub-stream.md). ONVIF cameras usually don't need this — the sub-stream profile is auto-discovered (`sub_profile_token`)
- **Note**: Sub-stream must use the same codec (H.264/H.265) as the main stream
- **Example**: `"rtsp://192.168.1.100:554/stream2"`

### `cameras[].sub_profile_token`
- **Type**: string
- **Optional**: Yes
- **Description**: ONVIF sub-stream profile token. **Blank = auto-discover** (picks the second-highest-resolution profile besides the main one; backfilled once — clear and save to re-discover). Manual values override the discovery result.
- **Example**: `"SubStreamToken"`, `"Profile2"`

### `cameras[].snapshot_url`
- **Type**: string
- **Optional**: Yes
- **Description**: HTTP URL returning a JPEG snapshot image. When configured, the Dashboard displays snapshot thumbnails instead of live HLS streams, significantly reducing bandwidth.
- **Behavior**: Snapshots are cached for 10 seconds; stale cache is served when the camera is temporarily unreachable
- **Example**: `"http://192.168.1.100/snapshot"`, `"http://192.168.1.100/cgi-bin/snapshot.cgi"`

### `cameras[].sample_interval`
- **Type**: integer
- **Optional**: Yes
- **Default**: 1 (for MJPEG cameras only)
- **Description**: Interval for sampling MJPEG frames (seconds). Higher values reduce CPU usage but decrease frame rate.
- **Example**: `1`, `2`, `5`

### `cameras[].mjpeg_form`
- **Type**: string
- **Optional**: Yes
- **Default**: `"avi"` (#761)
- **Description**: Segment shape for MJPEG/JPEG cameras (rtsp+mjpeg, http_jpeg, ONVIF-JPEG). `"avi"` — one single-file AVI container per segment (the default; eliminates the per-frame-file metadata churn, turns recursive directory deletion into a single unlink, and slashes deep-scan/retention cost). `"dir"` — the legacy one-JPEG-file-per-frame directory form (explicit opt-out). Audio-enabled MJPEG cameras always record AVI regardless of this key. Changes apply on NVR restart. The old `http_jpeg_avi` key is deprecated — its value is no longer read (AVI IS the default; set `mjpeg_form: "dir"` for the directory form).
- **Example**: `"avi"`, `"dir"`
- **Existing segments**: directory-form history keeps playing/merging/cleaning unchanged — mixed forms coexist without migration. To converge them into container form, run `mibee-nvr repair mjpeg-containerize` (dry-run by default; `--execute` applies; `--camera`/`--limit` filters; `--keep-old` retains source dirs; each container is frame-verified before the DB row flips).

### `cameras[].dark_frame_filter_enabled` / `cameras[].dark_frame_threshold`
- **Type**: boolean / integer
- **Optional**: Yes
- **Default**: `false` / `15`
- **Description**: Dark-frame filtering (MJPEG/AVI cameras only) — when enabled, each segment is brightness-checked at close time; segments too dark to be useful (night without IR capability) are marked `merge_status='dark'`, excluded from merge, and cleaned up early. `dark_frame_threshold` is the brightness threshold (0–255)
- **Example**: `true`, `15`

### `cameras[].hls_max_fps`
- **Type**: integer
- **Optional**: Yes
- **Default**: 0 (no limit)
- **Description**: Maximum frame rate for HLS streaming. 0 = no limit.
- **Example**: `30`, `15`, `25`

### `cameras[].vendor`
- **Type**: string
- **Optional**: Yes
- **Description**: Transport vendor for Xiaomi cameras
- **Options**: `"cs2"` (default)
- **Example**: `"cs2"`

### `cameras[].audio_enabled`

- **Type**: boolean
- **Default**: `false`
- **Description**: Enable audio recording for this camera. When enabled, the recorder captures audio from the RTSP/ONVIF/Xiaomi stream and muxes it into the MP4 recording. Audio is also available for live preview playback via the WebSocket audio endpoint.
- **Supported Formats**: AAC (RTSP cameras), G.711 μ-law/A-law (ONVIF/Xiaomi cameras), Opus (Xiaomi cameras)
- **Note**: Not supported for MJPEG or HTTP-JPEG cameras
- **Example**: `true`, `false`

### `cameras[].audio_in_recordings`

- **Type**: boolean
- **Default**: `false`
- **Description**: Whether recorded segments keep the camera's real audio track (event spans in merged products). Default off — recordings are video-only; live monitoring and the [audio trigger](adaptive-recording.md#audio-trigger) are unaffected by this flag.
- **Example**: `true`, `false`

### `cameras[].recording_mode`

- **Type**: string
- **Default**: `"continuous"`
- **Values**: `"continuous"` (full-rate recording) / `"adaptive"` (motion-aware adaptive recording)
- **Description**: Write-density strategy. In `adaptive` mode the camera writes one keyframe per `adaptive.timelapse_interval` while calm and instantly returns to full rate on activity / audio / external triggers (see [Adaptive Recording](adaptive-recording.md)). H.264/H.265 cameras only (MJPEG has no compressed-domain differential signal).
- **Example**: `"adaptive"`

### `cameras[].recording_tier`
- **Type**: string
- **Optional**: Yes
- **Default**: empty (single-tier recording)
- **Values**: empty / `"single"` / `"tiered"`
- **Description**: Tiered recording (tierrec). `"tiered"` = the sub-stream records as a continuous low-res layer=1 tier while the main stream is event-driven — intended pairing is adaptive + `video_exit: false` (+ pixgate) so the main stream becomes event-only, for near-empty scenes. Requires a sub-stream-capable protocol (rtsp/onvif/gb28181); validation rejects anything else

### `cameras[].tier_segment_duration`
- **Type**: string
- **Optional**: Yes (only meaningful with `recording_tier: "tiered"`)
- **Default**: empty (60 seconds)
- **Description**: Rotation window override for the tiered sub-stream (layer=1) segments. The 24/7 sub-stream tier defaults to one segment per 60s; raising this (e.g. `"5m"`) cuts tier-1 row production proportionally. Independent of the main-stream `segment_duration`. Validated 10s–6h. Existing segments can be folded per window with the [`tier-merge`](cli.md#tier-merge-sub-stream-segment-merge) CLI
- **Example**: `"5m"`

### `cameras[].motion_source`
- **Type**: string
- **Optional**: Yes
- **Default**: `""` (the NVR's own detectors)
- **Values**: `""` / `"nvr"` / `"camera:onvif"`
- **Description**: Where the camera's motion signal comes from (#711). `""` or `"nvr"` — the NVR's own detectors (adaptive P-frame spikes, pixgate; the default behavior). `"camera:onvif"` — subscribe to the camera's ONVIF Pull-Point event service; `tns1:VideoSource/MotionAlarm` (`State`) or the standard `tns1:RuleEngine/CellMotionDetector/Motion` (`IsMotion`, for cameras such as TP-Link that only emit this one) events drive the recorder via the shared trigger surface and exit adaptive timelapse with reason=onvif_motion (mibee_cam WiFi-CSI contract v1.5 §13, or a standard camera's built-in motion detection). ONVIF-protocol cameras only — validation rejects the combination otherwise.
- **Example**: `"camera:onvif"`

### `cameras[].segment_duration`
- **Type**: string
- **Optional**: Yes
- **Default**: empty (use the global `storage.segment_duration`)
- **Description**: Per-camera override of the global segment duration (#758) — the escape hatch for scenes that genuinely need short rotation (e.g. high-time-resolution timelapse sampling) without amplifying segment-create/rename/fsync/DB churn on every other camera. A `config.Validate()` warning fires when the global value is below 60s and at least one continuous-mode camera has no override.
- **Example**: `"15s"`

### `cameras[].adaptive`

- **Type**: object
- **Optional**: yes (only meaningful with `recording_mode: "adaptive"`)
- **Description**: Adaptive-recording tuning (all optional; defaults below — see [Adaptive Recording](adaptive-recording.md#tuning))
- **Fields**:
  - `calm_threshold` (string, default `"60s"`, range 10s–30m) — how long calm must last before going sparse
  - `timelapse_interval` (string, default `"30s"`, range 5s–10m) — keyframe cadence while sparse
  - `spike_factor` (float, default `5.0`, range 1.5–20) — activity sensitivity threshold
  - `gop_buffer_bytes` (int, default `33554432`, range 1–64MB) — GOP pre-buffer cap
  - `noise_floor_bytes` (float, default `0` disabled, range 0–8MB) — absolute frame-size noise floor (bytes). For encoders whose noise (night mode / rate-control collapse) trips the relative spike metric on jitter
  - `auto_noise_floor` (boolean, default `true`) — self-calibrate the noise floor from sparse-mode frame sizes (known-static sparse frames: p99 ×1.25, capped at 4× the rolling median)
  - `video_exit` (boolean, default `true`) — keep video-spike exits from sparse mode. When false, only audio events or external semantic triggers (`POST /api/cameras/{id}/adaptive/trigger`) resume full rate
  - `ambient_audio` (boolean, default `false`) — record ambient audio while sparse (merged into an atmosphere bed; G.711 only)
  - `timelapse_frame_ms` (int, 100/300/500, default 100) — merged-product timelapse cadence
  - `ambient_archive` (boolean, default `false`) — keep raw ambient audio as a `<segment>.g711` sidecar

### `cameras[].audio_trigger`

- **Type**: object
- **Optional**: yes (only effective for `recording_mode: "adaptive"` cameras with G.711 or AAC audio)
- **Description**: Loudness-triggered recording — abnormal sounds exit sparse mode with pre-trigger audio back-fill (see [Adaptive Recording · Audio Trigger](adaptive-recording.md#audio-trigger))
- **Fields**:
  - `enabled` (boolean, required) — arm the loudness input
  - `min_dbfs` (float, default `-45`, range -90–0) — loudness threshold over a 1s window
  - `pre_capture_s` (int, default `3`, range 0–30) — seconds of pre-trigger audio

### `cameras[].pixgate`
- **Type**: object
- **Optional**: Yes
- **Description**: Pixel activity gate (#699) — per-camera frame sampling that analyzes motion and feeds confirmed activity into adaptive recording as a full-rate exit trigger (alongside video spikes and audio triggers). Samples a low-rate decode of the camera's SUB-stream: requires an RTSP-reachable sub-stream and FFmpeg (optional dependency — the gate stays off without it). Telemetry metrics: see [Metrics](metrics.md)
- **Fields**:
  - `enabled` (boolean, default `false`) — arm the gate for this camera
  - `sample_fps` (float, default `1`, range 0.2–2) — sampling rate
  - `min_area_pct` (float, default `1.5`, range 0.1–50) — largest-blob area as % of the analysis grid that counts as activity
  - `persist` (int, default `2`, range 1–10) — consecutive active samples required to confirm
  - `hold` (string, default `"30s"`, range 1s–10m) — how long each confirmed sample keeps full rate armed
  - `ghost_secs` (float, default `300`, range 0–3600) — how long a STATIC blob (light switched on, parked car, lens water drop) may keep triggering before the background model absorbs it; a moving object is never absorbed
  - `masks` (array) — exclusion polygons in normalized [0,1] coordinates — sky, water, street: regions whose permanent shimmer must never read as activity

### `cameras[].recording_schedule`

- **Type**: object
- **Optional**: yes
- **Description**: Recording time window (24/7 by default). Outside the window nothing is written to disk (live view unaffected).
- **Fields**:
  - `time_ranges` (array) — list of `{start: "09:00", end: "18:00"}`; overlaps auto-merge. An `end` at or before `start` runs past midnight (`22:00`–`06:00`; `07:00`–`00:00` = until midnight; equal = a full 24h). Each range may carry its own `days_of_week`, which overrides the schedule-level one; an overnight range counts against the day it starts on
  - `days_of_week` (array of int) — 0=Sunday … 6=Saturday; empty = every day
- **API**: a `recording_schedule` without time ranges (e.g. `{"time_ranges": []}`) in `PUT /api/cameras/{id}` clears the schedule (back to 24/7); omitting the field leaves it unchanged

### `cameras[].cascade_enabled`

- **Type**: boolean
- **Default**: `true` for GB cameras; `false` for non-GB cameras (nil resolves per protocol)
- **Description**: GB28181 cascade catalog-boundary switch. On-demand playback works for GB sources and sources with a dialable main stream (rtsp/onvif — the INVITE pulls the main stream on demand and forwards it); sources without one (push ingest, xiaomi, …) only play while the camera is recording, so they stay out of the catalog by default (an explicit `true` publishes one). `false` explicitly hides any camera: gone from the upper platform's aggregated catalog, its channel's INVITEs answer 404. The channel-code allocation is kept, so re-enabling restores the same code (upper-platform bindings don't drift).
- **Example**: `false`

### `cameras[].cascade_sub_stream`

- **Type**: boolean
- **Default**: `false`
- **Description**: Cascade forwarding rides the camera's **sub-stream** instead of main — the low-resolution tier keeps uplink bandwidth bounded for upper platforms that only need a preview. INVITE falls back to main when the camera has no sub-stream or its pull fails; cameras without one are unaffected.
- **Example**: `true`


### `cameras[].did`
- **Type**: string
- **Optional**: Yes (required for Xiaomi cameras)
- **Description**: Xiaomi Device ID from cloud service
- **Example**: `"camera_did_123"`


### `cameras[].merge_friendly`

- **Type**: boolean
- **Optional**: yes (Xiaomi cameras only)
- **Default**: `false`
- **Description**: Merge-friendly mode — disarms the Xiaomi SD→HD upgrade probe (a stable SD period later re-probes HD, issue #502), collapsing quality flips to at most the one failure-driven downgrade. Every flip leaves a parameter-set boundary between segments that fragments rolling-merge buckets and can mark whole groups incompatible. Opt in for cameras whose merge output matters more than recovering HD (typically a `quality: "auto"` Xiaomi camera with merge enabled)
- **Example**: `true`


### `merge.transcode_merge`

- **Type**: boolean
- **Optional**: yes (global, or per-camera via `cameras[].merge.transcode_merge`)
- **Default**: `false`
- **Description**: Transcode-fallback merge — for cameras whose quality state machine flips between HEVC and H.264, whose rolling-merge output otherwise fragments into one file per parameter set. When enabled the camera **skips live bucket merging**: segments stay pending and the batch paths (startup/manual backfill, periodic sweep) unify each window via an ffmpeg concat + re-encode (libx264 veryfast + AAC) — mixed-codec windows land as a **single file**. Requires ffmpeg in PATH (re-encoding costs real CPU, default off); same-parameter runs still merge losslessly natively. Failures mark the run incompatible with a recorded reason, retryable via backfill. Per-camera opt-in: set `transcode_merge: true` inside the camera's `merge` block.
- **Example**: `true`


### `cameras[].merge`
- **Type**: object
- **Optional**: Yes
- **Description**: Per-camera merge configuration overrides
- **Note**: Only non-zero fields override the global merge config
- **Example**: See [Merge Configuration](#merge-configuration)

### `cameras[].transcoding`
- **Type**: object
- **Optional**: Yes
- **Description**: Per-camera transcoding configuration overrides. See [Transcoding Configuration](#transcoding-configuration) for field details.
- **Example**:
  ```yaml
  cameras:
    - id: "cam1"
      transcoding:
        enabled: true
        target_codec: "h264"
        preset: "ultrafast"
        bitrate: "2M"
  ```

### `cameras[].timelapse`
- **Type**: object
- **Optional**: Yes
- **Description**: Per-camera timelapse recording configuration
- **Fields**:
  - **`enabled`** (boolean, default: `false`) — Enable timelapse recording
  - **`interval`** (string, default: `"30s"`, min: 1s) — Snapshot capture interval
  - **`delete_original`** (boolean, default: `false`) — Remove original segments after timelapse
  - **`delete_recordings_after_merge`** (boolean, default: `false`) — After a periodic merge successfully folds a window's frames into a timelapse output, delete the source video recordings (DB rows + files). Opt-in; distinct from `delete_original` (which only removes timelapse frame dirs). Useful for fragment-heavy cameras (MJPEG/HTTP-JPEG) where the timelapse output replaces the raw segments. Recordings being processed by MiBeeVision are always skipped; never applied when the merge failed
  - **`merge_enabled`** (boolean, default: auto-detect) — Enable auto-merging
  - **`merge_mode`** (string, default: `"auto"`, options: auto/mp4/jpeg) — Merge output format
  - **`daily_merge`** (boolean, default: `true`) — Merge segments into daily files
  - **`merge_output_fps`** (integer, default: 30, range: 1-60) — Merge output framerate
- **Example**:
  ```yaml
  cameras:
    - id: "cam1"
      timelapse:
        enabled: true
        interval: "60s"
        delete_original: true
  ```

### `cameras[].health_overrides`
- **Type**: object
- **Optional**: Yes
- **Description**: Per-camera health monitoring threshold overrides. Non-zero values take precedence over global [Health Configuration](#health-configuration).
- **Fields**:
  - **`max_idr_interval`** (string) — Max IDR interval override (e.g. `"30s"`)
  - **`bitrate_change_threshold`** (float, range: 0-1) — Bitrate change threshold override
  - **`min_fps`** (integer) — Minimum FPS override
  - **`offline_threshold`** (string) — Offline detection threshold override (e.g. `"15s"`)
  - **`freeze_timeout`** (string) — Freeze detection timeout override (e.g. `"5s"`)
- **Example**:
  ```yaml
  cameras:
    - id: "cam1"
      health_overrides:
        min_fps: 10
        offline_threshold: "15s"
  ```

### `cameras[].frame_watchdog_timeout`
- **Type**: string
- **Optional**: Yes
- **Default**: `"30s"`
- **Description**: Timeout before declaring a camera unhealthy when no frames are received. Per-camera override of the frame watchdog.
- **Example**: `"30s"`, `"60s"`, `"120s"`

### `cameras[].subnet_hints`
- **Type**: array of string
- **Optional**: Yes
- **Description**: Candidate CIDRs where the camera may appear after roaming. The IP self-healing re-discovery scan probes these in addition to the last-known host and the NVR's own interface subnets. Empty = scan last-known + local subnets only
- **Example**: `["192.0.2.0/24", "198.51.100.0/24"]`

### `cameras[].ring_buf_cap`
- **Type**: int
- **Optional**: Yes
- **Default**: `0` (built-in default 300)
- **Description**: Overrides the recorder's frame ring-buffer (frameCh) capacity (#521). The buffer absorbs write-loop stalls (segment-finalize fsync, merge IO, lock contention); when it fills, frames are dropped (`nvr_recorder_ring_buffer_drops_total` metric + the overflow counter on the flow page's recording branch). Raise it for cameras showing occasional drops to trade ~1KB of memory per slot for stall tolerance. H.264/H.265 recorders only. Range 0–10000.
- **Example**: `600`, `1000`

### `cameras[].stream_key`
- **Type**: string
- **Optional**: Yes (push-in only)
- **Description**: RTMP stream key for push-in cameras (`protocol: "rtmp"`). Maps the incoming `rtmp://host:1935/live/{key}` to this camera. The publisher pushes TO this address.

### `cameras[].srt_passphrase`
- **Type**: string
- **Optional**: Yes (push-in only)
- **Description**: AES passphrase for encrypted SRT push-in cameras (`protocol: "srt"`).

### `cameras[].srt_stream_id`
- **Type**: string
- **Optional**: Yes (push-in only)
- **Description**: SRT stream ID for push-in cameras (`protocol: "srt"`). Maps the incoming SRT `streamid` to this camera.

### `cameras[].push_retention_days`
- **Type**: integer (nullable)
- **Optional**: Yes (push-in only: `protocol: "srt"` or `"rtmp"`)
- **Default**: `null` (follow global cleanup retention)
- **Description**: Recording retention override for push-in cameras. `null` = follow global `cleanup.retention_days`, `0` = live-only (no recording), `N` = keep N days.

### `cameras[].vision_targets`
- **Type**: array of string
- **Optional**: Yes
- **Description**: Which Vision instances this camera's recordings are pushed to (multi-instance routing; see `vision.instances`). Empty = all enabled instances (the single-instance default). Names must exist in `vision.instances`; the API layer rejects unknown names with 400
- **Example**: `["jetson-yolo", "coral-tpu"]`

### `cameras[].push_targets`
- **Type**: array of objects
- **Optional**: Yes (any camera protocol)
- **Description**: Push-out relay targets — forward this camera's live stream to remote destinations (another NVR's ingest, a live platform, a backup). Native Go by default, FFmpeg optional for compatibility. Each target is an independent connection. See [Push-Out Relay](./camera-guide.md#push-out-relay--forward-a-camera-to-remote-destinations).
- **Fields per target**:
  - `id` (string, required) — stable identifier within the camera
  - `name` (string, optional) — display name
  - `protocol` (string, required) — `"rtmp"` or `"rtsp"`
  - `url` (string, required) — target URL (`rtmp://host:1935/app/key` or `rtsp://host:8554/path`)
  - `enabled` (boolean, required) — whether the target is active
  - `platform` (string, optional) — platform preset: `"bilibili"`, `"douyin"`, `"youtube"`, `"kuaishou"`, `"generic"`, or empty for custom
  - `transcode_policy` (string, optional, default: empty — H.265 sources transcode as with `auto`) — `"auto"` (probe hardware, fallback software), `"force_sw"` (always libx264), `"off"` (reject H.265 sources), `"passthrough"` (forward H.265 natively via enhanced-RTMP hvc1 with zero transcode cost; only works with enhanced-RTMP-capable receivers — another MiBee NVR, SRS, FFmpeg 6.1+; most third-party live platforms reject hvc1)
  - `transcode_engine` (string, optional, default: `"ffmpeg"`) — live video transcoder backend: `"ffmpeg"` (FFmpeg subprocess, all platforms), `"auto"` (amd64 only: use the in-process native Go transcoder when capability checks pass, otherwise or on runtime failure fall back to FFmpeg with a visible reason), `"native"` (strict in-process native Go transcoder; unsupported capability fails the target, no FFmpeg fallback; diagnostics/testing). See [Relay Guide](./relay-guide.md#native-live-transcode-engine-transcode_engine)
  - `video_preset_override` (object, optional) — override preset params: `{ resolution, framerate, video_bitrate_kbps, gop_seconds, profile, bframes }`
- **Note**: H.264 sources are remuxed zero-copy. H.265 sources are live-transcoded to H.264 under a transcode policy (FFmpeg `libx264` by default, or the opt-in native Go pipeline; a separate FFmpeg compatibility mode also exists). Thermal monitoring protects ARM SBCs from overheating during transcode. See [Relay Guide](./relay-guide.md) for details.

## API Keys Configuration

### `api_keys`
- **Type**: array of objects
- **Optional**: Yes
- **Description**: MiBeeVision API keys for external AI processing integration. Keys use the `mbv_` prefix and are authenticated via Bearer token (checked before BasicAuth). See [Authentication](./api/authentication.md) for details.
- **Fields per key**:
  - `name` (string, required) — display name for the key
  - `key` (string, required) — the API key value (must start with `mbv_`)
- **Example**:
  ```yaml
  api_keys:
    - name: "MiBeeVision Production"
      key: "mbv_a1b2c3d4e5f6..."
  ```
- **Note**: Keys are auto-encrypted on save if `NVR_ENCRYPTION_KEY` is set. Generate new keys via `POST /api/settings/api-keys`.

## Vision Push Integration Configuration

External AI post-processing consumer (MiBeeVision) integration. The consumer
authenticates with the API keys above and reports heartbeats; a healthy consumer
receives video-segment pushes and writes AI events back to the NVR.

### `vision.enabled`
- **Type**: bool
- **Default**: `false`
- **Description**: Enable the push integration. Pushing pauses when the heartbeat times out; when it returns, missed segments are re-pushed automatically.

### `vision.url`
- **Type**: string
- **Example**: `"http://192.168.1.20:9091"`
- **Description**: Base address of the consumer service.

### `vision.heartbeat_timeout_secs`
- **Type**: int
- **Default**: `60`
- **Description**: Consider the consumer offline after this many seconds without a heartbeat.

### `vision.drop_mark_timeout_secs`
- **Type**: int
- **Default**: `60`
- **Description**: Budget (seconds) for marking recordings from a heartbeat drops report. Marking is detached from the client connection — it finishes even after the consumer hangs up (marking is idempotent, finishing beats failing halfway; abandoning on disconnect makes the consumer retry the same report forever) — but is bounded by this budget so a pathological report cannot pin the goroutine. Raise it for reports carrying hundreds of ranges or contention-heavy disks; upper bound 3600.
- **Example**: `60`, `300`

### `vision.push_mode`
- **Type**: string
- **Default**: `"notify"`
- **Values**: `"notify"` (tell the consumer to fetch) / `"upload"` (the NVR pushes video bytes)

### `vision.skip_cameras`
- **Type**: array of string
- **Default**: `[]`
- **Description**: Camera IDs never pushed (e.g. MJPEG/JPEG encodings — pushing them is pointless). Skipped segments don't count toward the offline re-push window. Skip lists reported by consumer heartbeats merge (union) with this static list.

### `vision.sub_layer_cameras`
- **Type**: array of string
- **Default**: `[]`
- **Description**: Sub-stream analysis-layer cameras — listed cameras get an on-demand **sub-stream** pull recorded as independent low-res analysis segments (not in the recording library, not merged; deleted once consumed); pushes ride the sub-stream segments and main-stream segments are no longer pushed. Low-res segments decode at 1/4–1/16 the cost of main. Requires a sub-stream on the camera (`sub_profile_token` or `sub_stream_url`). Companion knobs: `sub_layer_segment_secs` (segment duration, default 60), `sub_layer_retention_secs` (on-disk bound, default 7200), `sub_layer_push_interval_secs` (push sweep cadence, default 20).

### `vision.tiered_cameras`
- **Type**: array of string
- **Default**: `[]`
- **Description**: tierrec sub-tier push list — for cameras in this list, layer=1 sub-tier segments (60s low-res continuous recording) are pushed to external consumers for semantic gating and the main-stream segments are no longer pushed (same yield semantics as `sub_layer_cameras`, but the segments are layer=1 rows from the official recording library, not the temp sub-layer directory). `skip_cameras` takes precedence over this list

### `vision.instances`
- **Type**: array of object
- **Optional**: Yes
- **Description**: Multiple Vision consumer instances — each with its own address/identity/on-off switch; cameras select which instances receive their recordings via `cameras[].vision_targets` (empty = all enabled instances). Different instances can run different model configs for scene-based routing
- **Fields**:
  - `name` (string, required) — instance name (stable identifier referenced by `vision_targets`; unique)
  - `url` (string, required) — instance base URL; the NVR POSTs to `{URL}/vision/segment/upload`
  - `api_key_name` (string, optional) — associated API key name. Heartbeats/events/ai_status callbacks carrying that key are attributed to this instance by the NVR; unset attributes to the default instance
  - `enabled` (boolean, default `true`) — a disabled instance keeps its config but is not a routing target

## GB28181 Configuration

GB/T 28181 platform access (default off). See the [GB28181 guide](gb28181-guide.md)
for the full key reference (`gb28181:` platform role and `gb28181_cascade:`
lower-level cascade role) and `config.example.yaml` in the repo root for examples.

## Doorbell Configuration (doorbell:)

SIP doorbell / intercom ingress (default off). See the [doorbell guide](doorbell.md)
for modes, security posture and usage; every key below is also editable at
**Settings → Doorbell** (applies on the next start).

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | boolean | `false` | Master switch for the SIP ingress |
| `listen` | string | `":5070"` | SIP listener address |
| `realm` | string | `"mibee-nvr"` | SIP digest challenge realm |
| `transport` | string | `"udp"` | `udp`, `tcp` or `tls` |
| `tls_cert` / `tls_key` | string | — | PEM paths, required for `tls` |
| `lan_only` | boolean | `true` | Reject SIP from non-private source addresses |
| `ring_timeout` | duration | `"60s"` | Auto-terminate unanswered calls |
| `users` | list | — | Door stations (mode A): `username`, `secret` (encrypted at rest), `name` (popup display), `camera_id` (optional ring-snapshot source) |
| `outbound` | map | — | Mode B: register to a PBX — `server`, `username`, `secret`, `expires` (default `"300s"`); absent = mode A only |

At least one `users` entry or `outbound` is required when enabled. Runtime
state (registered stations, restart-pending) is exposed at
`GET /api/doorbell/status`.

## DLNA Media Server (dlna:)

UPnP AV media server (default off) — TVs and renderers on the LAN browse the
recording library (camera → day → recording). Also editable at
**Settings → DLNA**; changes apply on the next start. See the
[DLNA guide](dlna.md) for the browsing model and renderer notes.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | boolean | `false` | Master switch for the media server |
| `port` | integer | `49152` | Per-interface HTTP port (1–65535) |
| `interfaces` | list | — | NIC names to bind; empty = every non-loopback IPv4 interface |
| `friendly_name` | string | server name | Device name as it appears on renderers |

## Camera Time Synchronization (time_sync:)

ONVIF cameras occasionally drift (dead RTC batteries, power loss, timezone misconfiguration), skewing OSD timestamps and event times. The NVR offers two complementary correction paths:

- **A Manual/auto correction**: read the camera's clock (no credentials needed) and, past a threshold, write the NVR's time to the camera (`SetSystemDateAndTime`; requires the camera's admin credentials). The camera form's "Time Sync" section shows the live skew and offers a manual correction.
- **B NVR as NTP source**: a built-in SNTP server (UDP 123). Point a camera at the NVR once ("Use NVR as NTP source") and it re-syncs itself forever — including after power-loss clock resets.

```yaml
time_sync:
  sntp:
    enabled: true        # default; a bind failure only logs
    listen: ":123"       # standard NTP port (root/capability required; docker bridge needs 123/udp published)
  auto:
    enabled: false       # opt-in: correcting clocks changes camera OSD time
    interval_minutes: 60
    threshold_seconds: 30        # correct at/above this skew
    max_correction_seconds: 3600 # beyond this: report only (suspect RTC/timezone)
    timezone: ""         # POSIX TZ written on correction (e.g. "CST-8"); empty = NVR local
    ntp_push: false      # after a correction, also point the camera at the NVR SNTP
```

Per-camera switch: the camera form's "Join auto correction" checkbox (`cameras[].auto_time_sync`, default follows the global setting). APIs: `GET /api/cameras/{id}/time`, `POST /api/cameras/{id}/time/sync`, `POST /api/cameras/{id}/time/ntp`.

## New-Camera Default-Credential Probe (credential_probe:)

Newly auto-discovered cameras often still sit on factory-default passwords. When enabled, a password-less camera enrolled by auto-discovery is tested against a tiny list of industry factory defaults — **exactly once per camera, ever** (ledgered in the DB; survives restarts, applies regardless of outcome). On a match the working credential is written into the camera config, immediately unlocking admin operations (time-sync writes, device management). With `rotate_password` set, the matched account is rotated to your chosen password (ONVIF `SetUser`, verified) — hardening the camera in one step.

- Cameras enrolled WITH a password are never probed; an unreachable/erratic device aborts the run immediately (no hammering, no camera-side lockouts).
- The built-in list can be replaced entirely via `candidates`; `attempt_interval_ms` paces attempts (default 2s).
- Probing itself remains config-driven and once-only. Confirmed matches that were not auto-rotated are exposed read-only via `GET /api/credprobe/status` (admin-only) and highlighted in the camera card and health panel with a one-click jump to the camera's ONVIF password form.

```yaml
credential_probe:
  enabled: true
  # candidates:            # unset = built-in industry-default list
  #   - username: admin
  #     password: admin
  rotate_password: ""      # e.g. "MySiteDefault!23" — rotate+verify+fill on match
  attempt_interval_ms: 2000
```

## Zero-Touch Camera Onboarding (camera_onboarding:)

Discover cameras that sit on a factory-default IP subnet (e.g. `192.168.1.0/24` while the NVR lives elsewhere) and move them onto the NVR's own subnet for enrollment — see the [zero-touch onboarding guide](onboarding.md) for the flow, the API walkthrough, and vendor notes. **Off by default**: the scan binds a temporary secondary IP on the NVR's interface, which requires `CAP_NET_ADMIN` on Linux (see the comments in `deploy/mibee-nvr.service`), and the adopt flow rewrites device network settings.

```yaml
camera_onboarding:
  enabled: false
  # default_subnet: "192.168.1.0/24"  # required when enabled; wider CIDRs clamp to their /24 base
  # alias_ip: ""                      # default: the subnet's last host address (x.x.x.254 for a /24)
  # target_dhcp: true                 # tri-state: unset follows target_static_ip being set or not
  # target_static_ip: ""              # static-mode target on the NVR's subnet (valid IPv4)
  # scan_interval_s: 0                # 0 = manual scans only; >= 60 enables a periodic sweep
```

- Startup validation rejects a `default_subnet` that is not CIDR, an `alias_ip` outside the subnet, a static mode without a valid `target_static_ip`, and `scan_interval_s` below 60 (non-zero) — a too-fast sweep would hammer the LAN.
- While enabled, scan and adopt run as async jobs over `POST /api/onboarding/scan` / `POST /api/onboarding/adopt`; every endpoint answers `409` while the feature is off.

## Scheduled Backups (`backup_schedule:`)

Optional automatic export of the config + metadata database bundle (disabled by default); see [Backup and Restore](backup-restore.md#scheduled-backups-backup_schedule) for the full guide.

```yaml
backup_schedule:
  enabled: false
  interval: 24h                # Go duration, >= 1h (24h daily, 168h weekly)
  directory: ""                # default: <data_dir>/backup/scheduled
  retention: 7                 # number of bundles to keep
  include_secrets: false       # redact credentials by default
  s3_prefix: ""                # optional; requires storage.remote.enabled
```

## Cleanup Configuration

### `cleanup.retention_days`
- **Type**: integer
- **Default**: 30
- **Range**: 1-3650
- **Description**: Delete recordings older than N days. The same retention also prunes periodic-merge outputs (`timelapse_merges` rows and their `.mp4` files under `<storage root>/periodic-merge/`) whose merge window ended more than N days ago
- **Example**: `7`, `30`, `90`

### `cleanup.check_interval`
- **Type**: string
- **Default**: `"1h"`
- **Description**: How often to check for expired recordings
- **Example**: `"30m"`, `"1h"`, `"2h"`

### `cleanup.disk_threshold_percent`
- **Type**: integer
- **Default**: 85
- **Range**: 50-99
- **Description**: Start cleanup when disk usage exceeds N%. The default 85% avoids the HDD performance cliff that starts around 90%+ full, where random writes during SQLite checkpoints + segment merges start contending with sequential recording writes for head seeks. The same threshold also arms the **disk-pressure write guard**: once usage reaches N%, new segments are refused (`CreateSegment` returns a storage-full error; recorders keep the live stream and skip disk writes) and the cleanup sweeper is nudged to run immediately. Writes resume automatically once usage drops 3 points below the threshold. **This is a hard backstop — recordings can no longer fill the volume to 100% even if cleanup is stalled.**
- **Example**: `80`, `85`, `90`

> **AI-processing lease**: a recording with `ai_status=processing` is protected from cleanup for **30 minutes** (`ai_processing_at`). A live MiBeeVision claim keeps it; a stale claim from a crashed/offline consumer expires and the row becomes reclaimable, so a dead consumer can never pin the eviction queue.

### `cleanup.motion_aware_disk_cleanup`
- **Type**: boolean
- **Default**: `true` (unset = on)
- **Description**: Orders disk-threshold deletion boring-first (#435) — static segments (motion_score≈0) are deleted before active ones; unanalyzed segments rank neutrally. On by default. The user's "keep N days" expectation is governed by the time-retention path, which this flag does not touch

## Merge Configuration

### `merge.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable segment merging functionality

### `merge.check_interval`
- **Type**: string
- **Default**: `"1h"`
- **Description**: How often to check for merge candidates
- **Example**: `"30m"`, `"1h"`, `"2h"`

### `merge.window_size`
- **Type**: string
- **Default**: `"1h"`
- **Description**: Time window for merging segments (segments within this window can be merged)
- **Example**: `"30m"`, `"1h"`, `"2h"`

### `merge.batch_limit`
- **Type**: integer
- **Default**: 200
- **Description**: Maximum number of segments to merge in one batch
- **Example**: `100`, `200`, `500`

### `merge.min_segment_age`
- **Type**: string
- **Default**: `"10m"`
- **Description**: Minimum age before a segment can be merged
- **Example**: `"5m"`, `"10m"`, `"30m"`

### `merge.min_segments_to_merge`
- **Type**: integer
- **Default**: 3
- **Description**: Minimum number of segments required to trigger a merge
- **Example**: `2`, `3`, `5`

### `merge.rolling_bucket_retain`
- **Type**: integer
- **Default**: 2
- **Range**: 0-8 (0 = default)
- **Description**: How many rolling-merge buckets a camera keeps alive, keyed by parameter set. Cameras oscillating between quality tiers (e.g. Xiaomi HD/SD flapping during reconnect storms) alternate two SPS/PPS keys; retention makes flipping back **append** to the existing bucket instead of finalizing + re-creating it — eliminating the micro-merge storm of tiny output files. `2` covers exactly the HD/SD pair; `1` restores the legacy single-bucket behavior
- **Example**: `1`, `2`, `3`

### `merge.rolling_bucket_idle_ttl`
- **Type**: string (duration)
- **Default**: `"10m"`
- **Description**: Finalizes a retained bucket that received no append for this long — the camera settled on one quality tier or stopped recording, so the bucket will not be resumed. `"0"` disables idle eviction (capacity-based eviction only)
- **Example**: `"10m"`, `"30m"`, `"0"`

### `merge.rolling_enabled`
- **Type**: boolean
- **Default**: `true`
- **Description**: Event-driven rolling merge — newly closed segments join a per-camera window bucket within seconds (vs the periodic merge's ~1h latency). Without it, continuous 24/7 recording accumulates thousands of 30s fragments per camera per day; SD-card cameras may turn it off explicitly (globally or per camera) to avoid write amplification
- **Example**: `true`, `false`

### `merge.rolling_debounce`
- **Type**: string
- **Default**: `"5s"`
- **Description**: Rolling-merge debounce — after a segment closes, wait this long for more segments before merging, batching fragments from frequent disconnects
- **Example**: `"500ms"`, `"2s"`, `"5s"`

### `merge.transcode_grace`
- **Type**: string (Go duration)
- **Default**: `"90s"`
- **Options**: any Go duration (e.g. `"90s"`, `"2m"`); `"off"` / `"0s"` disables the rail
- **Description**: Age rail deferring fresh-segment folding on transcode-enabled
  cameras. The transcode task row lands seconds AFTER segment completion (the
  subscriber probes media first) — folding inside that window deletes the
  source and cancels the task, losing the H.264 version. Fresh segments defer
  for the window; the 10-minute backfill sweep folds them once their task
  finished. Raise it on slow disks / big fleets (slower probing); `"off"`
  restores the pre-#811 fold-immediately behavior. Per-camera override via the
  camera's `merge` block
- **Example**: `"90s"`, `"2m"`, `"off"`

### `merge.rolling_fragment_hold_s`
- **Type**: integer (seconds)
- **Default**: `300`
- **Range**: 0-3600 (`0` = off — fold per segment, pre-#852 behavior)
- **Description**: Fragment batching window (#852). MP4 segments shorter than 30s (the output of every
  flapping-camera reconnect) no longer each trigger a full-bucket rewrite; they enter a metadata-only hold
  queue and are folded into the hour bucket in ONE merge when the window expires — write amplification
  drops by ~N. Flush conditions (whichever comes first): the oldest fragment reaches the window / queue
  depth 8 / cumulative 64MB / hour-window rollover / a healthy (≥30s) segment on the same camera rides
  along. Held fragments remain standalone playable recordings (only the merged product appears up to one
  window later); the 10-minute backfill sweep also defers fragments inside the window. Worst-case hold
  memory is <1MB — no RPi 3B impact. **Web-operable**: Settings → merge card (`rolling_fragment_hold_s`
  field of `GET/PUT /api/settings/merge`)
- **Example**: `300`, `60`, `0`

### `merge.rolling_append_bucket`
- **Type**: boolean
- **Default**: `false`
- **Description**: Sequential-append bucket (#853, **experimental**): folds append sample bytes at the
  mdat tail and patch the capacity-reserved sample tables (stsz/stco/stts/stss/stsc) in place —
  O(segment) per fold instead of O(bucket); orthogonal to (and stackable with) the #852 batching.
  **⚠️ RPi 3B (1GB) baseline impact (user ruling 2026-09-19)**: ~**1–2MB** of resident RAM mirror +
  patch metadata per active camera — hence default OFF and web-operable (Settings → merge card).
  Video-only buckets; audio segments and existing buckets keep the classic full-rewrite path;
  capacity exhaustion falls back to the classic rewrite (compaction). Applies to new buckets only
- **Example**: `true`, `false`

### `merge.rolling_window`
- **Type**: string
- **Default**: `"1h"`
- **Description**: Rolling-merge bucket window (natural-hour buckets). Must be ≤1h — larger windows span a UTC day boundary and were removed for timezone safety
- **Example**: `"30m"`, `"1h"`

### `merge.rolling_min_duration`
- **Type**: string
- **Default**: `"5m"`
- **Description**: Target minimum duration for merged recordings. Outputs shorter than this are marked `merge_quality='short'` and can be consolidated further via `POST /api/merge/consolidate`
- **Example**: `"5m"`, `"10m"`

### `merge.rolling_backfill_max_segments` / `merge.rolling_backfill_max_age`
- **Type**: integer / string
- **Default**: `500` / `"72h"`
- **Description**: Startup backfill throttling — only the most recent `rolling_backfill_max_age`, at most `rolling_backfill_max_segments` pending segments, and only once per boot (protects an RPi 3B's first-boot IO)

### `merge.rolling_backfill_interval` / `merge.rolling_backfill_batch`
- **Type**: string / integer
- **Default**: `"10m"` / `500`
- **Description**: Periodic backfill sweep — digests pending segments whenever the once-per-boot startup backfill cannot keep up (e.g. thousands of 30s H265 fragments per day). `rolling_backfill_interval` is the sweep interval (`"0"` disables it, leaving startup-only); `rolling_backfill_batch` caps how many pending segments one sweep processes — sweeps use try-locks and yield to real-time events. Concurrent cameras are bounded by `rolling_backfill_concurrency` (auto-selected by RAM; see the upgrade guide)

## FTP Configuration

### `ftp.enabled`
- **Type**: boolean
- **Default**: `true`
- **Description**: Enable FTP server

### `ftp.port`
- **Type**: integer
- **Default**: 2121
- **Range**: 1-65535
- **Description**: FTP control port
- **Example**: `2121`, `990`

### `ftp.passive_port_range`
- **Type**: string
- **Default**: `"2122-2140"`
- **Description**: Passive mode port range (start-end)
- **Example**: `"2122-2140"`, `"40000-40100"`

### `ftp.username` / `ftp.password`
- **Type**: string
- **Default**: empty (fallback to the admin account, with a startup warning)
- **Description**: Dedicated FTP credentials (#879). FTP is a cleartext protocol — reusing the admin password would leak it to anyone sniffing the LAN, so set separate credentials here. Leaving both unset keeps the legacy behavior of authenticating with the `auth` admin account and logs a startup warning.
- **Example**: `username: "ftp-user"`, `password: "ftp-password"`

## MQTT Configuration

### `mqtt.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable MQTT client for trigger-based recording

### `mqtt.broker`
- **Type**: string
- **Required**: Yes (if enabled)
- **Description**: MQTT broker URL
- **Example**: `"tcp://localhost:1883"`, `"mqtt://192.168.1.100:1883"`

### `mqtt.topic`
- **Type**: string
- **Required**: Yes (if enabled)
- **Description**: Topic **prefix** (not a full topic). Trigger subscription is `{topic}/trigger/+`; status publishing uses `{topic}/health/{camera_id}` and `{topic}/event/{topic}`
- **Example**: `"mibee"`, `"home/security"`

### `mqtt.client_id`
- **Type**: string
- **Default**: `"mibee-nvr"`
- **Description**: MQTT client identifier
- **Example**: `"mibee-nvr"`, `"nvr-client-01"`

### `mqtt.username`
- **Type**: string
- **Optional**: Yes
- **Description**: MQTT broker authentication username
- **Example**: `"mqtt-user"`, `"admin"`

### `mqtt.password`
- **Type**: string
- **Optional**: Yes
- **Description**: MQTT broker authentication password
- **Example**: `"mqtt-password"`

### `mqtt.status_events`
- **Type**: boolean
- **Default**: `false`
- **Description**: Forward whitelisted events (segment completed, camera added/quality, storage health) to `{topic}/event/<event-topic>` so smart-home platforms can consume NVR state. See [MQTT Integration — Status Publishing](./mqtt-integration.md#status-publishing)

## Webhook Trigger Configuration

### `trigger.webhook.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Mount the HMAC-signed HTTP trigger endpoint `POST /api/trigger/webhook/{camera_id}?action=record|stop|snapshot` (public rate-limited group, no BasicAuth — the signature is the credential). See [Webhook Trigger Integration](./webhook-integration.md)

### `trigger.webhook.secret`
- **Type**: string
- **Optional**: required when the webhook trigger is enabled
- **Description**: Pre-shared HMAC-SHA256 key (third parties only ever hold this one key). Supports encrypt-config at rest, same mechanism as `mqtt.password`
- **Example**: `"whsec_xxx"`

### `trigger.webhook.replay_window_s`
- **Type**: int
- **Default**: `300`
- **Description**: Allowed timestamp skew window (seconds, checked in both directions). A captured request only replays inside the window

## WebDAV Configuration

### `webdav.enabled`
- **Type**: boolean
- **Default**: `true`
- **Description**: Enable WebDAV server

### `webdav.path_prefix`
- **Type**: string
- **Default**: `"/dav"`
- **Description**: URL path prefix for WebDAV access
- **Example**: `"/dav"`, `"/ recordings"`

### `webdav.read_write`
- **Type**: boolean
- **Default**: `false`
- **Description**: Allow write operations (PUT, MKCOL, DELETE, etc.)
- **Example**: `true`, `false`

## HLS Configuration

### `hls.write_buffer_size`
- **Type**: integer
- **Default**: 100
- **Description**: Async frame buffer size per stream (units of frames)
- **Example**: `40`, `100`, `200`

### `hls.segment_max_size_mb`
- **Type**: integer
- **Default**: 10
- **Description**: Maximum HLS segment size in megabytes
- **Example**: `5`, `10`, `20`

### `hls.segment_count`
- **Type**: integer
- **Default**: 7
- **Range**: 3-10
- **Description**: Number of HLS segments per stream
- **Example**: `5`, `7`, `10`

### `hls.max_streams`
- **Type**: integer
- **Default**: 4
- **Range**: 1-20
- **RPi Constraint**: Maximum 4 on Raspberry Pi 3B
- **Description**: Global budget of concurrent HLS preview streams — shared by main/sub streams and by all clients. At capacity the least recently used stream is evicted; preview is best-effort and never starves the recording path. Grid tiles on the degrade path, the single-camera live page, double-click expand and mobile clients all share this budget, and the surveillance grid clamps its selectable preview count to it. Editable under Settings → Streaming → "HLS preview budget"; **applies live** to newly started streams without a restart
- **Example**: `4`, `8`, `16`

### `hls.low_latency`
- **Type**: boolean
- **Default**: `true` (leaving it unset counts as enabled)
- **Description**: Enable Low-Latency HLS (LL-HLS) using partial segments for
  reduced latency. Set `false` to serve classic segment-only playlists
  (H.264 → MPEG-TS, H.265 → fMP4) for plain-HLS clients. **Applies live** to
  newly started streams without a restart
- **Note**: Requires `segment_count` >= 7 when enabled (when `low_latency` is
  unset and `segment_count` < 7, the defaults logic raises `segment_count`
  to 7 automatically)
- **Example**: `true`, `false`

### `hls.part_min_duration`
- **Type**: string
- **Default**: `"200ms"`
- **Range**: 100ms-1s
- **Description**: Minimum duration for LL-HLS partial segments
- **Example**: `"200ms"`, `"500ms"`, `"1s"`

## Xiaomi Configuration

### `xiaomi.user_id`
- **Type**: string
- **Required**: Yes (if Xiaomi cameras configured)
- **Description**: Xiaomi cloud account user ID (obtained after authentication)
- **Example**: `"1234567890"`

### `xiaomi.token`
- **Type**: string
- **Required**: Yes (if Xiaomi cameras configured)
- **Description**: Xiaomi passToken for API access (obtained via `/api/xiaomi/auth`)
- **Example**: `"xiaomi_token_123"`

### `xiaomi.region`
- **Type**: string
- **Default**: `"cn"`
- **Description**: Xiaomi cloud region code
- **Options**: `"cn"`, `"sg"`, `"de"`, etc.
- **Example**: `"cn"`, `"sg"`

## Observability Configuration

### `observability.log_level`
- **Type**: string
- **Default**: `"info"`
- **Options**: `"debug"`, `"info"`, `"warn"`, `"error"`
- **Description**: Log level verbosity
- **Example**: `"debug"`, `"info"`, `"error"`

### `observability.log_format`
- **Type**: string
- **Default**: `"text"`
- **Options**: `"json"`, `"text"`
- **Description**: Log output format
- **Example**: `"json"`, `"text"`

### `observability.stdlog_throttle`
- **Type**: string (Go duration)
- **Default**: `"10s"`
- **Options**: any Go duration (e.g. `"10s"`, `"1m"`, `"250ms"`); `"off"` / `"0s"` disables the limit
- **Description**: Rate-limits high-frequency noise lines that third-party
  protocol libraries emit through the standard library logger (e.g.
  gortsplib's `N RTP packets lost` — several lines per second per stream) to
  one line per interval. Unthrottled, this flooded a 24MB journald quota
  twice on production, evicting the unit's own history. Passed lines still
  go out structured (slog Info)
- **Example**: `"10s"`, `"1m"`, `"off"`

### `observability.enable_pprof`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable pprof debug endpoints for performance profiling
- **Note**: Use with caution in production

### `observability.tracing.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable OpenTelemetry distributed tracing. When on: every HTTP
  API request gets a server span (upstream W3C `traceparent` headers are
  honored); recorder connect attempts, merge/cleanup passes, GB28181
  INVITE→BYE sessions and Vision segment pushes emit spans; log lines emitted
  inside an active span automatically carry `otel_trace_id`/`otel_span_id`
  fields (coexisting with the request-scoped `trace_id`)
- **Example**: `true`, `false`

### `observability.tracing.endpoint`
- **Type**: string
- **Required**: yes (when tracing is enabled)
- **Description**: Absolute http(s) OTLP over HTTP trace ingest URL — an
  OpenTelemetry Collector (`:4318/v1/traces`) or any OTLP-compatible backend
- **Example**: `"http://192.168.1.10:4318/v1/traces"`

### `observability.tracing.sample_ratio`
- **Type**: float
- **Default**: `0.1`
- **Range**: 0 < ratio ≤ 1
- **Description**: Head-sampling ratio. Head sampling decides at trace start
  (outcome-based error biasing is tail sampling, a collector concern).
  `1.0` = sample everything
- **Example**: `0.1`, `1.0`

## Streaming Configuration

> **Note**: `streaming.default_protocol` was removed in 0.11.0 (stale values are silently ignored) — the per-camera orchestrator auto-selects the protocol; use the switcher in the player UI to pin one manually.

### `streaming.webrtc.enabled`
- **Type**: boolean
- **Default**: `true`
- **Description**: Enable WebRTC WHEP streaming for low-latency live view
- **Example**: `true`, `false`

### `streaming.webrtc.max_viewers`
- **Type**: integer
- **Default**: 2
- **Range**: 1-10
- **Description**: Maximum number of concurrent WebRTC viewers per stream
- **Example**: `2`, `5`, `10`

### `streaming.webrtc.idle_timeout`
- **Type**: string
- **Default**: `"60s"`
- **Description**: Idle timeout before closing an inactive WebRTC connection
- **Example**: `"30s"`, `"60s"`, `"120s"`

### `streaming.flv.enabled`
- **Type**: boolean
- **Default**: `true`
- **Description**: Enable HTTP-FLV streaming for browser-compatible live view
- **Example**: `true`, `false`

### `streaming.flv.max_viewers`
- **Type**: integer
- **Default**: 10
- **Range**: 1-50
- **Description**: Maximum number of concurrent FLV viewers per stream
- **Example**: `10`, `25`, `50`

### `streaming.flv.idle_timeout`
- **Type**: string
- **Default**: `"60s"`
- **Description**: Idle timeout before closing an inactive FLV connection
- **Example**: `"30s"`, `"60s"`, `"120s"`

### `streaming.flv.gop_cache_size`
- **Type**: integer
- **Default**: 1
- **Description**: Number of GOPs to cache for instant FLV playback on viewer connect
- **Example**: `1`, `2`, `5`

## WebSocket Configuration

### `websocket.max_viewers`
- **Type**: integer
- **Default**: 10
- **Description**: Maximum number of concurrent WebSocket viewers per stream
- **Example**: `10`, `20`, `50`

### `websocket.write_buf_size`
- **Type**: integer
- **Default**: 100
- **Description**: Write buffer size for WebSocket frames (units of frames)
- **Example**: `100`, `200`, `500`

### `websocket.idle_timeout`
- **Type**: duration
- **Default**: `60s`
- **Description**: Idle timeout before closing an inactive WebSocket connection
- **Example**: `30s`, `60s`, `120s`

## Health Configuration

### `health.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable camera health monitoring system
- **Example**: `true`, `false`

### `health.events_retention`
- **Type**: string
- **Default**: `"720h"` (30 days)
- **Description**: How long to retain health monitoring events
- **Example**: `"720h"`, `"168h"`, `"720h"`

### `health.events_max_count`
- **Type**: integer
- **Default**: `10000`
- **Range**: 1–1000000
- **Description**: Maximum number of health events kept in the database. Health events use a time + count dual cap: rows older than `events_retention` are deleted, and any rows beyond the newest `events_max_count` are trimmed oldest-first during cleanup.
- **Example**: `10000`, `5000`

### `health.goroutine_baseline`
- **Type**: integer
- **Default**: `300`
- **Description**: Baseline of the `/api/health` goroutine tripwire (threshold = baseline + per-camera coefficient × number of cameras). The defaults fit the observed workload (~85 goroutines per recording camera); pure-forwarder small boxes can lower it
- **Example**: `300`, `100`

### `health.goroutine_per_camera`
- **Type**: integer
- **Default**: `150`
- **Description**: Per-camera coefficient of the goroutine tripwire. Deployments with sub-stream consumers, cascade, or relay targets run more goroutines per camera — raise it accordingly
- **Example**: `150`, `300`

### `health.alerts.cooldown`
- **Type**: string
- **Default**: `"5m"`
- **Description**: Cooldown period between consecutive health alerts
- **Example**: `"1m"`, `"5m"`, `"10m"`

### `health.alerts.mqtt`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable MQTT publishing for health alerts
- **Example**: `true`, `false`

### `health.layer1.offline_threshold`
- **Type**: string
- **Default**: `"30s"`
- **Description**: Time without any data before a camera is considered offline
- **Example**: `"15s"`, `"30s"`, `"60s"`

### `health.layer2.bitrate_change_threshold`
- **Type**: float
- **Default**: 0.5
- **Range**: 0-1
- **Description**: Normalized bitrate change threshold for quality anomaly detection. A value of 0.5 means a 50% change triggers a quality event.
- **Example**: `0.3`, `0.5`, `0.8`

### `health.layer2.min_fps`
- **Type**: integer
- **Default**: 5
- **Description**: Minimum acceptable FPS for a healthy camera
- **Example**: `5`, `10`, `15`

### `health.layer2.max_idr_interval`
- **Type**: string
- **Default**: `"60s"`
- **Description**: Maximum allowed interval between IDR frames before triggering a health event
- **Example**: `"30s"`, `"60s"`, `"120s"`

### `health.layer2_5.freeze_timeout`
- **Type**: string
- **Default**: `"10s"`
- **Description**: Timeout for detecting a frozen video stream (streaming data but no motion)
- **Example**: `"5s"`, `"10s"`, `"30s"`

### `health.auto_remediation.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable automatic camera restart when health issues are detected
- **Example**: `true`, `false`

### `health.auto_remediation.max_restarts_per_hour`
- **Type**: integer
- **Default**: 3
- **Description**: Maximum number of automatic camera restarts per hour
- **Example**: `3`, `5`, `10`

### `health.auto_remediation.cooldown_minutes`
- **Type**: integer
- **Default**: 5
- **Description**: Cooldown in minutes between automatic remediation actions
- **Example**: `5`, `10`, `30`

### `health.auto_remediation.blacklist_hours`
- **Type**: integer
- **Default**: 1
- **Description**: Hours to blacklist a camera from auto-remediation after exceeding the restart limit
- **Example**: `1`, `2`, `24`

### `health.auto_remediation.global_max_per_min`
- **Type**: integer
- **Default**: 10
- **Description**: Global maximum number of remediation actions per minute across all cameras
- **Example**: `10`, `20`, `50`

### `health.auto_remediation.rediscovery_rescan_minutes`
- **Type**: integer
- **Default**: 5
- **Description**: While a camera is blacklisted, re-attempt IP rediscovery every N minutes. Without this, a camera that comes back online mid-blacklist (e.g. power restored) is not recovered until the full `blacklist_hours` elapses — rediscovery only scanned once at the blacklist moment. Each rescan is a bounded network sweep (≤30s, ≤16 parallel probes). Set to 0 to disable (legacy single-scan behavior).
- **Example**: `5`, `10`, `0` (disabled)

### `health.auto_remediation.reconnecting_timeout_minutes`
- **Type**: integer
- **Default**: `0` (use default: 10 minutes)
- **Description**: How long a recorder may stay in the "reconnecting" state before auto-remediation treats it as a dead-end and triggers a hard restart (which can then escalate to blacklist + IP rediscovery). A recorder's own reconnect loop never escalates to StatusError — without this gate, a camera whose IP changed would loop forever and rediscovery would never fire

### `health.auto_remediation.rediscovery_rescan_max_minutes` / `health.auto_remediation.rediscovery_rescan_backoff`
- **Type**: integer / float
- **Default**: `0` (use default: 60 minutes) / `2.0` (must be ≥1.0)
- **Description**: Exponential backoff for blacklist-period rescans — after each consecutive "device not found" the rescan interval is multiplied by `rediscovery_rescan_backoff`, capped at `rediscovery_rescan_max_minutes` (default sequence 5→10→20→40→60 minutes). Prevents permanently-dead cameras from sustaining a full-/24 scan every 5 minutes indefinitely, which hammered disk IO on RPi-class hosts

### `health.auto_remediation.rediscovery_max_scan_misses`
- **Type**: integer
- **Default**: `0` (unlimited rescans, bounded by the backoff cap)
- **Description**: When > 0, periodic rescans stop entirely after this many consecutive "not found" results — the camera is assumed permanently offline and must be recovered via manual `POST /api/cameras/{id}/rediscover`

### `health.rediscovery.probe_ports`
- **Type**: integer list
- **Default**: `[80, 8080, 8899]`
- **Description**: Non-standard ONVIF port sweep for IP self-healing. The camera's last-known port (parsed from its stored endpoint, default 80) is ALWAYS probed first; after that, each candidate host is also probed on this list — so a camera whose ONVIF service runs on a non-standard port (e.g. 8080 on MiBeeCam/Hisilicon-style devices, 8899 on TVT-style) is still relocated after an IP change even when its stored endpoint carries no port. An explicit list replaces the defaults. Capped at 8 entries: every extra port multiplies probe cost (candidates × ports) against `max_duration`.
- **Example**: `[80, 8080, 8899]`, `[80, 8080]`

### `health.rediscovery.max_parallel` / `health.rediscovery.probe_timeout`
- **Type**: integer / string
- **Default**: `16` / `"2s"`
- **Description**: IP self-healing scan parameters — `max_parallel` is the concurrent unicast probe count (RPi 3B friendly); `probe_timeout` is the per-IP probe timeout

## Auto-Discover Configuration

When enabled, the NVR discovers ONVIF cameras joining the LAN in the background and enrolls them automatically — no manual "scan" button needed (Hikvision-NVR-style plug-and-play). **Off by default**; opt in explicitly.

### Operating modes

Two modes run in parallel:
- **Passive Hello listener** (`listen_for_hello`): a resident UDP 3702 multicast listener that reacts the instant a device announces itself via WS-Discovery Hello (zero latency).
- **Active periodic Probe** (`scan_interval`): a multicast Probe sweep every N seconds, as a fallback.

### Credential handling (activation_state)

After discovering a device, the NVR connects and classifies it:
- **Unauthenticated devices** (e.g. ESP32 MiBeeCam): activated immediately, recording starts right away.
- **Authenticated devices**: if `default_username`/`default_password` are configured and valid, activated immediately; otherwise marked **pending activation** (`activation_state: pending_activation`) — enrolled but **not recording**. The UI shows a "Pending Activation" badge; the user supplies credentials and clicks "Activate" to start recording.

### `auto_discover.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable background auto-discovery and auto-enrollment. Off by default to avoid enrolling devices on unfamiliar networks.
- **Example**: `true`

### `auto_discover.scan_interval`
- **Type**: integer (seconds)
- **Default**: `60`
- **Minimum**: `30` (values below 30 are clamped, to respect RPi-3B resources)
- **Description**: Active Probe sweep period. The passive Hello listener is unaffected by this value (it responds instantly).
- **Example**: `60`, `120`

### `auto_discover.listen_for_hello`
- **Type**: boolean
- **Default**: `true` (when auto_discover is enabled)
- **Description**: Enable the passive Hello listener (zero-latency discovery). Disable for active-sweep-only mode (lower resource, higher latency).
- **Example**: `true`, `false`

### `auto_discover.network_interface`
- **Type**: string
- **Default**: `""` (kernel default multicast interface)
- **Description**: Bind the discovery sockets to a specific NIC (e.g. `eth0`, `end0`). Set when the NVR is multi-homed and cameras live on a non-default interface, otherwise multicast may go out the wrong NIC.
- **Example**: `"eth0"`, `""`

### `auto_discover.default_username` / `default_password`
- **Type**: string
- **Default**: `""`
- **Description**: Default credentials tried against authenticated ONVIF devices during discovery. On success the device is activated immediately; on failure (or if blank) the device is added as pending activation.
- **Example**: `username: "admin"`, `password: "admin123"`

### `auto_discover.ignore_scopes`
- **Type**: list of strings
- **Default**: `[]`
- **Description**: Deny-list of ONVIF scope substrings. A device whose scopes contain any entry is skipped (never auto-added). Useful to exclude a specific hardware line.
- **Example**: `["hardware/LegacyCam"]`

### Full example

```yaml
auto_discover:
  enabled: true
  scan_interval: 60
  listen_for_hello: true
  network_interface: ""
  default_username: "admin"
  default_password: "admin123"
  ignore_scopes:
    - "hardware/LegacyCam"
```

> You can also configure this via **Settings → Features → Auto-Discover Cameras** in the Web UI (changes persist to YAML automatically). The password is never returned over the API (the UI only shows whether one is set).

## Remote Log Configuration

### `remote_log.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable remote log shipping (e.g. to VictoriaLogs)
- **Example**: `true`, `false`

### `remote_log.endpoint`
- **Type**: string
- **Required**: Yes (if enabled)
- **Description**: Remote log endpoint URL (e.g. VictoriaLogs insert URL)
- **Example**: `"http://localhost:9428/insert/jsonline"`

### `remote_log.format`
- **Type**: string
- **Default**: `"jsonline"`
- **Options**: `"jsonline"`, `"loki"`, `"otlp"`
- **Description**: Log shipping format. `otlp` exports via OpenTelemetry
  OTLP/HTTP — `endpoint` then points at the OTLP logs ingest (VictoriaLogs
  `/opentelemetry/v1/logs`, or any OpenTelemetry Collector on `:4318/v1/logs`),
  and records emitted inside an active trace span automatically carry trace
  correlation fields
- **Example**: `"jsonline"`, `"loki"`, `"otlp"`

## AI Configuration

Browser-side AI detection (ONNX Runtime Web) — the backend `ai:` block is a config + ROI-zone store only; no inference runs on the server.

### `ai.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Master switch for the AI detection feature. When off, the browser detector stays dormant regardless of the other `ai:` keys.
- **Example**: `true`

### `ai.model_url`
- **Type**: string
- **Default**: `"/models/yolo11n.onnx"`
- **Description**: URL/path of the ONNX model the browser-side detector loads. (There is no `ai.model_path` key.)
- **Example**: `"/models/yolo11n.onnx"`

### `ai.frame_skip_rate`
- **Type**: integer
- **Default**: 10 (run inference on every 10th frame)
- **Description**: Number of frames to skip between AI inference runs
- **Example**: `5`, `10`, `20`

### `ai.confidence_threshold`
- **Type**: float
- **Default**: 0.5
- **Range**: 0.0-1.0
- **Description**: Minimum confidence threshold for AI detection results
- **Example**: `0.5`, `0.7`, `0.9`

## RTMP Configuration

### `rtmp.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable RTMP ingest server for receiving push streams
- **Example**: `true`, `false`

### `rtmp.port`
- **Type**: integer
- **Default**: 1935
- **Range**: 1-65535
- **Description**: RTMP server listen port
- **Example**: `1935`, `1936`

### `rtmp.stream_keys`
- **Type**: map (string → string)
- **Optional**: Yes
- **Description**: Mapping of camera IDs to stream keys for RTMP authentication
- **Example**:
  ```yaml
  rtmp:
    stream_keys:
      cam1: "my-stream-key-1"
      cam2: "my-stream-key-2"
  ```

## SRT Configuration

### `srt.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable SRT listener for receiving MPEG-TS streams
- **Example**: `true`, `false`

### `srt.port`
- **Type**: integer
- **Default**: 9000
- **Range**: 1-65535
- **Description**: SRT listener listen port
- **Example**: `9000`, `9001`

### `srt.streams`
- **Type**: array of objects
- **Optional**: Yes
- **Description**: SRT stream mappings defining how incoming SRT streams are routed to cameras
- **Fields**:
  - **`camera_id`** (string, required) — Target camera ID
  - **`mode`** (string, required, options: `"listener"`/`"caller"`) — SRT mode
  - **`address`** (string, required for caller mode) — Remote SRT address
  - **`passphrase`** (string, optional) — AES encryption passphrase
  - **`stream_id`** (string, optional) — SRT stream ID for caller mode
- **Example**:
  ```yaml
  srt:
    streams:
      - camera_id: "cam1"
        mode: "listener"
      - camera_id: "cam2"
        mode: "caller"
        address: "192.168.1.100:9000"
  ```

## Metrics Auth Configuration

### `metrics_auth.username`
- **Type**: string
- **Optional**: Yes
- **Description**: Username for /metrics endpoint BasicAuth. When set (with password), the /metrics endpoint becomes authenticated; otherwise it stays public.
- **Example**: `"admin"`

### `metrics_auth.password`
- **Type**: string
- **Optional**: Yes
- **Description**: Password (plaintext) for /metrics endpoint BasicAuth. Mutually exclusive with password_hash.
- **Example**: `"metrics-password"`

### `metrics_auth.password_hash`
- **Type**: string
- **Optional**: Yes
- **Description**: bcrypt-hashed password for /metrics endpoint BasicAuth. Takes precedence over password.
- **Example**: `"$2a$10$..."`

## Transcoding Configuration

### `transcoding.enabled`
- **Type**: boolean
- **Default**: `false`
- **Description**: Enable FFmpeg-based transcoding globally
- **Example**: `true`, `false`

### `transcoding.ffmpeg_path`
- **Type**: string
- **Optional**: Yes
- **Description**: Path to FFmpeg binary. Auto-detected if not specified.
- **Example**: `"/usr/bin/ffmpeg"`

### `transcoding.max_workers`
- **Type**: integer
- **Default**: 1
- **Range**: 1-4
- **Description**: Maximum number of concurrent transcoding jobs
- **Example**: `1`, `2`, `4`

### `transcoding.download_mirror`
- **Type**: string
- **Optional**: Yes
- **Description**: Overrides the FFmpeg static-build host (base URL) — same semantics as `update.download_mirror`; the per-platform filename is appended. Empty = the official build site.
- **Example**: `"https://mirror.example.com/ffmpeg"`

### `transcoding.job_timeout`
- **Type**: string
- **Default**: `"30m"`
- **Range**: 1s-4h
- **Description**: Per-job timeout for transcoding operations
- **Example**: `"10m"`, `"30m"`, `"1h"`

### `transcoding.history_retention`
- **Type**: string
- **Default**: `"168h"` (7 days; an empty value is replaced by this default at startup)
- **Description**: How long to retain transcoding job history.
- **Minimum**: 24h
- **Example**: `"168h"`, `"720h"`
### `transcoding.min_segment_duration_s`
- **Type**: integer
- **Default**: `0` (off)
- **Range**: 0–3600
- **Description**: Minimum segment duration floor for auto-enqueued transcodes (#848): reconnect fragments from flapping cameras (~7s) cost nearly as much to transcode as they contain, so shorter segments are not enqueued. Note: skipped fragments still fold into rolling-merge buckets whose output is never re-enqueued (it keeps the original codec) — enable only when that trade-off is acceptable.
- **Example**: `30`

## Update Configuration

In-app version check. This is the **sensing layer only** by default: the app polls GitHub Releases, compares the latest tag to the running version, and surfaces the result in the Web UI — it never executes an upgrade unless `auto_apply` is explicitly enabled. See [Auto-Update](deployment-autoupdate.md).

### `update.enabled`
- **Type**: boolean
- **Default**: `true`
- **Description**: Gate the background version check.

### `update.channel`
- **Type**: string
- **Default**: `"stable"`
- **Description**: Release stream. `"stable"` queries `/releases/latest` (excludes prereleases); `"beta"` lists releases and includes prereleases. Only `"stable"` is implemented for now.

### `update.check_interval`
- **Type**: string (Go duration)
- **Default**: `"1h"`
- **Description**: How often the background poller hits GitHub.

### `update.repo`
- **Type**: string
- **Default**: `"Mi-Bee-Studio/MiBeeNvr"`
- **Description**: The `owner/name` GitHub repository to check.

### `update.auto_apply`
- **Type**: boolean
- **Default**: `false`
- **Description**: Opt-in EXECUTION of bare-metal upgrades (#647). When true AND the deployment is bare-metal systemd, a newly detected stable release is installed via the `mibee-nvr-update.service` root helper (polkit-authorized), with sha256+ed25519 verification and automatic rollback to the previous binary if the upgraded service fails its health gate. Docker, dev and beta builds never self-update (a container is immutable — use Watchtower or the NAS app store); self-update is Linux-only, so desktop builds (Windows/macOS) refuse it and update by downloading a new release manually. See [Auto-Update](deployment-autoupdate.md).
- **Example**: `true`

### `update.download_mirror`
- **Type**: string
- **Default**: empty (GitHub official)
- **Description**: Base URL that replaces `https://github.com` for release-artifact downloads (#649) — bare-metal auto-upgrade reliability on networks where GitHub is slow/unreachable. The `{repo}/releases/download/...` path is preserved underneath it, so a ghproxy-style prefix or a self-hosted path-preserving mirror both fit. The version CHECK still goes to the GitHub API; all artifacts (binary + checksums + signature) come from the same origin and mirror failures never fall back to GitHub.
- **Example**: `"https://mirror.example.com/github"`

## Extensions Configuration

`extensions` is a generic key-value map for external module configuration passthrough.
MiBeeNvr core does NOT read or validate these values.

### `extensions`

```yaml
extensions:
  # example_key: example_value
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `extensions` | `map[string]any` | `nil` | Generic passthrough for external module config. Core NVR does not read or validate. |

---

## Camera Protocol Examples

### RTSP Camera
```yaml
cameras:
  - id: "front-door"
    name: "Front Door Camera"
    protocol: "rtsp"
    encoding: "h264"
    url: "rtsp://192.168.1.100:554/stream"
    username: "admin"
    password: "camera-password"
    recording_enabled: true
    sub_stream_url: "rtsp://192.168.1.100:554/stream2"
    snapshot_url: "http://192.168.1.100:8080/snapshot"
```

### HTTP JPEG Camera
```yaml
cameras:
  - id: "backyard"
    name: "Back Yard Camera"
    protocol: "http"
    encoding: "jpeg"
    url: "http://192.168.1.101/capture"
    sample_interval: 1
    recording_enabled: true
```

### ONVIF Camera
```yaml
cameras:
  - id: "lobby"
    name: "Lobby Camera"
    protocol: "onvif"
    url: "http://192.168.1.102:80/onvif/device_service"
    recording_enabled: true
    # Optional: specify encoding
    encoding: "h264"
    # Optional: specify stream encoding
    stream_encoding: "H264"
```

### Xiaomi Camera
```yaml
xiaomi:
  user_id: "1234567890"
  token: "xiaomi_token_123"
  region: "cn"

cameras:
  - id: "xiaomi-cam"
    name: "Xiaomi Camera"
    protocol: "xiaomi"
    encoding: "h264"
    did: "xiaomi_device_id"
    vendor: "cs2"
    recording_enabled: true
```

## Migration from Legacy Format

Combined protocol strings like `"rtsp_h264"` are rejected with a validation error since 0.10.0. Migrate to the separate `protocol` and `encoding` fields:

```yaml
# Old combined format (rejected since 0.10.0)
cameras:
  - id: "cam1"
    protocol: "rtsp_h264"
    url: "rtsp://..."

# Migrate to the new format:
# protocol: "rtsp"
# encoding: "h264"
```

## Validation Rules

The configuration is validated on startup with these constraints:

- **Camera IDs**: Must be unique across all cameras
- **Camera URLs**: Must have valid scheme (http/rtsp) and host
- **Camera Protocols**: Protocol/encoding combinations must be valid (rtsp+h264/h265/mjpeg, http+jpeg, onvif+h264/h265, xiaomi+h264/h265, timelapse)
- **ONVIF Cameras**: Must have either URL or onvif_endpoint
- **Xiaomi Cameras**: Must have xiaomi.token configured
- **Port Numbers**: Must be in range 1-65535
- **Segment Duration**: Maximum 30 seconds on RPi 3B
- **Storage Durability**: Must be `"strict"` or `"relaxed"` (empty = strict default)
- **Remote Object Storage**: When `storage.remote.enabled` — `endpoint_url` (valid URL), `bucket`, `access_key_id`, `secret_access_key` required; `upload.max_concurrency` 0-8; `upload.scan_interval_s` 0-3600; `upload.min_age_s` 60-86400; `upload.backlog_limit` >= 0; `evict.after_days` >= 0
- **Memory**: `soft_limit_bytes` must be 0 (automatic) or at least 64MiB
- **Retention Days**: Must be between 1 and 3650
- **Disk Threshold**: Must be between 50% and 99%
- **Merge Configuration**: All duration fields must be valid; min_segments_to_merge >= 2
- **HLS Configuration**:
  - Segment count: 3-10
  - Max streams: 1-20 (4 on RPi 3B)
  - Low-latency requires segment_count >= 7
  - Part min duration: 100ms-1s
- **Streaming Configuration**:
  - Default protocol must be one of: hls, ll-hls, webrtc, flv
  - WebRTC max viewers: 1-10
  - FLV max viewers: 1-50
- **WebSocket Configuration**: max_viewers > 0, write_buf_size > 0, idle_timeout > 0
- **Health Configuration**: All duration fields must be valid when health is enabled
- **Remote Log Configuration**: endpoint required when enabled; format must be jsonline or loki
- **Transcoding Configuration**: max_workers 1-4; job_timeout 1s-4h; history_retention >= 24h; min_segment_duration_s 0-3600
- **SRT Configuration**: port 1-65535; stream mode must be listener or caller
- **Camera Health Overrides**: All duration fields must be valid; bitrate_change_threshold 0-1; min_fps >= 0
- **Camera Motion Source**: must be `"nvr"` or `"camera:onvif"`; `camera:onvif` requires an onvif-protocol camera
- **Camera Timelapse**: interval >= 1s; merge_mode must be auto/mp4/jpeg; merge_output_fps 1-60
- **Camera Transcoding**: target_codec must be h264 or h265; preset must be ultrafast/faster/medium

## File Paths and Locations

- **Default config path**: `./mibee-nvr.yaml`
- **Default storage**: `/var/lib/mibee-nvr`
- **Recordings**: `{root_dir}/recordings/{encoding}/{camera_id}/`
- **Segments**: `{root_dir}/recordings/{encoding}/{camera_id}/`
- **Snapshots**: `{root_dir}/snapshots/{camera_id}/`
- **WebDAV**: `{root_dav}{root_dir}/` (where root_dav is reverse proxy path)

### Per-account camera/group whitelist

Non-admin accounts may restrict which cameras they can see via `cameras` (exact camera IDs) and `groups` (camera group names from `cameras.group_name`). Empty lists mean full access (backward compatible); admins are always unrestricted. Enforced on camera-scoped API routes (`403`) and filtered from camera/recordings/timeline lists. Manageable from **Settings → Users & permissions** and `POST/PUT /api/auth/users`.

```yaml
auth:
  users:
    - username: family
      password_hash: "$2a$10$..."
      role: viewer
      cameras: ["front-door"]   # optional exact IDs
      groups: ["indoor"]        # optional group names (union with cameras)
```

## Quick Configuration

### Basic Setup
```yaml
server:
  listen: ":9090"
storage:
  root_dir: "/var/lib/mibee-nvr"
  segment_duration: "30s"
auth:
  username: "admin"
  password: "your-password-here"
cameras:
  - id: "cam1"
    name: "Camera 1"
    protocol: "rtsp"
    encoding: "h264"
    url: "rtsp://192.168.1.100:554/stream"
    recording_enabled: true
cleanup:
  retention_days: 30
  disk_threshold_percent: 85
```

### Complete Setup with All Features
```yaml
server:
  listen: ":9090"
storage:
  root_dir: "/mnt/data/nvr"
  segment_duration: "30s"
auth:
  username: "admin"
  password_hash: "$2a$10$N9qo8uLOickgx2ZMRZoMy..."
cameras:
  - id: "front-door"
    name: "Front Door"
    protocol: "rtsp"
    encoding: "h264"
    url: "rtsp://192.168.1.100:554/stream"
    recording_enabled: true
    sub_stream_url: "rtsp://192.168.1.100:554/sub"
    audio_enabled: true
    transcoding:
      enabled: true
      target_codec: "h264"
      preset: "ultrafast"
  - id: "xiaomi-cam"
    name: "Xiaomi Camera"
    protocol: "xiaomi"
    encoding: "h264"
    did: "xiaomi_device_id"
    vendor: "cs2"
    recording_enabled: true
xiaomi:
  user_id: "1234567890"
  token: "xiaomi_token_123"
  region: "cn"
cleanup:
  retention_days: 30
  disk_threshold_percent: 90
merge:
  enabled: true
  check_interval: "1h"
  batch_limit: 200
ftp:
  enabled: true
  port: 2121
mqtt:
  enabled: true
  broker: "tcp://192.168.1.100:1883"
  topic: "mibee"
webdav:
  enabled: true
  read_write: false
hls:
  max_streams: 4
  low_latency: true
streaming:
  webrtc:
    enabled: true
    max_viewers: 2
  flv:
    enabled: true
    max_viewers: 10
websocket:
  max_viewers: 10
health:
  enabled: true
  layer1:
    offline_threshold: "30s"
observability:
  log_level: "info"
```