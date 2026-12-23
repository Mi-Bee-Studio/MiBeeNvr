package config

import (
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// applyConfigDefaults contains the full per-subsystem default-setting logic,
// extracted from ApplyDefaults() for readability. Each section applies zero-value
// checks in declaration order. All mutations go through the *Config pointer.
func applyConfigDefaults(cfg *Config) {
	// Camera time-sync defaults (#time-sync).
	applyTimeSyncDefaults(cfg)
	// Timezone
	if cfg.Timezone == "" {
		cfg.Timezone = "Local"
	}
	// Server
	if cfg.Server.BatchConcurrency <= 0 {
		cfg.Server.BatchConcurrency = 2
	}
	if strings.TrimSpace(cfg.Server.Listen) == "" {
		cfg.Server.Listen = DefaultListenAddr
	}

	// NVR_LISTEN_PORT overrides server.listen (env wins over the config file —
	// 12-factor). Docker host-network deployments need this because ONVIF WS-Discovery
	// multicast forces network_mode: host, which makes Docker port mapping impossible;
	// users change the port via a single compose env var instead of editing the YAML.
	// Accepts both "9091" and ":9091". See issue #269, docs/zh/deployment-faq.md Q2.
	if env := strings.TrimSpace(os.Getenv("NVR_LISTEN_PORT")); env != "" {
		if !strings.HasPrefix(env, ":") {
			env = ":" + env
		}
		cfg.Server.Listen = env
	}
	// NVR_LISTEN_HOST pins the bind host of every TCP listener (env wins over
	// the config file). The fnOS package sets 0.0.0.0 unless the user enables
	// public IPv6 in the install wizard; ListenAddr applies the same host to
	// the RTSP-output and FTP listeners.
	cfg.Server.Listen = ApplyListenHost(cfg.Server.Listen)
	// The optional HTTPS listener is part of the same web service: pin it too.
	if cfg.Server.TLSListen != "" {
		cfg.Server.TLSListen = ApplyListenHost(cfg.Server.TLSListen)
	}
	// NVR_FRAME_ANCESTORS overrides security.frame_ancestors (env wins over the
	// config file). Lets NAS platforms that embed the UI in a cross-origin iframe
	// (fnOS desktop: the desktop page is served from a different origin than the
	// NVR's :9090) whitelist the embedder without editing the YAML, e.g.
	//   NVR_FRAME_ANCESTORS="http://192.168.1.10 http://192.168.1.11"
	// Empty/unset keeps the default 'self' (no cross-origin framing).
	if env := strings.TrimSpace(os.Getenv("NVR_FRAME_ANCESTORS")); env != "" {
		cfg.Security.FrameAncestors = env
	}
	// NVR_UNIX_SOCKET overrides server.unix_socket (env wins over the config
	// file). Set by the fnOS app lifecycle script: the fnOS unified gateway
	// forwards authenticated requests to a Unix socket inside the app's target
	// directory (see docs/core-concepts gateway-registration).
	if env := strings.TrimSpace(os.Getenv("NVR_UNIX_SOCKET")); env != "" {
		cfg.Server.UnixSocket = env
	}
	// NVR_BASE_PATH overrides server.base_path (env wins over the config
	// file). "/app/mibee-nvr" on fnOS — the unified-gateway prefix the SPA is
	// served under. Normalized to a leading slash and no trailing slash.
	if env := strings.TrimSpace(os.Getenv("NVR_BASE_PATH")); env != "" {
		cfg.Server.BasePath = NormalizeBasePath(env)
	}
	if cfg.Server.BasePath != "" {
		cfg.Server.BasePath = NormalizeBasePath(cfg.Server.BasePath)
	}
	// NVR_STORAGE_CANDIDATES (colon-separated container paths, #395): extra
	// storage locations the host platform granted the app (fnOS user-authorized
	// directories, mounted by the lifecycle script under /media/*). Informational
	// only — surfaced via /api/storage/candidates for the settings UI.
	//
	// Stale-entry pruning: when the env var is ABSENT, persisted candidates
	// that no longer exist on disk are dropped — a granted-and-later-removed
	// platform mount used to linger in the yaml forever and keep offering a
	// dead choice in the settings UI (switching to it crash-looped the app at
	// db init). Entries from a present env var are kept verbatim: the env is
	// the platform's current truth, re-delivered on every start.
	if env := strings.TrimSpace(os.Getenv("NVR_STORAGE_CANDIDATES")); env != "" {
		var candidates []string
		for _, p := range strings.Split(env, ":") {
			if p = strings.TrimSpace(p); p != "" {
				candidates = append(candidates, p)
			}
		}
		if len(candidates) > 0 {
			cfg.Storage.Candidates = candidates
		}
	} else {
		var kept []string
		for _, p := range cfg.Storage.Candidates {
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				kept = append(kept, p)
			}
		}
		cfg.Storage.Candidates = kept
	}
	// Device identity (#330): the name defaults to the system hostname and is
	// intentionally NOT persisted (an explicit server.device_name overrides it;
	// a hostname change is reflected on the next restart). The ID itself is
	// generated and persisted by Load via ensureDeviceIdentity because it must
	// stay stable across restarts.
	if cfg.Server.DeviceName == "" {
		if hn, err := os.Hostname(); err == nil && hn != "" {
			cfg.Server.DeviceName = hn
		}
	}
	// LAN discovery (#333/#334): mDNS registration + UDP broadcast responder
	// on by default — they carry no more information than the already-public
	// GET /api/health.
	if cfg.Server.Discovery.UDP.Enabled == nil {
		enabled := true
		cfg.Server.Discovery.UDP.Enabled = &enabled
	}
	if cfg.Server.Discovery.UDP.Port == 0 {
		cfg.Server.Discovery.UDP.Port = DefaultUDPPort
	}
	if cfg.Server.Discovery.MDNS.Enabled == nil {
		enabled := true
		cfg.Server.Discovery.MDNS.Enabled = &enabled
	}
	// RTSP output server (#522): off by default. It is an extra always-on
	// listener on a low-power box; users who need pull URLs enable it in
	// Settings → Streaming (the card edits server.rtsp.*). A bind failure
	// (e.g. MediaMTX already on 8554) logs an error without affecting the
	// rest of the app.
	if cfg.Server.RTSP.Enabled == nil {
		enabled := false
		cfg.Server.RTSP.Enabled = &enabled
	}
	if cfg.Server.RTSP.Port == 0 {
		cfg.Server.RTSP.Port = 8554
	}
	// Sub-stream ingest (#513): zero-cost until a quality=sub consumer
	// arrives; defaults keep an idle session warm briefly so UI grid
	// close/reopen doesn't churn the camera.
	if cfg.Server.SubStream.IdleTimeoutS == 0 {
		cfg.Server.SubStream.IdleTimeoutS = 30
	}
	if cfg.Server.SubStream.ReadyTimeoutS == 0 {
		cfg.Server.SubStream.ReadyTimeoutS = 8
	}
	// Storage
	if strings.TrimSpace(cfg.Storage.RootDir) == "" {
		cfg.Storage.RootDir = DefaultDataDir
	}
	if strings.TrimSpace(cfg.Storage.SegmentDuration) == "" {
		cfg.Storage.SegmentDuration = "30s"
	}
	// Cleanup
	if cfg.Cleanup.RetentionDays == 0 {
		cfg.Cleanup.RetentionDays = 30
	}
	if strings.TrimSpace(cfg.Cleanup.CheckInterval) == "" {
		cfg.Cleanup.CheckInterval = "1h"
	}
	if cfg.Cleanup.DiskThresholdPercent == 0 {
		// 85% avoids the HDD performance cliff that starts around 90%+ full,
		// where random writes during SQLite checkpoints + segment merges start
		// contending with sequential recording writes for head seeks.
		cfg.Cleanup.DiskThresholdPercent = 85
	}
	// Auth - rate limit defaults
	if cfg.Auth.RateLimit.MaxFailures == 0 {
		cfg.Auth.RateLimit.MaxFailures = 20
	}
	if cfg.Auth.RateLimit.WindowMinutes == 0 {
		cfg.Auth.RateLimit.WindowMinutes = 1
	}
	// Auth - local bypass defaults to OFF. Enabling it lets browsers on the NVR
	// host machine (loopback, no proxy headers) skip the login page, but it MUST
	// stay off behind a reverse proxy or Docker published port — there every
	// proxied request arrives from 127.0.0.1 and would bypass auth entirely.
	if cfg.Auth.LocalBypass == nil {
		v := false
		cfg.Auth.LocalBypass = &v
	}
	// FTP: off by default (minimal out-of-the-box service set for low-power
	// devices). Enable it in Settings → Services when file upload/access is
	// actually needed.
	if cfg.FTP.Enabled == nil {
		cfg.FTP.Enabled = new(bool)
		*cfg.FTP.Enabled = false
	}
	if cfg.FTP.Port == 0 {
		cfg.FTP.Port = 2121
	}
	if strings.TrimSpace(cfg.FTP.PassivePortRange) == "" {
		cfg.FTP.PassivePortRange = "2122-2140"
	}
	// DLNA — default off; only the port carries a default
	if cfg.DLNA.Port == 0 {
		cfg.DLNA.Port = 49152
	}
	// SIP doorbell (#971) — default off
	if cfg.Doorbell.Listen == "" {
		cfg.Doorbell.Listen = ":5070"
	}
	if cfg.Doorbell.Realm == "" {
		cfg.Doorbell.Realm = "mibee-nvr"
	}
	if cfg.Doorbell.Transport == "" {
		cfg.Doorbell.Transport = "udp"
	}
	if cfg.Doorbell.RingTimeout == "" {
		cfg.Doorbell.RingTimeout = "60s"
	}
	if cfg.Doorbell.Outbound != nil && cfg.Doorbell.Outbound.Expires == "" {
		cfg.Doorbell.Outbound.Expires = "300s"
	}
	// MQTT
	// default false already
	// WebDAV: off by default (same minimal-service policy as FTP). Enable it
	// in Settings → Storage when file access is needed.
	if cfg.WebDAV.Enabled == nil {
		cfg.WebDAV.Enabled = new(bool)
		*cfg.WebDAV.Enabled = false
	}
	if strings.TrimSpace(cfg.WebDAV.PathPrefix) == "" {
		cfg.WebDAV.PathPrefix = "/dav"
	}
	// Xiaomi
	if cfg.Xiaomi.Region == "" {
		cfg.Xiaomi.Region = "cn"
	}
	// Observability
	if strings.TrimSpace(cfg.Observability.LogLevel) == "" {
		cfg.Observability.LogLevel = "info"
	}
	if strings.TrimSpace(cfg.Observability.LogFormat) == "" {
		cfg.Observability.LogFormat = "text"
	}
	if strings.TrimSpace(cfg.Observability.StdlogThrottle) == "" {
		cfg.Observability.StdlogThrottle = "10s"
	}
	// Tracing defaults: head-sampling ratio 0.1 when unset (zero value).
	if cfg.Observability.Tracing.SampleRatio <= 0 {
		cfg.Observability.Tracing.SampleRatio = 0.1
	}
	// EnablePprof / Tracing.Enabled default to false (zero value)
	// Version
	// HLS defaults
	if cfg.HLS.WriteBufferSize <= 0 {
		cfg.HLS.WriteBufferSize = 100
	}
	if cfg.HLS.SegmentMaxSizeMB <= 0 {
		cfg.HLS.SegmentMaxSizeMB = 10
	}
	if cfg.HLS.SegmentCount <= 0 {
		cfg.HLS.SegmentCount = 7
	}
	if cfg.HLS.MaxStreams <= 0 {
		cfg.HLS.MaxStreams = 4
	}
	// LL-HLS defaults to on (#772): the muxer has run in LL mode since the
	// feature landed (the config key was dead), and the SPA (hls.js
	// lowLatencyMode) plus native iOS/AVPlayer players consume parts. An
	// explicit `low_latency: false` selects classic segment playlists
	// (H264→MPEG-TS, H265→fMP4) for plain-HLS clients; it takes effect after
	// restart. The segment_count floor applies only to LL mode: when
	// defaulting the flag on, raise an in-range count below the floor (3-6)
	// instead of failing validation at startup — those deployments were
	// already served LL with that count, and a wider live window is the safe
	// migration. Out-of-range counts (<3) are left for Validate to reject.
	if cfg.HLS.LowLatency == nil {
		cfg.HLS.LowLatency = new(bool)
		*cfg.HLS.LowLatency = true
		if cfg.HLS.SegmentCount >= 3 && cfg.HLS.SegmentCount < 7 {
			cfg.HLS.SegmentCount = 7
		}
	}
	if strings.TrimSpace(cfg.HLS.PartMinDuration) == "" {
		cfg.HLS.PartMinDuration = "200ms"
	}

	// Streaming defaults
	if cfg.Streaming.WebRTC.Enabled == nil {
		cfg.Streaming.WebRTC.Enabled = new(bool)
		*cfg.Streaming.WebRTC.Enabled = true
	}
	if cfg.Streaming.WebRTC.MaxViewers <= 0 {
		cfg.Streaming.WebRTC.MaxViewers = 2
	}
	if strings.TrimSpace(cfg.Streaming.WebRTC.IdleTimeout) == "" {
		cfg.Streaming.WebRTC.IdleTimeout = "60s"
	}
	if cfg.Streaming.FLV.Enabled == nil {
		cfg.Streaming.FLV.Enabled = new(bool)
		*cfg.Streaming.FLV.Enabled = true
	}
	if cfg.Streaming.FLV.MaxViewers <= 0 {
		cfg.Streaming.FLV.MaxViewers = 10
	}
	if strings.TrimSpace(cfg.Streaming.FLV.IdleTimeout) == "" {
		cfg.Streaming.FLV.IdleTimeout = "60s"
	}
	if cfg.Streaming.FLV.GOPCacheSize <= 0 {
		cfg.Streaming.FLV.GOPCacheSize = 1
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "1.0"
	}
	// Memory auto-heuristic defaults (#756): materialized so wiring code
	// reads concrete values only — no magic constants outside config.
	if cfg.Memory.AutoPhysicalPercent == 0 {
		cfg.Memory.AutoPhysicalPercent = 45
	}
	if cfg.Memory.AutoCapBytes == 0 {
		cfg.Memory.AutoCapBytes = 1 << 30
	}
	if cfg.Memory.AutoCgroupPercent == 0 {
		cfg.Memory.AutoCgroupPercent = 80
	}
	// Segment preallocation defaults (#757). nil (unset) = ON — the
	// deployed behavior since the feature landed; an explicit false is
	// preserved by the pointer (a bare `prealloc_enabled: false` must NOT
	// be flipped back on).
	if cfg.Storage.PreallocEnabled == nil {
		cfg.Storage.PreallocEnabled = new(bool)
		*cfg.Storage.PreallocEnabled = true
	}
	if cfg.Storage.PreallocHeadroomPercent == 0 {
		cfg.Storage.PreallocHeadroomPercent = 10
	}
	if cfg.Storage.PreallocMinBytes == 0 {
		cfg.Storage.PreallocMinBytes = 4 << 20
	}
	if cfg.Storage.PreallocMaxBytes == 0 {
		cfg.Storage.PreallocMaxBytes = 512 << 20
	}
	// Short-rotation warning threshold default (#758).
	if cfg.Storage.SegmentDurationWarnBelow == "" {
		cfg.Storage.SegmentDurationWarnBelow = "60s"
	}
	// Periodic-merge temp-dir sweep grace default (#797 review): 24h —
	// past any live natural-day merge on slow disks, so the sweep only
	// reclaims crash/interrupt leftovers.
	if cfg.Storage.PeriodicTempGraceS == 0 {
		cfg.Storage.PeriodicTempGraceS = 86400
	}
	// Remote object-storage offload defaults (issue #874 batch 1). Everything
	// is inert unless storage.remote.enabled — the defaults only shape the
	// shape of the block for users who turn it on. Path-style is the
	// S3-compatible default (MinIO and friends); AWS virtual-hosted buckets
	// set it false explicitly.
	if cfg.Storage.Remote.Region == "" {
		cfg.Storage.Remote.Region = "auto"
	}
	if cfg.Storage.Remote.PathStyle == nil {
		cfg.Storage.Remote.PathStyle = new(bool)
		*cfg.Storage.Remote.PathStyle = true
	}
	if cfg.Storage.Remote.Prefix == "" {
		cfg.Storage.Remote.Prefix = "recordings"
	}
	if cfg.Storage.Remote.Upload.MaxConcurrency <= 0 {
		cfg.Storage.Remote.Upload.MaxConcurrency = 1
	}
	if cfg.Storage.Remote.Upload.ScanIntervalS <= 0 {
		cfg.Storage.Remote.Upload.ScanIntervalS = 60
	}
	if cfg.Storage.Remote.Upload.MinAgeS <= 0 {
		cfg.Storage.Remote.Upload.MinAgeS = 900
	}
	if cfg.Storage.Remote.Upload.BacklogLimit == 0 {
		cfg.Storage.Remote.Upload.BacklogLimit = 5000
	}
	if cfg.Storage.Remote.Playback.TTLS == 0 {
		cfg.Storage.Remote.Playback.TTLS = 3600
	}
	// Merge defaults
	if cfg.Merge.BatchLimit <= 0 {
		cfg.Merge.BatchLimit = 200
	}
	// IO budget defaults (#751): budget_bytes_per_sec stays 0 = disabled
	// unless the operator opts in; burst defaults to one second of rate.
	if cfg.IO.BudgetBytesPerSec > 0 {
		if cfg.IO.BudgetBurstBytes == 0 {
			cfg.IO.BudgetBurstBytes = cfg.IO.BudgetBytesPerSec
		}
		// Unlink guardrail default tier (#755): 200 files/s — the jbd2
		// saturation lesson from #748. Explicit values win.
		if cfg.IO.DeleteUnlinksPerSec == 0 {
			cfg.IO.DeleteUnlinksPerSec = 200
		}
	}
	if cfg.Merge.CheckInterval == "" {
		cfg.Merge.CheckInterval = "1h"
	}
	if cfg.Merge.WindowSize == "" {
		cfg.Merge.WindowSize = "1h"
	}
	if cfg.Merge.MinSegmentAge == "" {
		cfg.Merge.MinSegmentAge = "10m"
	}
	if strings.TrimSpace(cfg.Merge.TranscodeGrace) == "" {
		cfg.Merge.TranscodeGrace = MergeDefaultTranscodeGrace
	}
	if cfg.Merge.MinSegmentsToMerge <= 0 {
		cfg.Merge.MinSegmentsToMerge = 3
	}
	// Rolling merge defaults to ON (nil → true via RollingEnabledValue()).
	// Only set the pointer here if the user left it unset; an explicit
	// rolling_enabled: false must be honored.
	if cfg.Merge.RollingEnabled == nil {
		t := true
		cfg.Merge.RollingEnabled = &t
	}
	// Bucket retention (#764): 2 covers the HD/SD quality pair of an
	// oscillating camera; idle buckets are finalized after 10m without an
	// append. Explicit rolling_bucket_retain: 1 is preserved (legacy
	// single-bucket behavior).
	if cfg.Merge.RollingBucketRetain <= 0 {
		cfg.Merge.RollingBucketRetain = MergeDefaultBucketRetain
	}
	if cfg.Merge.RollingBucketIdleTTL == "" {
		cfg.Merge.RollingBucketIdleTTL = "10m"
	}
	// Backfill throttling — protects RPi 3B from an IO storm on the first boot
	// after upgrading to a default-on rolling merge. MaxSegments caps the total
	// rows loaded/merged at startup; MaxAge bounds it to recent segments so
	// months of historical fragments are digested gradually by the periodic
	// MergeManager instead of all at once.
	if cfg.Merge.RollingBackfillMaxSegments == 0 {
		cfg.Merge.RollingBackfillMaxSegments = 500
	}
	if cfg.Merge.RollingBackfillMaxAge == "" {
		cfg.Merge.RollingBackfillMaxAge = "72h"
	}
	if cfg.Merge.RollingBackfillInterval == "" {
		cfg.Merge.RollingBackfillInterval = "10m"
	}
	if cfg.Merge.RollingBackfillBatch == 0 {
		cfg.Merge.RollingBackfillBatch = 500
	}
	// RollingBackfillConcurrency: auto-select by available RAM if user didn't
	// set it explicitly. RPi 3B (1GB RAM, USB-bound IO, Cortex-A53) gets 1 to
	// avoid seek thrashing against the recorder; hosts with >2GB get 3.
	if cfg.Merge.RollingBackfillConcurrency == 0 {
		if memAvailableMB() > 2048 {
			cfg.Merge.RollingBackfillConcurrency = 3
		} else {
			cfg.Merge.RollingBackfillConcurrency = 1
		}
	}
	// Transcoding defaults
	if cfg.Transcoding.MaxWorkers == 0 {
		cfg.Transcoding.MaxWorkers = 1
	}
	if cfg.Transcoding.JobTimeout == "" {
		cfg.Transcoding.JobTimeout = "30m"
	}
	if cfg.Transcoding.HistoryRetention == "" {
		cfg.Transcoding.HistoryRetention = "168h" // 7 days
	}

	// Vision push integration defaults
	if cfg.Vision.HeartbeatTimeoutSecs <= 0 {
		cfg.Vision.HeartbeatTimeoutSecs = 60
	}
	if cfg.Vision.DropMarkTimeoutSecs <= 0 {
		cfg.Vision.DropMarkTimeoutSecs = 60
	}
	if cfg.Vision.PushMode == "" {
		cfg.Vision.PushMode = "notify"
	}
	// RTMP defaults
	if cfg.RTMP.Enabled == nil {
		cfg.RTMP.Enabled = new(bool)
		*cfg.RTMP.Enabled = false
	}
	if cfg.RTMP.Port <= 0 {
		cfg.RTMP.Port = 1935
	}
	if cfg.RTMP.StreamKeys == nil {
		cfg.RTMP.StreamKeys = make(map[string]string)
	}
	// WebSocket defaults
	if cfg.WebSocket.MaxViewers <= 0 {
		cfg.WebSocket.MaxViewers = 10
	}
	if cfg.WebSocket.WriteBufSize <= 0 {
		cfg.WebSocket.WriteBufSize = 100
	}
	if cfg.WebSocket.IdleTimeout <= 0 {
		cfg.WebSocket.IdleTimeout = 60 * time.Second
	}

	// SRT defaults
	if cfg.SRT.Enabled == nil {
		cfg.SRT.Enabled = new(bool)
		*cfg.SRT.Enabled = false
	}
	if cfg.SRT.Port <= 0 {
		cfg.SRT.Port = 9000
	}

	// GB28181 cascade client defaults (#364)
	if strings.TrimSpace(cfg.GB28181Cascade.SIPListen) == "" {
		cfg.GB28181Cascade.SIPListen = ":5061"
	}
	if strings.TrimSpace(cfg.GB28181Cascade.HeartbeatInterval) == "" {
		cfg.GB28181Cascade.HeartbeatInterval = "60s"
	}
	if cfg.GB28181Cascade.RegisterExpires == 0 {
		cfg.GB28181Cascade.RegisterExpires = 3600
	}

	// GB28181 defaults (server block; per-camera fields have no defaults)
	if strings.TrimSpace(cfg.GB28181.SIPListen) == "" {
		cfg.GB28181.SIPListen = ":5060"
	}
	if strings.TrimSpace(cfg.GB28181.HeartbeatInterval) == "" {
		cfg.GB28181.HeartbeatInterval = "60s"
	}
	if strings.TrimSpace(cfg.GB28181.StallWatchdog) == "" {
		cfg.GB28181.StallWatchdog = "90s"
	}
	if strings.TrimSpace(cfg.GB28181.CatalogInterval) == "" {
		cfg.GB28181.CatalogInterval = "30m"
	}
	if strings.TrimSpace(cfg.GB28181.SubChannelProbe) == "" {
		cfg.GB28181.SubChannelProbe = "auto"
	}
	if cfg.GB28181.SubChannelProbeOffset == 0 {
		cfg.GB28181.SubChannelProbeOffset = 1
	}
	if strings.TrimSpace(cfg.GB28181.PortRange) == "" {
		cfg.GB28181.PortRange = "30000-30050"
	}
	if strings.TrimSpace(cfg.GB28181.TCPFraming) == "" {
		cfg.GB28181.TCPFraming = "auto"
	}
	if strings.TrimSpace(cfg.GB28181.MediaTransport) == "" {
		// Default tcp-passive (#460): UDP media measured ~16% frame loss on a
		// real GB camera (back-to-back IDR bursts overflow NIC/softirq paths —
		// each loss breaks the P-frame reference chain until the next IDR,
		// perceived as macroblock corruption), while tcp-passive delivered
		// complete IDRs and <1% loss on the same LAN. tcp-passive is also the
		// Hikvision/Dahua default across NAT. Devices without TCP media support
		// can opt back with media_transport: "udp".
		// The legacy tcp_mode alias no longer influences the choice: it is a
		// bool, so an explicit `tcp_mode: false` is indistinguishable from
		// unset and honoring it would reinstate the UDP default for everyone.
		cfg.GB28181.MediaTransport = "tcp-passive"
	}
	if strings.TrimSpace(cfg.GB28181.SIPTransport) == "" {
		cfg.GB28181.SIPTransport = "udp"
	}
	if strings.TrimSpace(cfg.GB28181.SubscribeExpires) == "" {
		cfg.GB28181.SubscribeExpires = "3600s"
	}

	// Health defaults
	if cfg.Health.EventsRetention == "" {
		cfg.Health.EventsRetention = "720h" // 30 days
	}
	if cfg.Health.EventsMaxCount == 0 {
		cfg.Health.EventsMaxCount = 10000
	}
	if cfg.Health.GoroutineBaseline == 0 {
		cfg.Health.GoroutineBaseline = 300
	}
	if cfg.Health.GoroutinePerCamera == 0 {
		cfg.Health.GoroutinePerCamera = 150
	}
	if cfg.Health.Alerts.Cooldown == "" {
		cfg.Health.Alerts.Cooldown = "5m"
	}
	if cfg.Health.Layer1.OfflineThreshold == "" {
		cfg.Health.Layer1.OfflineThreshold = "30s"
	}
	if cfg.Health.Layer2.BitrateChangeThreshold == 0 {
		cfg.Health.Layer2.BitrateChangeThreshold = 0.5
	}
	if cfg.Health.Layer2.MinFPS == 0 {
		cfg.Health.Layer2.MinFPS = 5
	}
	if cfg.Health.Layer2.MaxIDRInterval == "" {
		cfg.Health.Layer2.MaxIDRInterval = "60s"
	}
	if cfg.Health.Layer2_5.FreezeTimeout == "" {
		cfg.Health.Layer2_5.FreezeTimeout = "10s"
	}

	// Auto-remediation defaults
	if cfg.Health.AutoRemediation.MaxRestartsPerHour == 0 {
		cfg.Health.AutoRemediation.MaxRestartsPerHour = 3
	}
	if cfg.Health.AutoRemediation.CooldownMinutes == 0 {
		cfg.Health.AutoRemediation.CooldownMinutes = 5
	}
	if cfg.Health.AutoRemediation.BlacklistHours == 0 {
		cfg.Health.AutoRemediation.BlacklistHours = 1
	}
	if cfg.Health.AutoRemediation.GlobalMaxPerMin == 0 {
		cfg.Health.AutoRemediation.GlobalMaxPerMin = 10
	}
	if cfg.Health.AutoRemediation.ReconnectingTimeoutMinutes == 0 {
		cfg.Health.AutoRemediation.ReconnectingTimeoutMinutes = 10
	}
	if cfg.Health.AutoRemediation.RediscoveryRescanMinutes == 0 {
		cfg.Health.AutoRemediation.RediscoveryRescanMinutes = 5
	}
	if cfg.Health.AutoRemediation.RediscoveryRescanMaxMinutes == 0 {
		cfg.Health.AutoRemediation.RediscoveryRescanMaxMinutes = 60
	}
	if cfg.Health.AutoRemediation.RediscoveryRescanBackoff < 1.0 {
		cfg.Health.AutoRemediation.RediscoveryRescanBackoff = 2.0
	}

	// IP re-discovery (self-healing) defaults. Enabled by default since it only
	// activates for ONVIF cameras that have a stable_id AND are blacklisted, so it
	// is a no-op for everything else. Honours RPi-3B constraints.
	if cfg.Health.Rediscovery.MaxParallel == 0 {
		cfg.Health.Rediscovery.MaxParallel = 16
	}
	if cfg.Health.Rediscovery.ProbeTimeout == "" {
		cfg.Health.Rediscovery.ProbeTimeout = "2s"
	}
	if cfg.Health.Rediscovery.MaxDuration == "" {
		cfg.Health.Rediscovery.MaxDuration = "30s"
	}
	// Non-standard ONVIF port sweep (last-known port is always probed first;
	// see rediscovery.Config.portsFor). 8080 covers MiBeeCam/Hisilicon-style
	// devices, 8899 TVT/视通-style.
	if len(cfg.Health.Rediscovery.ProbePorts) == 0 {
		cfg.Health.Rediscovery.ProbePorts = []int{80, 8080, 8899}
	}

	// Auto-discover defaults. The feature itself defaults to OFF (see
	// AutoDiscoverEnabled); these only apply when the user turns it on.
	// ScanInterval floor of 60s keeps multicast Probe load RPi-3B-friendly.
	if cfg.AutoDiscover.ScanIntervalSeconds == 0 {
		cfg.AutoDiscover.ScanIntervalSeconds = 60
	}
	if cfg.AutoDiscover.ScanIntervalSeconds < 30 {
		cfg.AutoDiscover.ScanIntervalSeconds = 30
	}

	// AI defaults
	if cfg.AI.ConfidenceThreshold <= 0 {
		cfg.AI.ConfidenceThreshold = 0.5
	}
	if cfg.AI.FrameSkipRate <= 0 {
		cfg.AI.FrameSkipRate = 10
	}
	if cfg.AI.Zones == nil {
		cfg.AI.Zones = make(map[string][]model.ROI)
	}
	if cfg.AI.ModelURL == "" {
		cfg.AI.ModelURL = "/models/yolo11n.onnx"
	}
	// EMA smoothing defaults (#183): mirror the ObjectDetector constants so a
	// config that omits these fields behaves identically to the pre-config era.
	if cfg.AI.EmaAlpha <= 0 {
		cfg.AI.EmaAlpha = 0.3
	}
	if cfg.AI.MaxAge <= 0 {
		cfg.AI.MaxAge = 15
	}
	// EnabledClasses default: empty = all 80 COCO classes (no filtering, #184).

	// Remote log defaults
	if cfg.RemoteLog.Format == "" {
		cfg.RemoteLog.Format = "jsonline"
	}
	// Camera protocol/encoding normalization
	for i := range cfg.Cameras {
		cam := &cfg.Cameras[i]
		// If encoding is still empty for known transport-only protocols, set sensible defaults
		if cam.Encoding == "" {
			switch cam.Protocol {
			case "rtsp":
				cam.Encoding = "h264"
			case "http":
				cam.Encoding = "jpeg"
			case "onvif":
				cam.Encoding = "" // ONVIF auto-detects
			case string(model.ProtoSRT), string(model.ProtoRTMP):
				// Push cameras: encoding is derived from the published stream.
				// Default to h264; RTMP H.265 (enhanced-RTMP hvc1, #433) and
				// SRT H.265 must be declared explicitly via encoding: h265.
				cam.Encoding = "h264"
			}
		}
		// Reject audio_enabled only for true HTTP JPEG cameras (HTTP multipart MJPEG
		// has no audio source). Gate on protocol, NOT encoding: an ONVIF camera whose
		// profile reports Encoding="jpeg" may still serve MJPEG over RTSP with G.711
		// audio (e.g. ESP32 MiBeeCam RTSP-AVI firmware) and record into AVI, so it must
		// keep audio_enabled. RTSP MJPEG and ONVIF MJPEG-over-RTSP are audio-capable.
		if cam.AudioEnabled && cam.Protocol == string(model.ProtoHTTP) {
			slog.Warn("audio_enabled not supported for HTTP JPEG cameras (no audio source), disabling", "camera_id", cam.ID)
			cam.AudioEnabled = false
		}

		// Timelapse defaults
		if cam.Timelapse != nil {
			if cam.Timelapse.Interval == "" {
				cam.Timelapse.Interval = "30s"
			}
			if cam.Timelapse.FrameSource == "" {
				cam.Timelapse.FrameSource = "auto"
			}
			// SnapshotURL defaults to empty string (must be set explicitly for snapshot source)
			// Schedule defaults to nil (24/7 recording)
			// Paused defaults to false (zero value)
			// DeleteOriginal defaults to false (zero value)
			// Merge defaults
			if cam.Timelapse.MergeMode == "" {
				cam.Timelapse.MergeMode = "auto"
			}
			if cam.Timelapse.DailyMerge == nil {
				v := true
				cam.Timelapse.DailyMerge = &v
			}
			if cam.Timelapse.MergeOutputFPS == 0 {
				cam.Timelapse.MergeOutputFPS = 30
			}
			if cam.Timelapse.MergeDuration == "" {
				// Default to natural-day (midnight-aligned 24h window) to match the
				// DB schema default (cameras.merge_duration DEFAULT 'natural-day')
				// and the handleGetCameraTimelapse / handleTimelapseMerge fallbacks.
				cam.Timelapse.MergeDuration = "natural-day"
			}
			// MergeEnabled defaults to nil (auto-detect)
		}
	}

	// Update (in-app version check — sensing layer only, never executes upgrade)
	if cfg.Update.Channel == "" {
		cfg.Update.Channel = "stable"
	}
	if cfg.Update.CheckInterval == "" {
		cfg.Update.CheckInterval = "1h"
	}
	if cfg.Update.Repo == "" {
		cfg.Update.Repo = "Mi-Bee-Studio/MiBeeNvr"
	}

	// P2P device-role defaults: peer_id anchors on the install-stable
	// Server.DeviceID (populated by ensureDeviceIdentity during Load).
	cfg.P2P.applyDefaults(cfg.Server.DeviceID)
}
