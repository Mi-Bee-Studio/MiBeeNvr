package app

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/autodiscover"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/backup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/cleanup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/credprobe"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/dlna"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/doorbell"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/ftp"
	gb28181 "github.com/Mi-Bee-Studio/MiBeeNvr/internal/gb28181"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/health"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/hls"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/iobudget"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/license"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/migration"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/motion"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mqtt"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/notify"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/objectstore"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/offload"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onboarding"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2p"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/pixgate"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/relay"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/rtmp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/rtsp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/snapshot"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/sntp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/srt"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timelapse"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timesync"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/vision"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webdav"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webrtc"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/whip"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/wsstream"
	"github.com/mickeyzzc/gb28181-go/platform"
	gbcascade "github.com/mickeyzzc/gb28181-go/platform/cascade"
	gbsip "github.com/mickeyzzc/gb28181-go/platform/sip"
)

// appDeps holds every manager/handler/router constructed by buildAppDeps and
// consumed by registerServices. Splitting RunFree into construct + register
// phases requires a shared state object so the registration closures (which
// capture the managers) can live in a separate function/file from the
// construction that builds them (#138).
//
// Field order matches construction order in buildAppDeps, not registration
// order — these are independent. The Start/Stop sequence registered in
// registerServices is what matters for correctness; buildAppDeps order only
// matters insofar as each manager needs its dependencies constructed first.
// logShipper is the remote-log sink contract shared by remotelog.Handler
// (jsonline/loki NDJSON POST) and otelx.OTLPLogHandler (OTLP/HTTP export):
// an slog.Handler fanned out into the default logger, closed on the
// service-stop path.
type logShipper interface {
	slog.Handler
	Close()
}

type appDeps struct {
	// Inputs / config
	cfg        *config.Config
	configPath string

	// Storage + observability
	db           *storage.DB
	dbStopWAL    context.CancelFunc // cancels the db service's WAL maintenance loop (#752)
	store        *storage.Manager
	migrationMgr *migration.Migrator
	metrics      *metrics.Metrics
	eventBus     *event.EventBus
	authMW       func(http.Handler) http.Handler
	// viewerLoginBinder 挂接分享观看者核验（p2p Manager 存活时由
	// registerP2PService 调用；分享执行链 user-tenant-model §7）。
	viewerLoginBinder func(mgr *p2p.Manager)
	// remoteLogH is either remotelog.Handler (jsonline/loki) or otelx.OTLPLogHandler
	// (format=otlp) — both satisfy the Close() service-stop contract.
	remoteLogH      logShipper
	appLoc          *time.Location
	backupScheduler *backup.Scheduler // scheduled automatic backups (#63); nil = disabled
	ioBudget        *iobudget.Bucket  // shared background I/O budget (#751); nil = off (default)
	unlinkBudget    *iobudget.Bucket  // recursive-deletion unlink guardrail (#755); nil = off

	// Merge / transcode / timelapse
	mergeMgr              *merge.MergeManager
	recordRollingMergeMgr *merge.RollingMergeCoordinator // quasi-real-time merge (registered as "rolling-merge" service)
	transcodeMu           sync.Mutex
	transcodeMgr          *transcoding.TranscodeManager
	transcodeCancel       context.CancelFunc
	onTranscodingChanged  func() error
	rollingMergeMgr       *timelapse.RollingMergeManager // timelapse rolling merge (wired to API handler)
	mergeScheduler        *timelapse.MergeScheduler
	periodicMergeManagers map[string]*timelapse.PeriodicMergeManager // per-camera (nil Timelapse = absent); asserted by wiring tests
	// mergeCatchUpSpecs + mergeRunFunc back the startup catch-up pass
	// (timelapse.RunCatchUp): specs are collected while the per-camera
	// managers are built; the mergeScheduler service launches the pass with
	// them so windows missed across a restart are re-merged.
	mergeCatchUpSpecs []timelapse.CatchUpCamera
	mergeRunFunc      func(ctx context.Context, cameraID string, refTime time.Time) error
	// timelapseSourceDeleter backs the per-camera delete_recordings_after_merge
	// option; shared by boot managers and lazily rebuilt ones (config edited at
	// runtime), wired in buildMaintenanceDeps.
	timelapseSourceDeleter timelapse.SourceRecordingDeleter
	visionMgr              *vision.Coordinator // NVR→Vision push coordinator
	motionAnalyzer         *motion.Analyzer    // offline motion-score service (issue #435)
	pixgateMgr             *pixgate.Manager    // pixel-domain fine gate (issue #636)

	// Camera + health + relay
	camMgr       *camera.CameraManager
	timeSyncSvc  *timesync.Service
	credProbeSvc *credprobe.Service
	sntpServer   *sntp.Server
	healthMgr    *health.Manager
	relayMgr     *relay.Manager

	// licenseMgr 授权（P2P 门控与 /api/license 共享同一实例，
	// API 安装新文档热生效）。恒非 nil（未配文档时状态 none）。
	licenseMgr *license.Manager

	// Streaming
	hlsMgr    *hls.Manager
	webrtcMgr *webrtc.Manager
	wsMgr     *wsstream.Manager

	// Ingest listeners (optional)
	mqttClient    *mqtt.Client
	mqttStatusPub *mqtt.StatusPublisher
	notifySvc     *notify.Service // outbound alert webhook dispatcher (optional)
	// notifyCancel cancels a HOT-restarted dispatcher's context (settings
	// PUT hook rebuilds it outside the boot registry).
	notifyCancel context.CancelFunc
	// dlnaCancel / doorbellCancel — same hot-restart context ownership for
	// the DLNA and doorbell servers.
	dlnaCancel     context.CancelFunc
	doorbellCancel context.CancelFunc
	// rtmpCancel / rtspOutCancel — hot-restart contexts for the RTMP and
	// RTSP-output listeners (SRT starts without a context).
	rtmpCancel    context.CancelFunc
	rtspOutCancel context.CancelFunc
	// onNotificationsChanged re-runs the dispatcher lifecycle after a
	// settings PUT mutated cfg.Notifications (stop old → rebuild → start).
	// Wired in builders_maintenance; nil = the PUT flags a restart.
	onNotificationsChanged func() error
	// onDLNAChanged / onDoorbellChanged — same lifecycle hooks for the DLNA
	// media server and the SIP doorbell ingress.
	onDLNAChanged     func() error
	onDoorbellChanged func() error
	// onRTMPChanged / onSRTChanged / onRTSPOutputChanged — listener lifecycle
	// hooks for the ingest/egress listeners. A port rebind drops in-flight
	// publisher/puller connections (clients auto-retry).
	onRTMPChanged       func() error
	onSRTChanged        func() error
	onRTSPOutputChanged func() error
	snapRunner          *snapshot.Runner // MQTT snapshot trigger: capture → persist → event (#656)
	ftpServer           *ftp.Server
	dlnaServer          *dlna.Server
	doorbellServer      *doorbell.Server
	// onboarding is the zero-touch camera onboarding manager (#1120); nil
	// unless camera_onboarding.enabled.
	onboarding *onboarding.Manager
	// autoDiscoverSvc is ALWAYS constructed so the settings PUT can toggle
	// discovery live; onAutoDiscoverSvc applies the current config to it
	// (start/restart/stop listener+scanner, no NVR restart).
	autoDiscoverSvc       *autodiscover.Service
	onAutoDiscoverChanged func() error
	rtmpServer            *rtmp.Server
	srtListener           *srt.Listener
	whipServer            *whip.Server
	rtspServer            *rtsp.Server
	gbMu                  sync.Mutex
	gb28181Server         *gbsip.Server
	talkUplinks           *gb28181.TalkUplinkRegistry
	gb28181Cascade        *gbcascade.Service
	gb28181DevMgr         *platform.DeviceManager
	gb28181SessionMgr     *platform.SessionManager
	gbSnapMgr             *gb28181.SnapshotSessionManager
	gbPTZ                 *platform.PTZController
	gbCancel              context.CancelFunc
	onGB28181Changed      func() error

	// Cleanup
	cleanupMgr     *cleanup.CleanupManager
	webdavSrv      *webdav.Server
	archiveDeleter *cleanup.ArchiveDeleter

	// Offload (optional, issue #874): S3-compatible remote upload of merged
	// recordings. nil = storage.remote disabled.
	offloadMu              sync.Mutex
	offloadMgr             *offload.Manager
	offloadStore           objectstore.Store
	offloadProxy           *offload.Proxy
	offloadCancel          context.CancelFunc
	onRemoteOffloadChanged func() error

	// HTTP layer
	handler    *api.Handler
	router     http.Handler
	httpServer *http.Server

	// Startup background goroutine lifecycle (CleanupTempFiles +
	// ReconcileOrphanedFiles). The cancel+wg are consumed by the "startup-bg"
	// service's Stop so those goroutines exit before App returns (#143).
	startupBgCancel context.CancelFunc
	startupBgWG     *sync.WaitGroup
}
