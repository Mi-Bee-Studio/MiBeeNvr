package api

// Dependency-injection setters on Handler. The handler is constructed with the
// core managers in NewHandler; optional subsystems (streaming managers, health,
// vision, relay, timelapse, API-key store, WHIP) are attached afterwards by the
// app wiring. Split out of handler.go so the constructor and route table stay
// readable.

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/flv"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/gb28181"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/relay"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timelapse"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/vision"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webrtc"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/whip"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/wsstream"
	"github.com/mickeyzzc/gb28181-go/platform"
)

func (h *Handler) SetWebRTCManager(mgr *webrtc.Manager) {
	h.webrtcMgr = mgr
}

// SetFLVManager sets the FLV manager on the handler.
func (h *Handler) SetFLVManager(mgr *flv.Manager) {
	h.flvMgr = mgr
}

// SetWSManager sets the WebSocket stream manager on the handler.
func (h *Handler) SetWSManager(mgr *wsstream.Manager) {
	h.wsMgr = mgr
}

// ArmFirstBootSetup generates and stores the one-time setup code and returns
// it for the caller to print to the terminal/log (#879).
func (h *Handler) ArmFirstBootSetup() (string, error) {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	h.setupCode = hex.EncodeToString(buf)
	return h.setupCode, nil
}

// SetHealthManager sets the health manager on the handler.
func (h *Handler) SetHealthManager(mgr HealthManager) {
	h.healthMgr = mgr
}

// SetStabilityProvider sets the stability data provider on the handler.
func (h *Handler) SetStabilityProvider(p StabilityProvider) {
	h.stabilityProvider = p
}

// SetDownloader sets the FFmpeg downloader on the handler.
func (h *Handler) SetDownloader(d TranscodeDownloader) {
	h.downloader = d
}

// SetSnapshotCapturer wires the FFmpeg-gated snapshot capturer used by the
// latest-frame endpoint for H.264/H.265 cameras (#657). Without it the
// endpoint keeps its JPEG-recorder-only behavior.
func (h *Handler) SetSnapshotCapturer(c SnapshotCapturer) {
	h.snapStore.SetCapturer(c)
}

// HasSnapshotCapturer reports whether the snapshot capturer is wired —
// observable wiring guard for the internal/app regression tests.
func (h *Handler) HasSnapshotCapturer() bool {
	return h.snapStore.HasCapturer()
}

// SetEventBus sets the event bus on the handler.
func (h *Handler) SetEventBus(bus *event.EventBus) {
	h.eventBus = bus
}

// SetTimelapseMergeMgr sets the timelapse rolling merge manager on the handler.
func (h *Handler) SetTimelapseMergeMgr(mgr *timelapse.RollingMergeManager) {
	h.timelapseMergeMgr = mgr
}

// SetRollingMergeMgr sets the recording rolling merge coordinator on the handler.
func (h *Handler) SetRollingMergeMgr(mgr *merge.RollingMergeCoordinator) {
	h.rollingMergeMgr = mgr
}

// SetVisionCoordinator sets the Vision push coordinator on the handler.
func (h *Handler) SetVisionCoordinator(mgr *vision.Coordinator) {
	h.visionCoordinator = mgr
}

// SetWHIPServer wires the WHIP push-in ingest server. When set, the anonymous
// route group mounts /whip/{streamKey} and capabilities reports it (#369).
func (h *Handler) SetWHIPServer(s *whip.Server) {
	h.whipServer = s
}

// SetAPIKeyStore wires the live API key store. The generate/revoke handlers
// keep it in sync with the config so key changes apply on the next request
// without a service restart (#335); last-used timestamps surface in the key
// list API.
func (h *Handler) SetAPIKeyStore(s *middleware.APIKeyStore) {
	h.apiKeyStore = s
}

// SetAIHandler sets the AI handler on the Handler.
func (h *Handler) SetAIHandler(ah *AIHandler) {
	h.aiHandler = ah
}

// SetTimelapseSourceDeleter wires the deleter used by the opt-in
// delete_recordings_after_merge behavior in manual merges. Wired
// post-construction because the cleanup manager is built after the
// handler in app assembly.
func (h *Handler) SetTimelapseSourceDeleter(d timelapse.SourceRecordingDeleter) {
	h.tlTrigger.SetSourceRecordingDeleter(d)
}

// HasTimelapseSourceDeleter reports whether the timelapse source deleter is
// wired. Exposed for wiring regression tests.
func (h *Handler) HasTimelapseSourceDeleter() bool {
	return h.tlTrigger.HasSourceRecordingDeleter()
}

// SetRelayManager wires the relay manager for the relay-presets endpoints.
func (h *Handler) SetRelayManager(mgr *relay.Manager) {
	h.relayMgr = mgr
}

// --- Per-camera streaming protocols endpoint ---

// SetOnboardingService wires the zero-touch camera onboarding service.
func (h *Handler) SetOnboardingService(svc OnboardingService) {
	h.onboarding = svc
}

func (h *Handler) SetGB28181Cascade(s GB28181CascadeStatus) {
	h.gbMu.Lock()
	h.gb28181Cascade = s
	h.gbMu.Unlock()
}

func (h *Handler) SetGB28181Timezone(loc *time.Location) {
	h.gb28181Records.SetTimezone(loc)
}

func (h *Handler) SetGB28181Inviter(s GB28181InviteSender) {
	h.gbMu.Lock()
	h.gb28181Inviter = s
	h.gbMu.Unlock()
}

func (h *Handler) SetGB28181Sessions(fn func() ([]GB28181SessionStatus, int64)) {
	h.gbMu.Lock()
	h.gb28181Sessions = fn
	h.gbMu.Unlock()
}

func (h *Handler) SetGB28181ByeSender(s GB28181ByeSender) {
	h.gbMu.Lock()
	h.gb28181Bye = s
	h.gbMu.Unlock()
}

func (h *Handler) SetGB28181DeviceMedia(s GB28181DeviceMedia) {
	h.gbMu.Lock()
	h.gb28181Media = s
	h.gbMu.Unlock()
	h.gb28181Records.SetMedia(s)
}

func (h *Handler) SetGB28181Commander(c GBCommander) {
	h.gbMu.Lock()
	h.gb28181Commander = c
	h.gbMu.Unlock()
}

func (h *Handler) SetGB28181SnapshotManager(m *gb28181.SnapshotSessionManager) {
	h.gbMu.Lock()
	h.gb28181SnapMgr = m
	h.gbMu.Unlock()
}

// GB28181Runtime bundles the live GB28181 platform pointers swapped as a
// coherent snapshot when GB28181 settings hot-rebuild. Passing a zero value
// clears the runtime (disabled state).
type GB28181Runtime struct {
	DeviceMgr  *platform.DeviceManager
	SessionMgr *platform.SessionManager
	SnapMgr    *gb28181.SnapshotSessionManager
	PTZ        *platform.PTZController
	Catalog    *platform.CatalogController
	Inviter    GB28181InviteSender
	Bye        GB28181ByeSender
	Commander  GBCommander
	Media      GB28181DeviceMedia
	Sessions   func() ([]GB28181SessionStatus, int64)
}

// SetGB28181Runtime atomically swaps the live GB28181 platform components.
func (h *Handler) SetGB28181Runtime(rt GB28181Runtime) {
	h.gbMu.Lock()
	h.gb28181DeviceMgr = rt.DeviceMgr
	h.gb28181SessionMgr = rt.SessionMgr
	h.gb28181SnapMgr = rt.SnapMgr
	h.gb28181PTZ = rt.PTZ
	h.gb28181Catalog = rt.Catalog
	h.gb28181Inviter = rt.Inviter
	h.gb28181Bye = rt.Bye
	h.gb28181Commander = rt.Commander
	h.gb28181Media = rt.Media
	h.gb28181Sessions = rt.Sessions
	h.gbMu.Unlock()
	if h.gb28181Records != nil {
		h.gb28181Records.SetDeviceManager(rt.DeviceMgr)
		h.gb28181Records.SetMedia(rt.Media)
	}
}
