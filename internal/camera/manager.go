package camera

// This file defines the CameraManager: its struct fields, the constructor
// (NewCameraManager), and the option/auxiliary types. All behavioral methods
// live in focused files split out by responsibility (#225):
//   - lifecycle.go        Start/Stop + per-camera manual controls + helpers
//   - hub.go              StreamHub lifecycle + metrics wiring
//   - transcode.go        post-recording transcoding integration
//   - stream_keys.go      RTMP/SRT stream-key + push-protocol resolution
//   - config_accessors.go lock-free config/manager accessors
//   - status.go           status reads + health-manager integration
//   - registry.go         copy-on-write snapshot registry (concurrency core)
//   - crud.go, rediscovery.go, timelapse.go, recorder_factory.go, onvif_client.go, …

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/health"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/recorder"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/substream"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timelapse"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
)

var logger = slogx.Component("camera-manager")

// CameraUpdate holds optional fields for updating a camera.
// Only non-nil fields will be applied.
type CameraUpdate struct {
	Name           *string
	URL            *string
	Protocol       *string
	Encoding       *string
	Username       *string
	Password       *string
	Description    *string
	Location       *string
	Brand          *string
	Model          *string
	SerialNumber   *string
	RetentionDays  *int
	ONVIFEndpoint  *string
	ProfileToken   *string
	StreamEncoding *string
	// Sub-stream fields (#512): manual overrides for the sub profile token
	// (ONVIF) and the sub stream URL (any RTSP-capable protocol). They do not
	// restart the recorder — sub consumers pick them up on their next start.
	SubProfileToken *string
	SubStreamURL    *string
	Channel         *string
	Transcoding     *config.CameraTranscodingConfig
	AudioEnabled    *bool
	// AudioInRecordings keeps the camera's real audio track in recorded
	// segments (default off). nil = unchanged.
	AudioInRecordings *bool
	// Dark frame filtering
	DarkFrameFilterEnabled *bool
	DarkFrameThreshold     *int
	// RecordingEnabled gates segment writes (false = live-only). nil = unchanged.
	RecordingEnabled *bool
	// CascadeEnabled gates GB28181 cascade exposure (false = hidden from the
	// upper platform's catalog and INVITEs refused). nil = unchanged. Takes
	// effect at the next catalog response / INVITE — no recorder restart.
	CascadeEnabled *bool
	// CascadeSubStream forwards the camera's low-res tier to the upper
	// platform (#512). nil = unchanged; applied at the next INVITE.
	CascadeSubStream *bool
	// Recording schedule
	RecordingSchedule *config.ScheduleConfig
	// RecordingMode selects the write-density strategy (#435): ""/"continuous"
	// or "adaptive". nil = unchanged. Changing it (or Adaptive params) requires
	// a recorder restart — the mode is read at recorder construction.
	RecordingMode *string
	// RecordingTier enables the continuous sub-stream recording channel
	// (#637): ""/"single" or "tiered". nil = unchanged. Tier changes are read
	// by the tiered-recording service — applies on NVR restart.
	RecordingTier *string
	// MotionSource (#711): ""/"nvr" (NVR-side detectors) or "camera:onvif"
	// (subscribe to the camera's Pull-Point MotionAlarm events). nil =
	// unchanged; the subscription reconciles immediately (no restart).
	MotionSource *string
	// ImagingType labels the device's imaging channel (dual-spectrum):
	// ""/"visible" or "thermal". nil = unchanged. Semantic label — no recorder
	// restart. Setting it to thermal applies the default policy: the camera is
	// appended to vision.skip_cameras (removal is manual, so a deliberate
	// un-skip survives later edits).
	ImagingType *string
	// SpectrumGroup links the channels of one dual-spectrum device that
	// register as separate GB28181 SIP devices. nil = unchanged; "" clears.
	// Purely a UI link — no recorder restart.
	SpectrumGroup *string
	// AutoTimeSync (#time-sync): per-camera opt in/out of the automatic
	// clock-correction loop. nil = unchanged (follow global setting).
	AutoTimeSync *bool
	// MJPEGForm (#761): ""/"avi" (single-file AVI container, the default) or
	// "dir" (legacy per-frame JPEG directory). nil = unchanged; applies on
	// NVR restart (resolved when the recorder is built).
	MJPEGForm *string
	// Pixgate arms the pixel-domain fine gate (#636). nil = unchanged;
	// applies on NVR restart (the service reads config at boot).
	Pixgate  *config.CameraPixgateConfig
	Adaptive *config.AdaptiveRecordingConfig
	// AudioTrigger arms loudness-triggered recording (#478) on adaptive
	// cameras. nil = unchanged; {enabled:false} disarms. Changes require a
	// recorder restart (read at recorder construction).
	AudioTrigger *config.CameraAudioTriggerConfig
	// Patrol replaces the preset-patrol configuration (#1443). nil =
	// unchanged. Pure PTZ orchestration — never touches the recorder; the
	// running patrol picks up config changes on its next loop iteration and
	// a stopped patrol on its next start.
	Patrol *config.PatrolConfig
	// Push/ingest camera fields (SRT/RTMP). nil = unchanged.
	StreamKey     *string
	SRTPassphrase *string
	SRTStreamID   *string
	// Push-out relay targets (replace the whole list when set). nil = unchanged.
	PushTargets       *[]config.PushTargetConfig
	PushRetentionDays *int
	// Vision instance routing (replace the whole list when set; empty = all
	// enabled instances). nil = unchanged.
	VisionTargets *[]string
	// IP self-healing: stable hardware ID (ONVIF serial) + candidate subnets.
	// nil = unchanged. Empty string/nil slice = clear.
	StableID    *string
	SubnetHints *[]string
	// ActivationState gates recorder startup: "active" (default) or
	// "pending_activation". Set to "active" by ActivateCamera to flip a
	// pending camera live. nil = unchanged. See CameraConfig.ActivationState.
	ActivationState *string
	// GB28181 channel binding (protocol "gb28181"). nil = unchanged; changing
	// DeviceID/ChannelID restarts the recorder (the SIP session must be
	// re-INVITEd to the new channel).
	GB28181 *config.GB28181ChannelConfig
	// Group is the camera-management grouping label (v36, UI organization
	// only). nil = unchanged; empty string = ungroup. DB-only — no recorder
	// restart, not persisted to YAML.
	Group *string
	// AudioLinkCameraID associates an audio-only device (encoding "audio")
	// with the video camera its recordings replay alongside (v43). nil =
	// unchanged; empty string = free-standing mic. DB-only metadata — no
	// recorder restart, not persisted to YAML. Existence/shape validation is
	// the API layer's job.
	AudioLinkCameraID *string
}

type CameraManager struct {
	cfg *config.Config
	// recordGates let the recorder flip live-only/recording without a restart (#1225).
	recordGatesMu sync.Mutex
	recordGates   map[string]*recorder.RecordGate
	store         *storage.Manager
	db            *storage.DB
	configPath    string
	metrics       *metrics.Metrics
	// subStreams pulls camera sub-streams on demand (#513). Constructed here,
	// torn down with the manager; per-camera teardown rides the camera
	// lifecycle (StopCamera/RemoveCamera/UpdateCamera).
	subStreams         *substream.Manager
	mergeMgr           *merge.MergeManager                     // segment merge manager (nil = no merge)
	timelapseMergeMgr  *timelapse.RollingMergeManager          // timelapse rolling merge (nil = no merge)
	transcodeMgr       *transcoding.TranscodeManager           // transcoding manager (nil = no transcoding)
	healthMgr          *health.Manager                         // health monitoring (nil when disabled)
	scheduler          *timelapse.Scheduler                    // timelapse schedule evaluator
	scheduleMonitors   map[string]context.CancelFunc           // camera_id -> cancel func for schedule monitor
	keyframeExtractors map[string]*timelapse.KeyframeExtractor // camera_id -> keyframe extractor (H.264/H.265)
	framePollers       map[string]*timelapse.SnapshotCapturer  // camera_id -> frame poller (MJPEG/JPEG latest_frame)
	// auxMu guards the auxiliary lifecycle bookkeeping maps (scheduleMonitors,
	// keyframeExtractors, framePollers). These are NOT part of the registry
	// snapshot (they're per-camera lifecycle handles, mutated only by the
	// lifecycle path) and have their own mutex so lifecycle operations don't
	// serialize against registry reads.
	auxMu sync.Mutex
	// lifecycleMu holds per-camera mutexes (camera_id → *sync.Mutex) used by
	// withCameraLifecycle to serialize start/stop/restart for a single camera,
	// preventing concurrent-recorder-construction leaks. See registry.go.
	lifecycleMu sync.Map
	// startStopMu serializes the top-level Start/Stop pair. App wiring runs
	// Start detached (internal/app spawns it in a goroutine so readiness doesn't
	// wait on cameras), so Stop can arrive while Start is still registering
	// recorders — without this lock the teardown races the registration
	// (fields + the recorder snapshot itself, leaking recorders that Stop
	// never sees). Per-camera operations use withCameraLifecycle instead.
	startStopMu sync.Mutex
	// snapshot is the immutable, atomically-published registry view consumed by
	// ALL lock-free reads (GetRecorder/GetHub/Status/statusSnapshot/counts). See
	// registry.go. Writes go through apply(); lifecycle I/O runs outside any lock
	// and is serialized per-camera by the actor (actor.go).
	snapshot atomic.Pointer[snapshot]
	// configMu serializes the apply() write path (snapshot clone + mutate +
	// store) AND cfg.Cameras mutation + persistConfig disk writes. It is the
	// ONLY mutex covering registry state, and it is held only for nanosecond map
	// copies plus millisecond disk writes — never for network I/O or rec.Start.
	configMu         sync.Mutex
	onvifClients     map[string]*onvif.Client            // camera_id → cached ONVIF client
	onvifMu          sync.Mutex                          // protects onvifClients + testPTZControllers
	testPTZCtlrs     map[string]onvif.PTZController      // camera_id → PTZ controller override (testing only)
	testTourCtlrs    map[string]onvif.TourController     // camera_id → preset-tour controller override (testing only)
	errorDetails     map[string]*model.CameraErrorDetail // cameraID → latest error detail
	errorDetailsMu   sync.RWMutex                        // protects errorDetails
	eventSubscribers map[string]onvif.EventSubscriber    // camera_id → event subscriber
	// motionSubErrors remembers the last camera:onvif subscription failure
	// per camera (#711) — a failed subscriber is discarded, but the UI
	// diagnostics must still say "device does not implement events".
	motionSubErrors map[string]string
	// motionAction is the shared trigger-dispatcher entry (#711) used for
	// camera-side ONVIF MotionAlarm events; nil = motion actions dropped.
	motionAction func(cameraID, action string, duration time.Duration)
	// gbChannelImagingProbe resolves a GB28181 channel's catalog imaging
	// marking (PhotoelectricImagingType, GB/T 28181-2022) for auto-labeling
	// at enroll time; nil = no labeling. Set once at boot before the SIP
	// server starts (same wiring contract as motionAction).
	gbChannelImagingProbe func(deviceID, channelID string) (int, bool)
	// eventSubscriberFactory overrides subscriber construction (test seam
	// for the #711 motion wiring; nil = per-camera ONVIF client path).
	eventSubscriberFactory func(ctx context.Context, cameraID string, cb onvif.EventCallback) (onvif.EventSubscriber, error)
	// pushSubscriberFactory overrides push-subscriber construction (test seam
	// for the #922 push transport; nil = per-camera ONVIF client path). The
	// onFallback hook must be wired into the subscriber's degrade path.
	pushSubscriberFactory func(ctx context.Context, cameraID, notifyURL string, cb onvif.EventCallback, onFallback func(cameraID, reason string)) (onvif.EventSubscriber, error)
	// pushTokens are the per-camera random notify-path tokens (#922): the
	// token in /api/onvif/notify/{cameraID}/{token} is the endpoint's
	// credential (ONVIF devices cannot BasicAuth). Guarded by onvifMu.
	pushTokens map[string]string
	// pushDeclined records why a camera is NOT on the push transport (#922):
	// device faulted the Subscribe probe, or a renew degraded it. Persisted
	// for the process lifetime so EnsureMotionSubscription doesn't re-probe
	// on every reconcile; cleared on camera teardown (update/re-enable).
	// Guarded by onvifMu.
	pushDeclined    map[string]string
	deviceInfoCache map[string]*onvif.DeviceInfo // camera_id → cached device info
	deviceInfoMu    sync.RWMutex                 // protects deviceInfoCache
	eventBus        *event.EventBus              // event bus for publishing segment events
	// relayMgr (optional) is notified when a camera's push-out targets change so
	// the relay engine can reconcile. Interface-typed to avoid a camera<->relay
	// import cycle.
	relayMgr RelayManager
	// gb28181Inviter (optional) sends SIP INVITE to start media sessions for
	// GB28181 cameras. When set, starting a GB28181 recorder auto-triggers INVITE.
	gb28181Inviter GB28181Inviter
	// gb28181SessionEnder recycles a channel session when its recorder is
	// replaced (camera update/restart), so the next auto-INVITE binds the
	// new recorder instead of streaming into a stale one.
	gb28181SessionEnder GB28181SessionEnder
	// gbEnroll orders GB28181 auto-enroll against retire per channel: the SIP
	// server runs both concurrently for one channel (gb_enroll.go).
	gbEnroll gbEnrollGate
	// backfillWg tracks the startup stable_id backfill goroutine so Stop can
	// wait for it to exit before returning. Without this, the goroutine can
	// outlive the DB handle and crash with "sql: database is closed" when the
	// test/process tears down resources (flaky TestStartupBackfillStableID).
	backfillWg sync.WaitGroup
	// onvifEnsureWg tracks the per-recorder-start ONVIF backfill goroutines
	// (ensureStableID / ensureProfileToken / ensureEncoding) spawned from
	// startRecorderLocked. Each does its own configMu.Lock + persistConfig +
	// DB write with a 15s timeout ctx; without joining them in Stop, those
	// writes could race the DB/config teardown that Stop initiates (#163).
	onvifEnsureWg sync.WaitGroup
	// Hub stats flusher state (#469): periodic exporter of hub per-consumer
	// atomics to Prometheus. The maps are touched only by the flusher goroutine;
	// hubFlusherMu guards the stop channel against start/stop callers.
	hubFlusherOnce sync.Once
	hubFlusherMu   sync.Mutex
	hubFlusherStop chan struct{}
	hubFlushLast   map[string][2]int64 // camera\x00consumer → last flushed {sends, bytes}
	hubBytesLast   map[string]int64    // camera → last flushed hub bytesIn
}

// RelayManager is the subset of *relay.Manager the camera manager calls. Kept
// here as an interface (taking config.PushTargetConfig) so internal/camera
// doesn't import internal/relay.
type RelayManager interface {
	SetCameraTargets(cameraID string, cfgs []config.PushTargetConfig)
	RemoveCamera(cameraID string)
}

func NewCameraManager(cfg *config.Config, store *storage.Manager, db *storage.DB, configPath string, opts ...any) *CameraManager {
	var m *metrics.Metrics
	var mm *merge.MergeManager
	var tm *transcoding.TranscodeManager
	var tmm *timelapse.RollingMergeManager
	var appLoc *time.Location
	var eb *event.EventBus
	for _, opt := range opts {
		switch v := opt.(type) {
		case *metrics.Metrics:
			m = v
		case *merge.MergeManager:
			mm = v
		case *transcoding.TranscodeManager:
			tm = v
		case *timelapse.RollingMergeManager:
			tmm = v
		case *time.Location:
			appLoc = v
		case *event.EventBus:
			eb = v
		}
	}
	if eb == nil {
		logger.Warn("CameraManager created with nil EventBus — segment events will not be published")
	} else {
		logger.Info("CameraManager created with EventBus")
	}
	cm := &CameraManager{
		cfg:                cfg,
		store:              store,
		db:                 db,
		configPath:         configPath,
		metrics:            m,
		mergeMgr:           mm,
		transcodeMgr:       tm,
		timelapseMergeMgr:  tmm,
		scheduler:          timelapse.NewScheduler(appLoc),
		scheduleMonitors:   make(map[string]context.CancelFunc),
		keyframeExtractors: make(map[string]*timelapse.KeyframeExtractor),
		framePollers:       make(map[string]*timelapse.SnapshotCapturer),
		errorDetails:       make(map[string]*model.CameraErrorDetail),
		onvifClients:       make(map[string]*onvif.Client),
		eventSubscribers:   make(map[string]onvif.EventSubscriber),
		motionSubErrors:    make(map[string]string),
		pushTokens:         make(map[string]string),
		pushDeclined:       make(map[string]string),
		deviceInfoCache:    make(map[string]*onvif.DeviceInfo),
		hubFlushLast:       make(map[string][2]int64),
		hubBytesLast:       make(map[string]int64),
		eventBus:           eb,
	}
	cm.subStreams = newSubStreamManager(
		substream.Config{
			Resolver: cm.resolveSubTarget,
			WireHub: func(hub *streamhub.StreamHub, cameraID string) {
				wireHubMetrics(hub, cameraID, m)
			},
		},
		subIdleTimeoutS(cfg),
		subReadyTimeoutS(cfg),
	)
	// Publish the initial immutable snapshot. Config pointers seed the configs
	// map from cfg.Cameras so GetCameraConfig works before Start() runs. The
	// recorders/hubs maps start empty (populated as recorders start). Guard
	// against a nil cfg (some tests construct a manager with a nil config).
	initSnap := newSnapshot()
	if cfg != nil {
		for i := range cfg.Cameras {
			initSnap.configs[cfg.Cameras[i].ID] = &cfg.Cameras[i]
		}
	}
	cm.snapshot.Store(initSnap)
	// Thermal-channel GB alarm linkage: consume gb28181.alarm off the bus
	// for record + evidence-snapshot dispatch on thermal cameras (nil bus =
	// no-op). See thermal_alarm.go.
	cm.armThermalGBAlarmLinkage()
	return cm
}

// SetTimezone hot-swaps the timezone used for timelapse / recording-schedule
// evaluation (settings PUT hook) — the next evaluation picks it up without a
// restart. Periodic-merge scheduling has its own setter on the merge
// scheduler and per-camera managers.
func (m *CameraManager) SetTimezone(loc *time.Location) {
	m.scheduler.SetLocation(loc)
}
