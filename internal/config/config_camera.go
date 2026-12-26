package config

// Package-level camera configuration types. See config.go for the
// top-level Config aggregate and Validate/ApplyDefaults entry points.

type CameraConfig struct {
	ID             string `yaml:"id"`
	Name           string `yaml:"name"`
	Protocol       string `yaml:"protocol"` // rtsp_h264, rtsp_mjpeg, http_jpeg
	Encoding       string `yaml:"encoding"` // h264, h265, mjpeg, jpeg (independent of protocol)
	URL            string `yaml:"url"`
	Username       string `yaml:"username"`
	Password       string `yaml:"password"`
	ONVIFEndpoint  string `yaml:"onvif_endpoint"`
	ProfileToken   string `yaml:"profile_token"`
	StreamEncoding string `yaml:"stream_encoding"` // H264 or H265, for ONVIF cameras. Empty = auto-detect.
	// Sub-stream fields (#512, phase 1): the sub stream is a lower-resolution
	// secondary feed for future consumers (grid preview, cascade, external AI
	// push). Neither field affects the main recording pipeline.
	// SubStreamURL is a manual rtsp:// URL to the camera's sub stream
	// (protocol-agnostic fallback; also consumed by HLS low-res streaming).
	SubStreamURL string `yaml:"sub_stream_url,omitempty" json:"sub_stream_url,omitempty"`
	// SubProfileToken is the ONVIF secondary profile token, auto-discovered
	// once the recorder is online (highest-pixel profile strictly below the
	// main profile's resolution) and persisted. Fill-once: an existing value
	// (manual or discovered) is not overwritten — clear it to re-trigger
	// discovery. Stays empty on single-profile cameras.
	SubProfileToken string                   `yaml:"sub_profile_token,omitempty" json:"sub_profile_token,omitempty"`
	SnapshotURL     string                   `yaml:"snapshot_url"`
	SampleInterval  int                      `yaml:"sample_interval"`
	HLSMaxFPS       int                      `yaml:"hls_max_fps"`
	Merge           *MergeConfig             `yaml:"merge"`
	Transcoding     *CameraTranscodingConfig `yaml:"transcoding,omitempty"`
	Timelapse       *CameraTimelapseConfig   `yaml:"timelapse,omitempty" json:"timelapse,omitempty"`
	AudioEnabled    bool                     `yaml:"audio_enabled"`
	// AudioInRecordings keeps the camera's real audio track in recorded
	// segments (event spans in merged products; live preview and the audio
	// trigger are unaffected). Default false — recordings are video-only
	// unless explicitly enabled per camera.
	AudioInRecordings    bool            `yaml:"audio_in_recordings,omitempty" json:"audio_in_recordings,omitempty"`
	HealthOverrides      HealthOverrides `yaml:"health_overrides,omitempty"`
	FrameWatchdogTimeout string          `yaml:"frame_watchdog_timeout,omitempty"` // default "30s" (per-camera frame watchdog)
	// MJPEGForm selects the MJPEG/JPEG recording segment shape (#761):
	// "" or "avi" (default) — one single-file AVI container per segment
	// (eliminates the per-frame-file metadata churn that dominated SD/eMMC
	// write amplification); "dir" — legacy one-JPEG-file-per-frame directory
	// (explicit opt-out). Applies to rtsp-mjpeg, http_jpeg, and ONVIF-JPEG
	// cameras; audio-enabled MJPEG cameras always record AVI regardless.
	// Supersedes http_jpeg_avi, whose value is no longer read.
	MJPEGForm string `yaml:"mjpeg_form,omitempty" json:"mjpeg_form,omitempty"`

	// http_jpeg_avi (#761) was removed: superseded by mjpeg_form, and yaml
	// parsing is non-strict — old configs carrying the key load unchanged.

	// RingBufCap overrides the recorder's frameCh capacity (issue #521). The
	// frameCh ring absorbs write-loop stalls (segment finalize fsync, merge IO,
	// lock contention); when it fills, frames are dropped (honest holes +
	// nvr_recorder_ring_buffer_drops_total + the Flow page's overflow chip).
	// 0 = recorder.DefaultRingBufCap (300). Raising it trades ~1KB of memory
	// per slot for stall tolerance on cameras that show occasional drops.
	// H.264/H.265 recorders only.
	RingBufCap int `yaml:"ring_buf_cap,omitempty" json:"ring_buf_cap,omitempty"`

	// StableID is a hardware-level stable identifier (ONVIF serial number) used to
	// re-acquire the SAME camera after its IP changes (e.g. after an AP reboot when
	// cameras roam across subnets with per-subnet DHCP). Empty = IP self-healing
	// disabled. ONVIF cameras auto-populate this on first successful connection.
	// See internal/rediscovery/ for the re-discovery engine.
	StableID string `yaml:"stable_id,omitempty" json:"stable_id,omitempty"`
	// SubnetHints are candidate CIDRs (e.g. "192.0.2.0/24") where the camera may
	// appear after roaming. The re-discovery scanner probes these in addition to the
	// last-known host and the NVR's own interface subnets. Empty = scan last-known +
	// local subnets only.
	SubnetHints []string `yaml:"subnet_hints,omitempty" json:"subnet_hints,omitempty"`

	// Xiaomi-specific camera fields (only used when protocol is "xiaomi")
	DID    string `yaml:"did,omitempty"`                            // Xiaomi Device ID
	SubDID string `yaml:"subdid,omitempty" json:"subdid,omitempty"` // Xiaomi battery sub-camera DID behind a hub

	Vendor  string `yaml:"vendor,omitempty"`  // Transport vendor: "cs2" (default)
	Channel string `yaml:"channel,omitempty"` // Xiaomi dual-lens channel ("" or "0" = main, "1" = secondary)
	Quality string `yaml:"quality,omitempty"` // Xiaomi stream quality: "" or "auto" (HD→SD fallback), "hd", "sd"
	// MergeFriendly disarms the Xiaomi SD→HD upgrade probe (issue #502) so
	// quality flips — and the parameter-set boundaries they put between
	// recorded segments — collapse to at most one failure-driven downgrade.
	// Opt in for cameras whose segments feed rolling merge and whose quality
	// oscillation fragments the merge buckets (#1150).
	MergeFriendly bool `yaml:"merge_friendly,omitempty" json:"merge_friendly,omitempty"`

	// Push/ingest camera fields (only used when protocol is "srt" or "rtmp").
	// For these cameras the publisher connects TO the NVR; the URL field is
	// not used. RTMP uses StreamKey (the last path segment of rtmp://host/live/{key}).
	// SRT uses SRTPassphrase (AES encryption) and SRTStreamID (the streamid query).
	StreamKey     string `yaml:"stream_key,omitempty" json:"stream_key,omitempty"`
	SRTPassphrase string `yaml:"srt_passphrase,omitempty" json:"srt_passphrase,omitempty"`
	SRTStreamID   string `yaml:"srt_stream_id,omitempty" json:"srt_stream_id,omitempty"`

	// GB28181-specific camera fields (only used when protocol is "gb28181").
	// The camera is SIP-pull: the NVR INVITEs the channel by device/channel GB code
	// and ingests its RTP/PS stream. URL is not used.
	GB28181 GB28181ChannelConfig `yaml:"gb28181,omitempty" json:"gb28181,omitempty"`

	// Dark frame filtering: skip recording segments that are too dark to be useful
	// (night without IR capability). Only applies to MJPEG/AVI cameras.
	// When enabled, each segment is brightness-checked at close time; dark segments
	// are marked merge_status='dark' and excluded from merge + cleaned up early.
	DarkFrameFilterEnabled bool `yaml:"dark_frame_filter_enabled,omitempty" json:"dark_frame_filter_enabled,omitempty"`
	DarkFrameThreshold     int  `yaml:"dark_frame_threshold,omitempty" json:"dark_frame_threshold,omitempty"` // 0-255, default 15

	// RecordingEnabled gates whether this camera writes segments to disk.
	// nil or true (default) = record normally. false = "live-only" mode: the
	// recorder stays connected and feeds the StreamHub (live preview, relay,
	// health all work) but writes NO segments — useful when the NVR is used
	// purely as a live/relay gateway and SD-card writes must be avoided.
	// Issue #36.
	RecordingEnabled *bool `yaml:"recording_enabled,omitempty" json:"recording_enabled,omitempty"`

	// MotionSource selects where the camera's motion signal comes from
	// (#711): "" | "nvr" — the NVR's own detectors (adaptive spikes, pixgate;
	// the default, current behavior). "camera:onvif" — subscribe to the
	// camera's ONVIF Pull-Point event service; tns1:VideoSource/MotionAlarm
	// events (mibee_cam WiFi-CSI contract v1.5 §13, or a standard camera's
	// motion detection) drive the recorder via the shared trigger surface and
	// exit adaptive timelapse with reason=onvif_motion. ONVIF protocol only.
	MotionSource string `yaml:"motion_source,omitempty" json:"motion_source,omitempty"`

	// ImagingType labels which imaging channel of the physical device this
	// camera entry records (dual-spectrum support): "" | "visible" — the
	// visible-light optics (default, existing behavior). "thermal" — the
	// thermal channel, typically the second entry created for the same
	// dual-spectrum device (one device, two channels, both recording 24/7).
	// Purely a semantic label: recording/streaming are identical. Two default
	// policies key off it — the AI push is skipped (vision.skip_cameras gets
	// the camera appended on transition; detection models are visible-light
	// trained and produce noise on thermal frames), and NVR-side motion
	// gating (adaptive/pixgate) is a poor fit (the thermal NUC shutter's
	// full-frame flash re-triggers pixel/spike detectors every calibration
	// cycle), so continuous recording is recommended.
	ImagingType string `yaml:"imaging_type,omitempty" json:"imaging_type,omitempty"`

	// SpectrumGroup explicitly links the channels of one dual-spectrum
	// device when they register as SEPARATE GB28181 SIP devices (each with
	// its own gb28181.device_id) instead of the standard one-device-two-
	// channels catalog shape. Camera entries sharing a non-empty
	// spectrum_group are treated as spectrum siblings in the live view
	// (channel switch chip + dual-pane). Purely a UI link: recording and
	// streaming behavior are identical. Non-empty values are limited to
	// [A-Za-z0-9._-] and 64 runes.
	SpectrumGroup string `yaml:"spectrum_group,omitempty" json:"spectrum_group,omitempty"`

	// AutoTimeSync opts this camera in/out of the time_sync.auto correction
	// loop (#time-sync): nil = follow the global setting; false = never
	// auto-correct this camera (status is still reported); true = correct
	// when the global loop is enabled. ONVIF protocol only.
	AutoTimeSync *bool `yaml:"auto_time_sync,omitempty" json:"auto_time_sync,omitempty"`

	// SegmentDuration overrides the global storage.segment_duration for THIS
	// camera only (#758) — the escape hatch for scenes that genuinely need
	// short rotation (e.g. high-time-resolution timelapse sampling) without
	// amplifying segment-create/rename/fsync/DB churn on every other camera.
	// Empty = global value.
	SegmentDuration string `yaml:"segment_duration,omitempty" json:"segment_duration,omitempty"`

	// ThermalReadout points the live-view temperature chip at the device's
	// readout endpoint (dual-spectrum thermal cameras; the SPEC-style
	// GET .../thermal/current JSON shape). The NVR polls it and republishes
	// on the SSE bus under thermal.temperature — the overlay lights up
	// without any player changes. Applies on restart (boot-wired).
	ThermalReadout *ThermalReadoutConfig `yaml:"thermal_readout,omitempty" json:"thermal_readout,omitempty"`

	// Patrol configures the preset patrol loop (#1443) for PTZ-capable
	// cameras: an ordered preset sequence the camera walks while the patrol
	// is running. Runtime state (running/paused) is not persisted — a
	// Schedule window re-arms it, otherwise the operator presses start.
	Patrol *PatrolConfig `yaml:"patrol,omitempty" json:"patrol,omitempty"`

	// RecordingMode selects the write-density strategy (issue #435):
	//   "" | "continuous" — record every frame (default, current behavior)
	//   "adaptive"        — dynamic timelapse: while the compressed-domain
	//                       activity signal (P-frame size baseline) stays calm
	//                       for CalmThreshold, only one keyframe per
	//                       TimelapseInterval is written; any activity spike
	//                       flushes the retained GOP pre-buffer and resumes
	//                       full-rate recording. H.264/H.265 cameras only.
	RecordingMode string `yaml:"recording_mode,omitempty" json:"recording_mode,omitempty"`

	// RecordingTier adds a CONTINUOUS sub-stream recording channel (#637):
	// "tiered" records the camera's low-bitrate sub-stream 24/7 as layer-1
	// rows (never-miss baseline) while the main stream keeps its
	// recording_mode density. Intended pairing for near-empty scenes:
	// adaptive + video_exit: false (+ pixgate) so the main stream is
	// event-only. "" = single-tier (default). Requires a sub-stream-capable
	// protocol (rtsp/onvif/gb28181).
	RecordingTier string `yaml:"recording_tier,omitempty" json:"recording_tier,omitempty"`

	// TierSegmentDuration overrides the layer-1 (sub-stream) segment rotation
	// window for THIS camera when recording_tier: tiered. The default (60s)
	// trades row count for write locality; longer windows (e.g. "5m") cut
	// tier-1 row production proportionally. Empty = default. Validated
	// 10s..6h. Independent of the main-stream segment_duration knobs.
	TierSegmentDuration string `yaml:"tier_segment_duration,omitempty" json:"tier_segment_duration,omitempty"`

	// Adaptive holds the tuning knobs for recording_mode: adaptive. Nil uses
	// the defaults in recorder.DefaultAdaptiveConfig.
	Adaptive *AdaptiveRecordingConfig `yaml:"adaptive,omitempty" json:"adaptive,omitempty"`

	// AudioTrigger arms loudness-triggered recording (issue #478) for
	// recording_mode: adaptive cameras: a loud 1-second G.711 window defers
	// timelapse entry and exits timelapse with a GOP + pre-trigger-audio
	// back-fill, so an abnormal sound on a static picture is recorded with
	// audio. G.711 (µ-law/A-law) cameras only — AAC/Opus have no decoder in
	// the static build (the recorder logs that the trigger stays inactive).
	AudioTrigger *CameraAudioTriggerConfig `yaml:"audio_trigger,omitempty" json:"audio_trigger,omitempty"`

	// Pixgate arms the pixel-domain fine gate (#636) for this camera: classic
	// CV over a ~1fps sampled decode of the sub-stream. Works standalone
	// (exits timelapse on confirmed blobs) and pairs with video_exit: false
	// (resident timelapse where pixgate becomes the video activity exit).
	Pixgate *CameraPixgateConfig `yaml:"pixgate,omitempty" json:"pixgate,omitempty"`

	// Recording schedule: restrict recording to specific time ranges (e.g. daytime only).
	// When nil or disabled, records 24/7. Uses the same TimeRange/ScheduleConfig
	// pattern as timelapse scheduling.
	RecordingSchedule *ScheduleConfig `yaml:"recording_schedule,omitempty" json:"recording_schedule,omitempty"`

	// ActivationState gates recorder startup. "" or "active" (default) = the camera
	// connects and records normally. "pending_activation" = the camera is persisted
	// (DB + config) and visible in the UI, but its recorder is NOT started and no
	// connection attempts are made — used by auto-discover for ONVIF devices that
	// require credentials the NVR does not yet have. The user supplies credentials
	// via the "activate" action, which flips this to "active" and starts the recorder.
	// See internal/autodiscover/ for the discovery engine.
	ActivationState string `yaml:"activation_state,omitempty" json:"activation_state,omitempty"`

	// CascadeEnabled gates this camera's participation in the GB28181 cascade
	// catalog (lower-platform role): nil or true (default) = advertised to the
	// upper platform and forwardable on INVITE; false = hidden from the
	// aggregated catalog and INVITEs for its channel are refused ("目录收敛" —
	// expose only a chosen subset of cameras to the upper platform). The
	// persisted channel-ID allocation is kept, so re-enabling restores the
	// same channel code and the upper's bindings survive.
	CascadeEnabled *bool `yaml:"cascade_enabled,omitempty" json:"cascade_enabled,omitempty"`

	// CascadeSubStream forwards the camera's on-demand SUB-stream to the
	// GB28181 upper platform instead of the main stream (#512/#513): the
	// low-res tier keeps the uplink bandwidth bounded for platforms that only
	// need a preview. INVITE falls back to main when the camera has no
	// sub-stream or its pull fails. Cameras without one are unaffected.
	CascadeSubStream bool `yaml:"cascade_sub_stream,omitempty" json:"cascade_sub_stream,omitempty"`

	// Push-out targets (relay): forward this camera's live stream to remote
	// destinations (another NVR's RTMP/SRT ingest, a live platform, a backup).
	// Applies to ANY camera protocol — the engine subscribes to the camera's
	// StreamHub, so no re-pull happens. Each entry is one independent target.
	PushTargets []PushTargetConfig `yaml:"push_targets,omitempty" json:"push_targets,omitempty"`
	// VisionTargets names the vision instances this camera's recordings are
	// pushed to (multi-instance routing). Empty = all enabled instances (the
	// single-instance default). Names must exist in vision.instances; validated
	// at the API layer with a 400 for unknown names.
	VisionTargets []string `yaml:"vision_targets,omitempty" json:"vision_targets,omitempty"`
	// Per-camera push-in retention override. nil = follow global retention,
	// 0 = live-only (no recording), N = keep N days. Only meaningful for srt/rtmp.
	PushRetentionDays *int `yaml:"push_retention_days,omitempty" json:"push_retention_days,omitempty"`
}

// ThermalReadoutConfig is the device-side temperature readout endpoint
// polled for the live-view chip. AuthHeader/AuthValue is a static-header
// seam for pre-SPEC integrations (intranet deployments); the finalized
// SPEC session auth replaces it without touching the poll loop.
//
// Kind "hikvision" reads a Hikvision thermographic camera's ISAPI
// pixel-to-pixel frame instead (scene max/min, spot probe on the native
// matrix, thermal→visible registration): URL is then optional — empty means
// the camera's own host (its ONVIF endpoint / stream URL) — Channel is the
// thermal video channel (default 2), and the camera's username/password
// answer the device's HTTP Digest challenge (no extra secret in the yaml).
type ThermalReadoutConfig struct {
	URL        string `yaml:"url,omitempty" json:"url,omitempty"`
	IntervalS  int    `yaml:"interval_s,omitempty" json:"interval_s,omitempty"` // default 2
	AuthHeader string `yaml:"auth_header,omitempty" json:"auth_header,omitempty"`
	AuthValue  string `yaml:"auth_value,omitempty" json:"auth_value,omitempty"`
	// Username/Password authenticate the readout when the camera row carries
	// no HTTP credentials of its own — a GB28181 auto-enrolled channel only
	// knows the platform's SIP password, so a Hikvision ISAPI readout on such
	// a channel carries the device's web credentials here. They take
	// precedence over the camera row's.
	Username string `yaml:"username,omitempty" json:"username,omitempty"`
	Password string `yaml:"password,omitempty" json:"password,omitempty"`
	Kind     string `yaml:"kind,omitempty" json:"kind,omitempty"`       // "" (SPEC JSON) | "hikvision"
	Channel  int    `yaml:"channel,omitempty" json:"channel,omitempty"` // hikvision: thermal channel, default 2
	// VisibleRect is the thermal FOV inside the visible picture (normalized
	// 0..1) for the dual-pane probe mirror, when the device does not report
	// its registration per frame — a Hikvision only sends VisibleValidRect
	// while visiblePicEnabled is on, which costs a full visible JPEG per
	// poll; turn it off and pin the rect here instead.
	VisibleRect *ThermalVisibleRect `yaml:"visible_rect,omitempty" json:"visible_rect,omitempty"`
}

// ThermalVisibleRect is a normalized (0..1) rectangle.
type ThermalVisibleRect struct {
	X float64 `yaml:"x" json:"x"`
	Y float64 `yaml:"y" json:"y"`
	W float64 `yaml:"w" json:"w"`
	H float64 `yaml:"h" json:"h"`
}

// ThermalReadoutKindHikvision is the Hikvision ISAPI radiometric readout.
const ThermalReadoutKindHikvision = "hikvision"

// Patrol executor modes (#1443). "" / PatrolModeAuto prefers the camera's
// native ONVIF preset tour (dwell/transition run on the device, immune to
// NVR restarts) and falls back to NVR-side preset recall when the device
// does not expose PresetTour; the explicit modes force one tier.
const (
	PatrolModeAuto   = "auto"
	PatrolModeNative = "native"
	PatrolModeNVR    = "nvr"
)

// PatrolStep is one stop of a preset patrol: a preset token saved on the
// camera plus the seconds to dwell there before moving on.
type PatrolStep struct {
	PresetToken string `yaml:"preset" json:"preset"`
	DwellSec    int    `yaml:"dwell,omitempty" json:"dwell,omitempty"` // default 10, clamped 3..3600
}

// PatrolConfig configures the preset patrol loop for a PTZ camera (#1443).
// The patrol only moves the camera while it is running (POST .../patrol/start
// or a schedule window); recording, pixgate and manual PTZ are untouched —
// manual PTZ commands pause the loop (see ResumeAfterSec).
type PatrolConfig struct {
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// Mode selects the executor: "" / "auto" | "native" | "nvr".
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty"`
	// Steps is the ordered preset sequence. 1..32 stops.
	Steps []PatrolStep `yaml:"steps,omitempty" json:"steps,omitempty"`
	// Schedule optionally gates the patrol to a daily window "HH:MM-HH:MM"
	// (local NVR time). Outside the window the patrol idles; a camera with
	// Enabled + Schedule starts automatically when the window opens.
	Schedule string `yaml:"schedule,omitempty" json:"schedule,omitempty"`
	// ReturnHome revisits the first step's preset when the patrol stops.
	ReturnHome bool `yaml:"return_home,omitempty" json:"return_home,omitempty"`
	// ResumeAfterSec auto-resumes this many seconds after a manual PTZ
	// command paused the patrol. 0 = stay paused until resumed explicitly.
	ResumeAfterSec int `yaml:"resume_after_s,omitempty" json:"resume_after_s,omitempty"`
}

// AdaptiveRecordingConfig tunes recording_mode: adaptive (issue #435).
// Durations are strings ("60s") parsed at wire-up, mirroring the
// frame_watchdog_timeout convention.
type AdaptiveRecordingConfig struct {
	// CalmThreshold is how long the activity signal must stay calm before the
	// recorder drops to sparse keyframe writing. Default "60s". Range 10s–30m.
	CalmThreshold string `yaml:"calm_threshold,omitempty" json:"calm_threshold,omitempty"`
	// TimelapseInterval is the keyframe cadence while in sparse mode.
	// Default "30s". Range 5s–10m.
	TimelapseInterval string `yaml:"timelapse_interval,omitempty" json:"timelapse_interval,omitempty"`
	// SpikeFactor is how many (MAD-floored) deviations above the P-frame size
	// baseline count as an activity spike. Default 5.0 (real-camera noise
	// calibration, issue #466). Range 1.5–20 — values above ~10 are for
	// high-noise scenes (e.g. constant cloud movement) where anything lower
	// never goes sparse (issue #475 field data).
	SpikeFactor float64 `yaml:"spike_factor,omitempty" json:"spike_factor,omitempty"`
	// GOPBufferBytes caps the in-memory GOP pre-buffer that makes the
	// timelapse→normal transition seamless. Default 32MB (must hold one full
	// camera GOP — 2K cameras with IDR intervals near the 30s timelapse
	// cadence overflow 16MB and lose the flush, issue #485). Range 1–64MB.
	GOPBufferBytes int64 `yaml:"gop_buffer_bytes,omitempty" json:"gop_buffer_bytes,omitempty"`
	// AmbientAudio keeps recording the audio track continuously while sparse
	// (#496 audio phase): the merge compresses the ambient span into a quiet
	// continuous atmosphere bed under the timelapse video (event spans keep
	// real audio). G.711 cameras only; ~28.8MB/h storage while sparse.
	AmbientAudio bool `yaml:"ambient_audio,omitempty" json:"ambient_audio,omitempty"`
	// TimelapseFrameMs is the compressed-timeline cadence the merge writes
	// sparse dwell samples at: preset 100 / 300 / 500 ms, 0/unset = 100.
	TimelapseFrameMs int `yaml:"timelapse_frame_ms,omitempty" json:"timelapse_frame_ms,omitempty"`
	// AmbientArchive additionally keeps the raw continuous ambient audio as a
	// sidecar file (<segment>.g711) beside the recording for post-production
	// (the merged product still only carries the atmosphere bed). Only
	// meaningful with ambient_audio; default false.
	AmbientArchive bool `yaml:"ambient_archive,omitempty" json:"ambient_archive,omitempty"`
	// NoiseFloorBytes is an ABSOLUTE per-frame byte floor (#635): P-frames
	// smaller than this never count as exit spikes, guarding cameras whose
	// encoder starves its bitrate (night mode / rate-control collapse) where
	// the relative spike metric fires on jitter. 0/unset = disabled (the
	// self-calibrating auto floor still applies unless auto_noise_floor:
	// false). Range 0–8MB.
	NoiseFloorBytes float64 `yaml:"noise_floor_bytes,omitempty" json:"noise_floor_bytes,omitempty"`
	// AutoNoiseFloor self-calibrates the absolute floor from TIMELAPSE dwell
	// (#635): sparse-mode frames are known-static, so their p99 size ×1.25
	// (capped at 4× the rolling median) becomes the camera-specific noise
	// ceiling. nil/unset = enabled.
	AutoNoiseFloor *bool `yaml:"auto_noise_floor,omitempty" json:"auto_noise_floor,omitempty"`
	// VideoExit gates the video-spike exit path (#638). false = "resident
	// timelapse": the camera stays sparse through video noise (rain, water
	// glare, foliage) and only audio events or external semantic triggers
	// (POST /api/cameras/{id}/adaptive/trigger) resume full-rate. nil/unset
	// = enabled (video exits work as before).
	VideoExit *bool `yaml:"video_exit,omitempty" json:"video_exit,omitempty"`
}

// CameraPixgateConfig arms the pixel-domain fine gate (#636): a low-rate
// sampled decode of the camera's SUB-stream feeding a classic-CV activity
// gate (background model + blob area + ROI masks + persistence). Confirmed
// activity triggers full-rate via the recorder's pixel trigger — the
// NVR-internal answer to rain/glare noise the compressed-domain signal
// cannot separate from real motion. Requires an RTSP-reachable sub-stream
// and ffmpeg (optional dependency; the gate stays off without it).
type CameraPixgateConfig struct {
	// Enabled arms the gate for this camera.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// SampleFPS is the sampling rate (default 1; range 0.2–2).
	SampleFPS float64 `yaml:"sample_fps,omitempty" json:"sample_fps,omitempty"`
	// MinAreaPct is the largest-blob area as % of the analysis grid that
	// counts as activity (default 1.5; range 0.1–50).
	MinAreaPct float64 `yaml:"min_area_pct,omitempty" json:"min_area_pct,omitempty"`
	// Persist is the consecutive active samples required to confirm
	// (default 2; range 1–10).
	Persist int `yaml:"persist,omitempty" json:"persist,omitempty"`
	// Hold is how long each confirmed sample keeps full-rate armed
	// (default "30s"; range 1s–10m).
	Hold string `yaml:"hold,omitempty" json:"hold,omitempty"`
	// GhostSecs is how long a STATIC blob (light switched on, parked car,
	// lens water drop) may keep triggering before the background model
	// absorbs it (default 300s; range 0–3600, 0 = default). A moving
	// object is never absorbed.
	GhostSecs float64 `yaml:"ghost_secs,omitempty" json:"ghost_secs,omitempty"`
	// Masks are exclusion polygons in normalized [0,1] coordinates — sky,
	// water, street: regions whose permanent shimmer must never read as
	// activity.
	Masks []PixgateMask `yaml:"masks,omitempty" json:"masks,omitempty"`
}

// PixgateMask is one ROI exclusion polygon.
type PixgateMask struct {
	Name   string       `yaml:"name,omitempty" json:"name,omitempty"`
	Points [][2]float64 `yaml:"points" json:"points"`
}

// CameraAudioTriggerConfig tunes audio_trigger (issue #478).
type CameraAudioTriggerConfig struct {
	// Enabled arms the loudness input. When false the recorder behaves
	// exactly as before #478.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// MinDBFS is the loudness threshold over a 1-second window, in dBFS
	// (20·log10(rms/32768)). Default -45. Range -90–0 (0 = default).
	MinDBFS float64 `yaml:"min_dbfs,omitempty" json:"min_dbfs,omitempty"`
	// PreCaptureS is how many seconds of pre-trigger audio a timelapse-exit
	// flush back-fills into the segment. Default 3. Range 0–30.
	PreCaptureS int `yaml:"pre_capture_s,omitempty" json:"pre_capture_s,omitempty"`
}

// PushTargetConfig defines one push-out (relay) destination for a camera.
type PushTargetConfig struct {
	ID                  string                `yaml:"id" json:"id"` // stable id within the camera (kebab/uuid)
	Name                string                `yaml:"name,omitempty" json:"name,omitempty"`
	Protocol            string                `yaml:"protocol" json:"protocol"` // "rtmp" or "rtsp"
	URL                 string                `yaml:"url" json:"url"`           // rtmp://host[:port]/app/key | rtsp://host[:port]/path
	Enabled             bool                  `yaml:"enabled" json:"enabled"`
	Platform            string                `yaml:"platform,omitempty" json:"platform,omitempty"`                 // preset name (bilibili/douyin/youtube/kuaishou/generic/empty)
	TranscodePolicy     string                `yaml:"transcode_policy,omitempty" json:"transcode_policy,omitempty"` // auto/force_sw/off/passthrough
	TranscodeEngine     string                `yaml:"transcode_engine,omitempty" json:"transcode_engine,omitempty"` // ffmpeg/auto/native (default ffmpeg)
	VideoPresetOverride *VideoPresetOverrides `yaml:"video_preset_override,omitempty" json:"video_preset_override,omitempty"`
	SourceURL           string                `yaml:"source_url,omitempty" json:"source_url,omitempty"` // optional: if set, relay uses FFmpeg to pull from this URL instead of hub
	UseFFmpeg           bool                  `yaml:"use_ffmpeg,omitempty" json:"use_ffmpeg,omitempty"` // if true, use FFmpeg subprocess for relay (compatibility mode)
}

// VideoPresetOverrides allows overriding individual encoding parameters
// for a push target. Only non-zero/non-empty fields are applied.
type VideoPresetOverrides struct {
	Resolution       string `yaml:"resolution,omitempty" json:"resolution,omitempty"`
	Framerate        int    `yaml:"framerate,omitempty" json:"framerate,omitempty"`
	VideoBitrateKbps int    `yaml:"video_bitrate_kbps,omitempty" json:"video_bitrate_kbps,omitempty"`
	GopSeconds       int    `yaml:"gop_seconds,omitempty" json:"gop_seconds,omitempty"`
	Profile          string `yaml:"profile,omitempty" json:"profile,omitempty"`
	Bframes          int    `yaml:"bframes,omitempty" json:"bframes,omitempty"`
}

// HealthOverrides allows per-camera health monitoring threshold overrides.
// When set, non-zero values take precedence over global health config.
type HealthOverrides struct {
	MaxIDRInterval         string  `yaml:"max_idr_interval,omitempty"`
	BitrateChangeThreshold float64 `yaml:"bitrate_change_threshold,omitempty"`
	MinFPS                 int     `yaml:"min_fps,omitempty"`
	OfflineThreshold       string  `yaml:"offline_threshold,omitempty"`
	FreezeTimeout          string  `yaml:"freeze_timeout,omitempty"`
}

// XiaomiConfig holds Xiaomi cloud authentication settings.
type XiaomiConfig struct {
	UserID string `yaml:"user_id"` // Xiaomi account user ID (from auth response)
	Token  string `yaml:"token"`   // Xiaomi passToken for API access
	Region string `yaml:"region"`  // Region code (e.g. "cn", "sg", "de")
}
