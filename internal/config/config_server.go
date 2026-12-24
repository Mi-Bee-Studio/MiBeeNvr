package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Server, storage, cleanup, auth, observability, and miscellaneous config.

type ServerConfig struct {
	Listen string `yaml:"listen"` // default ":9090"
	// TLSListen enables a second HTTPS listener alongside the plain-HTTP one.
	// Required for browser WebRTC (WHEP) which needs a Secure Context, and for
	// secure WebUI access when not behind a TLS-terminating reverse proxy.
	// Empty = no HTTPS listener (plain HTTP only). e.g. ":9443".
	TLSListen string `yaml:"tls_listen"`
	// CertFile / KeyFile are the TLS certificate and private key paths. Required
	// when TLSListen is set. For production use a real CA-signed cert (e.g. via
	// Caddy/Let's Encrypt or an internal CA); for LAN testing a self-signed cert
	// works (browsers will warn). See deploy/AGENTS.md.
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	// BatchConcurrency caps simultaneous camera batch operations (#1225).
	// Default 2: relaunching many recorders at once is a real load spike.
	BatchConcurrency int `yaml:"batch_concurrency"`
	// DeviceID is a stable per-install identity (UUIDv4). Generated on first
	// load and persisted so it survives restarts and IP changes (#330).
	// Exposed via GET /api/health for LAN clients that anchor on an ID
	// instead of an IP address.
	DeviceID   string `yaml:"device_id,omitempty"`
	DeviceName string `yaml:"device_name,omitempty"`
	// UnixSocket starts a second HTTP listener on a Unix domain socket at this
	// path, alongside the TCP listener. NAS platforms (fnOS unified gateway)
	// validate their own login session, then forward authenticated requests to
	// the socket with trusted X-Trim-* user headers; the gateway-auth middleware
	// is mounted ONLY on this listener, so those headers are ignored on TCP.
	// Empty = no socket listener. Overridable via NVR_UNIX_SOCKET.
	UnixSocket string `yaml:"unix_socket"`
	// AdvertiseURL is the base URL ONVIF devices use to reach the NVR for
	// push event delivery (#922): when set, cameras with
	// motion_source: camera:onvif are probed with a wsnt:Subscribe whose
	// ConsumerReference points at "<AdvertiseURL>/api/onvif/notify/...", and
	// the device POSTs wsnt:Notify messages there. Must be reachable FROM THE
	// CAMERAS (not the browser) and include any reverse-proxy base path, e.g.
	// "http://192.168.1.10:9090" or "https://nvr.example.com/app/mibee-nvr".
	// Empty = push transport disabled; every camera keeps Pull-Point polling.
	AdvertiseURL string `yaml:"advertise_url"`
	// BasePath is the URL prefix the app is served under when fronted by a
	// reverse proxy or NAS unified gateway (e.g. "/app/mibee-nvr"). Incoming
	// request paths carrying the prefix are stripped before routing, and the
	// prefix is injected into index.html so the SPA can build absolute URLs
	// (assets, API, stream endpoints). Empty = served at "/". Overridable via
	// NVR_BASE_PATH.
	BasePath string `yaml:"base_path"`
	// Discovery controls how the NVR announces itself on the LAN for clients
	// that cannot rely on subnet scanning or multicast (mDNS).
	Discovery DiscoveryConfig `yaml:"discovery"`
	// RTSP is the built-in RTSP output server (#522): serves
	// rtsp://<host>:<port>/<camera_id> pull URLs that third-party platforms
	// (Synology Surveillance Station etc.) fill in as camera sources (#499).
	RTSP RTSPOutputConfig `yaml:"rtsp"`
	// SubStream tunes the on-demand sub-stream ingest (#513): secondary
	// profiles are pulled over RTSP only while egress consumers (WS/FLV/HLS
	// quality=sub) hold references, then torn down after the idle timeout.
	SubStream SubStreamServerConfig `yaml:"substream"`
}

// SubStreamServerConfig tunes the on-demand sub-stream puller. All fields
// optional; zero values fall back to the defaults below.
type SubStreamServerConfig struct {
	// IdleTimeoutS: how long a sub-stream with zero consumers keeps its RTSP
	// session before recycling (default 30).
	IdleTimeoutS int `yaml:"idle_timeout_s,omitempty"`
	// ReadyTimeoutS: how long a quality=sub request waits for the pull's
	// first keyframe before erroring (default 8).
	ReadyTimeoutS int `yaml:"ready_timeout_s,omitempty"`
}

// RTSPOutputConfig configures the RTSP output server (PLAY direction only,
// video-only H.264/H.265 native — no transcoding). Frames come from the same
// live hubs the FLV/HLS/WS endpoints consume.
type RTSPOutputConfig struct {
	Enabled *bool `yaml:"enabled"` // default true
	Port    int   `yaml:"port"`    // default 8554
	// Username/Password enable basic/digest auth when set; clients then use
	// rtsp://user:pass@host/<camera>. Both empty = open access, matching the
	// HTTP-FLV live endpoint's LAN posture.
	Username string `yaml:"username,omitempty"`
	Password string `yaml:"password,omitempty"`
}

// DiscoveryConfig groups LAN self-announcement mechanisms.
type DiscoveryConfig struct {
	UDP  UDPDiscoveryConfig  `yaml:"udp"`
	MDNS MDNSDiscoveryConfig `yaml:"mdns"`
}

// MDNSDiscoveryConfig is the mDNS/DNS-SD service registration
// (_mibee-nvr._tcp.local) — the fast discovery path for LAN clients; the UDP
// responder covers multicast-restricted networks (#333).
type MDNSDiscoveryConfig struct {
	Enabled *bool `yaml:"enabled"` // default true
}

// UDPDiscoveryConfig is the UDP broadcast responder (MIBEE-NVR-DISC/v1, #334):
// listens on 0.0.0.0:49090 and answers the exact probe "MIBEE-NVR-DISCv1?"
// with a unicast JSON identity payload. This is the discovery fallback for
// multicast-restricted Wi-Fi where mDNS does not travel.
type UDPDiscoveryConfig struct {
	Enabled *bool `yaml:"enabled"` // default true
	Port    int   `yaml:"port"`    // default DefaultUDPPort
}

// DefaultUDPPort is the default UDP listen port for the discovery responder.
const DefaultUDPPort = 49090

// NormalizeBasePath canonicalizes a URL base path: ensured leading "/", no
// trailing "/" ("/app/x/" and "app/x" both become "/app/x"). Returns "" for
// "/" and blank input (serving at the root needs no prefix).
func NormalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimRight(p, "/")
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

type StorageConfig struct {
	RootDir         string `yaml:"root_dir"`         // default "/mnt/data/nvr"
	SegmentDuration string `yaml:"segment_duration"` // default "30s"
	// Durability selects the raw-segment fsync tier (#760): "" or "strict"
	// (default) — every segment finalize fsyncs (strongest guarantee);
	// "relaxed" — raw segments skip the proactive fsync and rely on the
	// filesystem commit interval (rename atomicity unchanged: a crash
	// leaves either the complete pre-crash bytes or no final file). Merge
	// and timelapse products always fsync in both tiers. Flash boards that
	// can tolerate losing the last seconds of raw recording on power loss
	// benefit most.
	Durability              string `yaml:"durability"`
	PreallocEnabled         *bool  `yaml:"prealloc_enabled"`          // default true; explicit false restores pure append-write growth
	PreallocHeadroomPercent int    `yaml:"prealloc_headroom_percent"` // default 10
	PreallocMinBytes        int64  `yaml:"prealloc_min_bytes"`        // default 4MiB (below = skip)
	PreallocMaxBytes        int64  `yaml:"prealloc_max_bytes"`        // default 512MiB
	// SegmentDurationWarnBelow gates the short-rotation footgun warning
	// (#758): warn when the global segment_duration is below this AND at
	// least one continuous-mode camera has no per-camera override. Default
	// "60s"; "0s" disables the warning.
	SegmentDurationWarnBelow string `yaml:"segment_duration_warn_below"`
	// PeriodicTempGraceS bounds how long periodic-merge temp directories
	// (periodic_extract_* / periodic_go_merge_* under <root>/periodic-merge/tmp)
	// may sit before the startup sweep reclaims them — crash/interrupt
	// leftovers, since the happy path cleans up via defer (#797 review).
	// 0 = default 86400 (24h — past any live natural-day merge on slow disks).
	// Smaller risks eating a live merge's inputs on very slow disks; larger
	// leaks longer. Global key (the temp base is shared across cameras).
	PeriodicTempGraceS int `yaml:"periodic_temp_grace_s,omitempty"`
	// Candidates lists additional storage locations made available to the NVR
	// by the host platform (#395): on fnOS these are the user-authorized
	// directories (TRIM_DATA_ACCESSIBLE_PATHS), mounted into the container and
	// exposed here so the settings UI can offer them as recording-root choices.
	// Populated from the NVR_STORAGE_CANDIDATES env var; purely informational
	// for the backend — the recording root remains root_dir.
	Candidates []string `yaml:"candidates,omitempty"`
	// DBPath pins where the SQLite database lives. Empty (the normal case) =
	// resolve dynamically: the data volume (NVR_DATA_DIR) when the platform
	// provides one, else the recording root (bare-metal installs). The DB is
	// deliberately decoupled from the recording root (#395 rework): the root
	// can be switched/migrated hot while the DB stays put.
	DBPath string `yaml:"db_path,omitempty"`
	// CameraRoots maps cameraID → recording-root override. Cameras without an
	// entry record to the default root (root_dir). The override takes effect
	// for NEW segments immediately (hot); historical files move via the
	// background idle migrator.
	CameraRoots map[string]string `yaml:"camera_roots,omitempty"`
	// MigrationRateMB caps the background migrator's copy rate (MB/s) so it
	// never competes with recording IO. 0 = library default (15).
	MigrationRateMB int `yaml:"migration_rate_mb,omitempty"`
	// MigrationWindow restricts background migration to a local-time window,
	// e.g. "22:00-06:00". Empty = always allowed (rate-limited).
	MigrationWindow string `yaml:"migration_window,omitempty"`
	// Remote offloads merged recordings to an S3-compatible object store
	// (issue #874 batch 1): local recording unchanged, post-merge async
	// upload, optional verified eviction. Inert unless Remote.Enabled.
	Remote RemoteStorageConfig `yaml:"remote,omitempty"`
}

// ModelsDir resolves where ONNX models live: the data volume when the
// platform provides one (docker-entrypoint seeds NVR_DATA_DIR/models), else
// the recording root. Consistent with docker-entrypoint.sh and download_model.
func (s StorageConfig) ModelsDir() string {
	if dd := os.Getenv("NVR_DATA_DIR"); dd != "" {
		return filepath.Join(dd, "models")
	}
	return filepath.Join(s.RootDir, "models")
}

type CleanupConfig struct {
	RetentionDays        int    `yaml:"retention_days"`         // default 30
	CheckInterval        string `yaml:"check_interval"`         // default "1h"
	DiskThresholdPercent int    `yaml:"disk_threshold_percent"` // default 85 (HDD perf cliff near 90%+ full)
	// MotionAwareDiskCleanup orders disk-threshold deletion boring-first
	// (issue #435): static segments (motion_score≈0) are deleted before
	// active ones; unanalyzed segments rank neutrally. Default ON (nil=true)
	// because the disk-pressure path is a best-effort eviction — the user's
	// "keep N days" expectation is governed by the time-retention path, which
	// this flag does not touch.
	MotionAwareDiskCleanup *bool `yaml:"motion_aware_disk_cleanup,omitempty"`
}

// MotionAwareDiskCleanupEnabled resolves the flag with default-on semantics.
func (c CleanupConfig) MotionAwareDiskCleanupEnabled() bool {
	return c.MotionAwareDiskCleanup == nil || *c.MotionAwareDiskCleanup
}

// Validate enforces the cleanup section's bounds and is the SINGLE source of
// truth for them: the startup load (validate.go) and the settings PUT path
// (handlers_settings.go) must both go through it. #867: the PUT's old ad-hoc
// windows (disk_threshold_percent 1–100, retention_days unbounded) accepted
// values the load then rejected (50–99 / ≤3650) — accepted at runtime,
// shutdown-persist wrote them to yaml, the next start failed validation and
// crash-looped (seen twice on the fnOS test box with disk_threshold_percent=20;
// a running-process sed fix gets rewritten from memory by the same
// shutdown-persist, so only the write-side gate actually closes it).
func (c CleanupConfig) Validate() error {
	if c.RetentionDays < 1 || c.RetentionDays > 3650 {
		return fmt.Errorf("cleanup.retention_days must be between 1 and 3650, got %d", c.RetentionDays)
	}
	if c.DiskThresholdPercent < 50 || c.DiskThresholdPercent > 99 {
		return fmt.Errorf("cleanup.disk_threshold_percent must be between 50 and 99, got %d", c.DiskThresholdPercent)
	}
	return nil
}

// RecordingConfig is the global recording gate default. Cameras that never
// set an explicit recording_enabled (nil — e.g. GB28181 auto-enrolled
// channels, cameras created without the field) inherit this value; explicit
// per-camera true/false always wins. Default (nil) = record, preserving the
// pre-existing behavior. Primary use: pure-live deployments (fnOS test box,
// ≤24h-retention rule) that want every channel live-only without flipping
// each camera by hand.
type RecordingConfig struct {
	DefaultEnabled *bool `yaml:"default_enabled,omitempty"`
}

// RecordingGate resolves the effective recording gate for one camera:
// explicit per-camera value first, then the global recording.default_enabled,
// then record (true). Nil-safe on the receiver so callers without a config
// keep the historical default.
func (c *Config) RecordingGate(perCamera *bool) bool {
	if perCamera != nil {
		return *perCamera
	}
	if c != nil && c.Recording.DefaultEnabled != nil {
		return *c.Recording.DefaultEnabled
	}
	return true
}

type AuthUser struct {
	Username     string `yaml:"username"`
	PasswordHash string `yaml:"password_hash"`
	Password     string `yaml:"password"` // legacy/initial only; hashed at load for the admin account
	Role         string `yaml:"role"`     // admin | operator | viewer (default admin)
	// Cameras/Groups restrict non-admin accounts to a camera/group whitelist
	// (#63). Empty = full access (backward compatible); admin always unrestricted.
	Cameras []string `yaml:"cameras,omitempty"`
	Groups  []string `yaml:"groups,omitempty"`
}

type AuthConfig struct {
	Username     string          `yaml:"username"`
	PasswordHash string          `yaml:"password_hash"`
	Password     string          `yaml:"password"`
	RateLimit    RateLimitConfig `yaml:"rate_limit"`
	// Users are additional accounts (#1223). When empty, the legacy
	// username/password_hash pair above is synthesised as a single admin, so
	// existing deployments behave exactly as before.
	Users []AuthUser `yaml:"users,omitempty"`
	// LocalBypass lets browsers running on the NVR host machine itself
	// (loopback connections with no proxy/gateway headers) skip the login page.
	// Defaults to false — reverse-proxy and Docker published-port deployments
	// MUST keep it off: in those topologies every proxied request reaches the
	// server from 127.0.0.1, and enabling this would bypass auth for ALL remote
	// clients. On bare metal (systemd/native), opening http://localhost:9090 on
	// the host is the only loopback access, so opting in is safe.
	LocalBypass *bool `yaml:"local_bypass"` // default false
}

// RateLimitConfig controls auth failure rate limiting.
// Defaults to enabled (nil = on); set enabled: false to opt out.
type RateLimitConfig struct {
	Enabled       *bool `yaml:"enabled"`        // default true
	MaxFailures   int   `yaml:"max_failures"`   // default 20
	WindowMinutes int   `yaml:"window_minutes"` // default 1
}

type MQTTConfig struct {
	Enabled  bool   `yaml:"enabled"` // default false
	Broker   string `yaml:"broker"`
	Topic    string `yaml:"topic"`
	ClientID string `yaml:"client_id"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// StatusEvents forwards whitelisted event-bus topics (segment completed,
	// camera added/quality, storage health) to `{topic}/event/<event-topic>`.
	// Opt-in, matching health.alerts.mqtt's posture. default false
	StatusEvents bool `yaml:"status_events"`
}

// ObservabilityConfig defines observability settings
type ObservabilityConfig struct {
	LogLevel    string `yaml:"log_level"`    // default "info"
	LogFormat   string `yaml:"log_format"`   // default "text"
	EnablePprof bool   `yaml:"enable_pprof"` // default false
	// StdlogThrottle rate-limits noisy third-party stdlib-log lines (gortsplib
	// "N RTP packets lost") to 1 per interval — they otherwise flood small
	// journald quotas. Go duration string; "off"/"0s" disables. default "10s"
	StdlogThrottle string `yaml:"stdlog_throttle"`
	// Tracing enables OpenTelemetry distributed tracing (opt-in, off by
	// default). When enabled, server spans are created per HTTP request and
	// long-lived jobs (recorder connects, merges, cleanups, GB28181 sessions,
	// Vision pushes) emit spans; logs gain otel_trace_id/otel_span_id fields.
	Tracing ObservabilityTracingConfig `yaml:"tracing,omitempty"`
}

// ObservabilityTracingConfig configures OTLP/HTTP trace export.
type ObservabilityTracingConfig struct {
	Enabled bool `yaml:"enabled"` // default false
	// Endpoint is the absolute OTLP trace ingest URL, scheme http/https,
	// e.g. "http://collector:4318/v1/traces".
	Endpoint string `yaml:"endpoint"`
	// SampleRatio is the head-sampling ratio (0<r<=1); 0/unset = 0.1.
	// Head sampling decides at trace start — outcome-based (error-biased)
	// filtering is tail sampling, a collector concern.
	SampleRatio float64 `yaml:"sample_ratio"`
}

// StdlogThrottleDuration resolves StdlogThrottle to a duration; empty, "off",
// "0s" and unparseable values all mean disabled (0). Validate rejects
// unparseable values on the config path, so the fallback only guards direct
// programmatic uses.
func (o ObservabilityConfig) StdlogThrottleDuration() time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(o.StdlogThrottle))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// RemoteLogConfig defines remote log shipping settings (e.g. VictoriaLogs).
type RemoteLogConfig struct {
	Enabled  bool   `yaml:"enabled"`  // default false
	Endpoint string `yaml:"endpoint"` // VictoriaLogs URL, e.g. "http://localhost:9428/insert/jsonline"
	// Format: "jsonline" (default), "loki", or "otlp" — OpenTelemetry OTLP/HTTP
	// export where endpoint is the OTLP logs ingest URL (VictoriaLogs
	// /opentelemetry/v1/logs, or any OpenTelemetry Collector on :4318).
	Format string `yaml:"format"`
}

// MetricsAuthConfig defines optional independent authentication for the /metrics endpoint.
// When username and password (or password_hash) are non-empty, /metrics requires BasicAuth.
// When empty, /metrics stays public (backward compatible).
type MetricsAuthConfig struct {
	Username     string `yaml:"username"`
	Password     string `yaml:"password"`
	PasswordHash string `yaml:"password_hash"`
}

// IsConfigured returns true if both username and a password (or hash) are set.
func (c MetricsAuthConfig) IsConfigured() bool {
	return strings.TrimSpace(c.Username) != "" &&
		(strings.TrimSpace(c.Password) != "" || strings.TrimSpace(c.PasswordHash) != "")
}

// SecurityConfig controls HTTP security response headers.
type SecurityConfig struct {
	// FrameAncestors sets the CSP frame-ancestors directive: who may embed the
	// Web UI in an <iframe>. A space-separated list of sources
	// (e.g. "'self' http://192.168.1.10"). Empty/'self' = no cross-origin
	// embedding. Needed for platforms that embed the app from a different origin
	// (e.g. the fnOS desktop, where the desktop page origin differs from the
	// NVR's :9090 origin). Overridable via the NVR_FRAME_ANCESTORS env var.
	FrameAncestors string `yaml:"frame_ancestors"`
}

// APIKeyConfig represents a single API key for MiBeeVision integration.
type APIKeyConfig struct {
	Key     string `yaml:"key" json:"key"`
	Name    string `yaml:"name" json:"name"`
	Revoked bool   `yaml:"revoked,omitempty" json:"revoked,omitempty"`
}

type WebSocketConfig struct {
	MaxViewers   int           `yaml:"max_viewers" json:"maxViewers"`
	WriteBufSize int           `yaml:"write_buf_size" json:"writeBufSize"`
	IdleTimeout  time.Duration `yaml:"idle_timeout" json:"idleTimeout"`
}

// memAvailableMB reports the system's available memory in MB. Used to gate the
// segment-duration cap: the MP4 muxer holds all samples in RAM until a segment
// closes, so available RAM bounds the safe maximum segment duration.
//
// Reads /proc/meminfo (Linux). On platforms without /proc, falls back to
// TOTAL physical RAM via sysctl (darwin/freebsd, platform-split files): a
// desktop reporting its full RAM is a far better segment-duration signal
// than a fixed floor, which silently clamped every non-Linux install to 30s
// segments no matter how much RAM it had. If that fails too, 1024 MB keeps
// the conservative (30s) cap — never over-estimates.
func memAvailableMB() int {
	const fallback = 1024 // conservative: assume low memory → 30s cap
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		if total, ok := sysTotalMemMB(); ok {
			return total
		}
		return fallback
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		// "MemAvailable:  3123456 kB"
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				var kb int
				if _, err := fmt.Sscanf(fields[1], "%d", &kb); err == nil {
					return kb / 1024
				}
			}
		}
	}
	return fallback
}

// maxSegmentDurationForMem returns the maximum safe segment duration based on
// available RAM. Low-memory devices (≤2GB, e.g. RPi 3B) are capped at 30s to
// avoid OOM; higher-memory devices (Banana Pi M5, x86) allow up to 2m, which
// halves the fragment count rolling merge must process.
func maxSegmentDurationForMem() time.Duration {
	const (
		lowMemCap  = 30 * time.Second // RPi 3B (≤2GB): MP4 muxer RAM safety
		highMemCap = 2 * time.Minute  // Banana Pi M5 / x86 (≥2GB): fewer fragments
		threshold  = 2048             // MB — 2GB
	)
	if memAvailableMB() > threshold {
		return highMemCap
	}
	return lowMemCap
}

// RoleAdmin/RoleOperator/RoleViewer are the only accepted roles.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// NormalizeRole maps empty to admin and lower-cases the value.
func NormalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RoleAdmin:
		return RoleAdmin
	case RoleOperator:
		return RoleOperator
	case RoleViewer:
		return RoleViewer
	default:
		return ""
	}
}

// EffectiveUsers returns the configured accounts, synthesising the legacy
// single account when auth.users is empty. The synthetic entry is never
// persisted: it exists only in memory so old configs keep working.
func (a AuthConfig) EffectiveUsers() []AuthUser {
	if len(a.Users) > 0 {
		out := make([]AuthUser, 0, len(a.Users))
		for _, u := range a.Users {
			u.Role = NormalizeRole(u.Role)
			if u.Role == "" {
				u.Role = RoleAdmin
			}
			out = append(out, u)
		}
		return out
	}
	if a.Username == "" && a.PasswordHash == "" && a.Password == "" {
		return nil
	}
	return []AuthUser{{Username: a.Username, PasswordHash: a.PasswordHash, Password: a.Password, Role: RoleAdmin}}
}
