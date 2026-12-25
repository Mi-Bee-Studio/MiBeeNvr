package app

// builders_http.go — buildAppDeps phase 5: API handler wiring, stream
// registry, WebDAV/upload handlers, chi router and the HTTP server.
//
// flvMgr, gbLibEvents, tlSourceDeleter, snapCapturer and triggerDispatcher
// are constructed in earlier phases and consumed here without living in
// appDeps (see their construction comments for why).

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mickeyzzc/gb28181-go/platform"
	gbsip "github.com/mickeyzzc/gb28181-go/platform/sip"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/ai"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/audit"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/autodiscover"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/flv"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/gb28181"
	authmw "github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onboarding"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/resource"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/snapshot"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/upload"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webdav"
)

// buildHTTPDeps mutates deps with handler/router/httpServer.
func buildHTTPDeps(deps *appDeps, flvMgr *flv.Manager, gbLibEvents *gbsip.EventBus, tlSourceDeleter timelapseSourceDeleter, snapCapturer *snapshot.Capturer, triggerDispatcher triggerDispatcherFunc) error {
	cfg, configPath := deps.cfg, deps.configPath
	db := deps.db
	store := deps.store
	m := deps.metrics
	authMW := deps.authMW
	camMgr := deps.camMgr
	hlsMgr := deps.hlsMgr
	wsMgr := deps.wsMgr
	relayMgr := deps.relayMgr
	healthMgr := deps.healthMgr
	appLoc := deps.appLoc

	// ---- Build HTTP router ----
	cloudProxy := api.NewLocalXiaomiAuth(cfg)
	auditLog := audit.New(db, audit.DefaultRetention)
	api.SetAuditLogger(auditLog)
	// Resource budget snapshot (#1221/#1230): computed once from the live
	// probe plus env/config overrides and exposed read-only.
	api.SetResourceReport(func() resource.Report {
		return resource.BuildReport(resource.ReadProbe(), os.Getenv(resource.EnvTier), cfg.Resources.Tier)
	})
	handler := api.NewHandler(db, store, authMW, cfg, camMgr, hlsMgr, configPath, deps.mergeMgr, cloudProxy, deps.mergeScheduler, deps.gb28181DevMgr, deps.gb28181SessionMgr, deps.timeSyncSvc)
	// Hot timezone swap (#timelapse-tz): a settings PUT re-points every
	// schedule/merge component at the new location — no restart needed. The
	// periodicMergeManagers map is write-once at startup, so reading it here
	// is race-free. GB28181 components keep their startup timezone (out of
	// scope for this hook).
	if deps.onNotificationsChanged != nil {
		handler.SetOnNotificationsChanged(deps.onNotificationsChanged)
	}
	if deps.onDLNAChanged != nil {
		handler.SetOnDLNAChanged(deps.onDLNAChanged)
	}
	if deps.onDoorbellChanged != nil {
		handler.SetOnDoorbellChanged(deps.onDoorbellChanged)
	}
	if deps.onRTMPChanged != nil {
		handler.SetOnRTMPChanged(deps.onRTMPChanged)
	}
	if deps.onSRTChanged != nil {
		handler.SetOnSRTChanged(deps.onSRTChanged)
	}
	if deps.onRTSPOutputChanged != nil {
		handler.SetOnRTSPOutputChanged(deps.onRTSPOutputChanged)
	}
	if deps.onTranscodingChanged != nil {
		handler.SetOnTranscodingChanged(deps.onTranscodingChanged)
	}
	if deps.onRemoteOffloadChanged != nil {
		handler.SetOnRemoteOffloadChanged(deps.onRemoteOffloadChanged)
	}
	// Auto-discover is ALWAYS constructed (default OFF) so the settings PUT can
	// start/stop it live. It is registered as a service later in registerServices;
	// the hook must be set on the handler BEFORE the router is built (systemapi
	// snapshots the Deps at route registration).
	adSvc := autodiscover.New(&cfg.AutoDiscover, camMgr, deps.db, deps.eventBus)
	if deps.credProbeSvc != nil {
		adSvc.SetCredentialProber(deps.credProbeSvc)
	}
	deps.autoDiscoverSvc = adSvc
	deps.onAutoDiscoverChanged = func() error { return adSvc.Reconfigure() }
	handler.SetOnAutoDiscoverChanged(deps.onAutoDiscoverChanged)
	handler.SetOnTimezoneChanged(func(loc *time.Location) {
		if deps.mergeScheduler != nil {
			deps.mergeScheduler.SetLocation(loc)
		}
		for _, mgr := range deps.periodicMergeManagers {
			if mgr != nil {
				mgr.SetLocation(loc)
			}
		}
		if camMgr != nil {
			camMgr.SetTimezone(loc)
		}
		deps.gbMu.Lock()
		deps.appLoc = loc
		gbSrv := deps.gb28181Server
		gbCascade := deps.gb28181Cascade
		deps.gbMu.Unlock()
		handler.SetGB28181Timezone(loc)
		if gbSrv != nil {
			gbSrv.SetGBTimezone(loc)
		}
		if gbCascade != nil {
			gbCascade.SetGBTimezone(loc)
		}
	})
	// Share clips (#1218): files live next to the database, 24h TTL.
	clipDataDir := filepath.Dir(cfg.Storage.DBPath)
	if cfg.Storage.DBPath == "" {
		clipDataDir = filepath.Dir(configPath)
	}
	clipSvc := api.NewClipService(db, clipDataDir, 24*time.Hour)
	handler.SetClipService(clipSvc)
	if deps.backupScheduler != nil {
		handler.SetBackupScheduler(deps.backupScheduler)
	}
	go func() {
		for {
			time.Sleep(time.Hour)
			clipSvc.Cleanup(context.Background(), time.Now())
		}
	}()

	// First-boot setup code (#879): printed to the terminal/log so the person
	// at the machine claims the admin account before any LAN peer can. Loopback
	// (desktop) setup is exempt from providing it.
	if strings.TrimSpace(cfg.Auth.PasswordHash) == "" && strings.TrimSpace(cfg.Auth.Password) == "" {
		if code, err := handler.ArmFirstBootSetup(); err == nil {
			slog.Warn("首次设置校验码(完成管理员设置时填入)/ first-boot setup code: " + code)
			// Headless deployments (Docker on a NAS) have no reachable terminal,
			// and wrapper-script logs never carry the app's own stdout (#1032) —
			// also drop the code next to the config file (the mounted data
			// volume). Best-effort: stdout still carries it.
			if ferr := api.WriteFirstBootSetupCodeFile(configPath, code); ferr != nil {
				slog.Warn("failed to write setup-code.txt", "error", ferr)
			}
		} else {
			slog.Error("failed to arm first-boot setup code", "error", err)
		}
	} else {
		// Credentials exist — remove a stale code file (downgrade or a restored
		// data dir): the code would be dead while the file reads live.
		api.RemoveFirstBootSetupCodeFile(configPath)
	}
	handler.SetStorageMigrator(deps.migrationMgr)
	// 授权（P2P 门控同源实例；GET/PUT /api/license）。
	handler.SetLicenseManager(deps.licenseMgr)

	// Playback reads join the shared budget as the "playback" tenant when
	// opted in (#886 gray-release); nil keeps plain ServeFile semantics.
	if deps.ioBudget != nil && cfg.IO.PlaybackReadsBudgeted {
		handler.SetPlaybackBudget(deps.ioBudget)
	}

	// Live API key store: seeded from config, updated in place by the
	// generate/revoke handlers so key changes apply without restart (#335).
	apiKeyStore := authmw.NewAPIKeyStore()
	apiKeyStore.SetKeys(validAPIKeysFromConfig(cfg))
	handler.SetAPIKeyStore(apiKeyStore)

	if deps.whipServer != nil {
		handler.SetWHIPServer(deps.whipServer)
	}
	// Wire streaming managers
	handler.SetWebRTCManager(deps.webrtcMgr)
	handler.SetFLVManager(flvMgr)
	handler.SetWSManager(wsMgr)
	handler.SetHealthManager(healthMgr)
	handler.SetStabilityProvider(healthMgr)
	handler.SetEventBus(deps.eventBus)
	// Outbound alert dispatcher (notifications): nil when disabled — the
	// endpoints then report disabled instead of 404-ing. Guard the call:
	// deps.notifySvc is a *notify.Service, and passing a nil pointer would
	// store a non-nil interface (typed nil) — the handler's nil check would
	// miss it and panic on Stats() (seen live: /api/notifications/status
	// returned 500 on a notifications-disabled deployment).
	if deps.notifySvc != nil {
		handler.SetNotifyService(deps.notifySvc)
	}
	// FFmpeg-gated snapshot capturer for the latest-frame endpoint (#657).
	handler.SetSnapshotCapturer(snapCapturer)
	// Shared trigger dispatcher (MQTT + webhook, #709).
	handler.SetTriggerDispatcher(triggerDispatcher)
	// Camera-side ONVIF MotionAlarm events ride the same action surface
	// (#711) — record triggers behave identically to MQTT/webhook.
	deps.camMgr.SetMotionActionHandler(triggerDispatcher)
	api.SetAPIMetrics(m)
	if deps.rollingMergeMgr != nil {
		handler.SetTimelapseMergeMgr(deps.rollingMergeMgr)
	}
	handler.SetRollingMergeMgr(deps.recordRollingMergeMgr)
	// Remote offload playback proxy (issue #874 batch 2): remote-only
	// (evicted) archive playback rides the coalescing range proxy.
	if deps.offloadProxy != nil {
		handler.SetOffloadPlayback(deps.offloadProxy)
	}
	if deps.visionMgr != nil {
		handler.SetVisionCoordinator(deps.visionMgr)
	}
	// Wire AI handler (config + zones only, no backend inference)
	aiMgr := ai.NewManager(aiConfigFromConfig(cfg.AI), deps.eventBus)
	ah := api.NewAIHandler(aiMgr, cfg, configPath)
	handler.SetAIHandler(ah)
	// Manual merges (POST /api/timelapse/{id}/merge, batch-merge) get the same
	// opt-in delete_recordings_after_merge mechanism as the scheduled path.
	handler.SetTimelapseSourceDeleter(tlSourceDeleter)
	handler.SetRelayManager(relayMgr)
	// Wire GB28181 runtime (shared between boot and settings PUT hot-rebuild).
	wireGB28181Runtime := func(devMgr *platform.DeviceManager, sessMgr *platform.SessionManager, srv *gbsip.Server, uplinks *gb28181.TalkUplinkRegistry, evBus *gbsip.EventBus, loc *time.Location) (*platform.PTZController, *gb28181.SnapshotSessionManager) {
		ptz := platform.NewPTZController(devMgr, srv)
		snapMgr := gb28181.NewSnapshotSessionManager(
			&snapshot.Persistor{Root: store.RootDir()},
			30*time.Second,
			gb28181.WithSnapshotPublisher(func(topic string, data any) {
				deps.eventBus.Publish(context.Background(), topic, data)
			}),
		)
		snapMgr.Start()
		// #708 loop closure: the device's UploadSnapShotFinished notify
		// (gb28181-go PR #54) closes snapshot sessions on completion instead
		// of timing out after the 30s TTL.
		snapMgr.SubscribeFinished(evBus)
		catalog := platform.NewCatalogController(devMgr, srv)
		media := gb28181.ServerAdapter{Server: srv, Uplinks: uplinks}
		var sessionsFn func() ([]api.GB28181SessionStatus, int64)
		if sessMgr != nil {
			sm := sessMgr
			sessionsFn = func() ([]api.GB28181SessionStatus, int64) {
				sts := sm.Statuses()
				out := make([]api.GB28181SessionStatus, 0, len(sts))
				for _, st := range sts {
					out = append(out, api.GB28181SessionStatus{
						ChannelID:       st.ChannelID,
						Classification:  st.Classification,
						PacketsReceived: st.PacketsReceived,
						AUEmitted:       st.AUEmitted,
						AudioFrames:     st.AudioFrames,
						Stalled:         st.Stalled,
					})
				}
				return out, sm.StallRecycles()
			}
		}
		handler.SetGB28181Runtime(api.GB28181Runtime{
			DeviceMgr:  devMgr,
			SessionMgr: sessMgr,
			SnapMgr:    snapMgr,
			PTZ:        ptz,
			Catalog:    catalog,
			Inviter:    srv,
			Bye:        srv,
			Commander:  ptz,
			Media:      media,
			Sessions:   sessionsFn,
		})
		handler.SetGB28181Timezone(loc)
		// Auto-create cameras when GB28181 devices register, matching ONVIF auto-add.
		srv.SetCameraEnroller(camMgr)
		// Dual-spectrum auto-labeling (PhotoelectricImagingType=2, GB/T 28181-2022).
		camMgr.SetGB28181ChannelImagingProbe(camera.NewGBChannelImagingProbe(devMgr))
		// Auto-INVITE when GB28181 recorders start (pull media on camera creation).
		camMgr.SetGB28181Inviter(srv)
		camMgr.SetGB28181SessionEnder(srv)
		// GB sub-channel pull sessions (#560).
		if subs := camMgr.SubStreams(); subs != nil {
			subs.SetGBPuller(srv)
		}
		srv.SetGBTimezone(loc)
		// Emission watchdog (gb28181-go #144).
		armGB28181StallWatchdog(deps)
		return ptz, snapMgr
	}

	// Wire GB28181 PTZ controller (sends DeviceControl via the SIP server) when
	// the GB28181 platform server is enabled.
	if deps.gb28181Server != nil {
		ptz, snapMgr := wireGB28181Runtime(deps.gb28181DevMgr, deps.gb28181SessionMgr, deps.gb28181Server, deps.talkUplinks, gbLibEvents, appLoc)
		deps.gbPTZ = ptz
		deps.gbSnapMgr = snapMgr
	}

	// Hot-rebuild hook for PUT /api/settings gb28181: validates and builds the
	// new SIP stack before tearing down the active one, stops old dialogs cleanly
	// (BYE → Stop → StopAll), re-wires all consumers, and starts on a hook-owned
	// context. Non-GB cameras keep recording uninterrupted.
	deps.onGB28181Changed = func() error {
		deps.gbMu.Lock()
		defer deps.gbMu.Unlock()

		var (
			newDevMgr  *platform.DeviceManager
			newSessMgr *platform.SessionManager
			newSrv     *gbsip.Server
			newUplinks *gb28181.TalkUplinkRegistry
			newEvBus   *gbsip.EventBus
			err        error
		)
		if cfg.GB28181.Enabled {
			newDevMgr, newSessMgr, newSrv, newUplinks, newEvBus, err = buildGB28181Stack(deps)
			if err != nil {
				return err
			}
		}

		// Tear down the running GB28181 stack (releases SIP port + RTP pool
		// before starting the rebuilt instance on the same or new address).
		stopGB28181Locked(deps)

		if !cfg.GB28181.Enabled {
			handler.SetGB28181Runtime(api.GB28181Runtime{})
			camMgr.SetGB28181ChannelImagingProbe(nil)
			camMgr.SetGB28181Inviter(nil)
			camMgr.SetGB28181SessionEnder(nil)
			if subs := camMgr.SubStreams(); subs != nil {
				subs.SetGBPuller(nil)
			}
			slog.Info("GB28181 SIP server disabled (hot)")
			return nil
		}

		deps.gb28181DevMgr = newDevMgr
		deps.gb28181SessionMgr = newSessMgr
		deps.gb28181Server = newSrv
		deps.talkUplinks = newUplinks
		ptz, snapMgr := wireGB28181Runtime(newDevMgr, newSessMgr, newSrv, newUplinks, newEvBus, deps.appLoc)
		deps.gbPTZ = ptz
		deps.gbSnapMgr = snapMgr

		ctx, cancel := context.WithCancel(context.Background())
		deps.gbCancel = cancel
		if err := newSrv.Start(ctx); err != nil {
			stopGB28181Locked(deps)
			handler.SetGB28181Runtime(api.GB28181Runtime{})
			camMgr.SetGB28181ChannelImagingProbe(nil)
			camMgr.SetGB28181Inviter(nil)
			camMgr.SetGB28181SessionEnder(nil)
			if subs := camMgr.SubStreams(); subs != nil {
				subs.SetGBPuller(nil)
			}
			return err
		}
		slog.Info("GB28181 SIP server rebuilt (hot)", "sip_listen", cfg.GB28181.SIPListen)
		return nil
	}
	handler.SetOnGB28181Changed(deps.onGB28181Changed)
	// SIP doorbell API seam (#971): calls list / answer / reject / talk WS.
	if deps.doorbellServer != nil {
		handler.SetDoorbellService(api.NewDoorbellAdapter(deps.doorbellServer, store))
	}
	// Zero-touch camera onboarding (#1120): default off; when enabled the
	// manager gets registered as a service (periodic sweep lifecycle) below
	// in registerServices — here we only hand it to the API layer.
	if cfg.CameraOnboarding.Enabled {
		onb := onboarding.NewManager(func() *config.Config { return cfg }, camMgr)
		handler.SetOnboardingService(onb)
		deps.onboarding = onb
	}
	// Wire the cascade client: registration status surfaced in Settings, and
	// upper-platform PTZ DeviceControl commands bridged to the local camera's
	// native PTZ (ONVIF ContinuousMove / Xiaomi motor / local GB channel).
	if deps.gb28181Cascade != nil {
		handler.SetGB28181Cascade(deps.gb28181Cascade)
		deps.gb28181Cascade.SetGBTimezone(appLoc)
		gbSend := func(channelID, direction string, speed byte) error {
			deps.gbMu.Lock()
			ptz := deps.gbPTZ
			deps.gbMu.Unlock()
			if ptz == nil {
				return fmt.Errorf("gb28181 PTZ controller not active")
			}
			return ptz.SendPTZ(channelID, direction, speed)
		}
		deps.gb28181Cascade.SetPTZForwarder(func(cameraID, direction string, speed byte) error {
			return camera.ForwardPTZ(context.Background(), camMgr, gbSend, cameraID, direction, speed)
		})
	}
	// Create and populate StreamRegistry for protocol discovery
	reg := api.NewStreamRegistry()
	reg.Register(&api.HLSStreamHandler{Mgr: hlsMgr})
	// LL-HLS is always available (low-latency fMP4 muxer always enabled).
	reg.Register(&api.LLHLSStreamHandler{
		HLSStreamHandler: api.HLSStreamHandler{Mgr: hlsMgr},
	})
	if deps.webrtcMgr != nil {
		reg.Register(&api.WebRTCStreamHandler{})
	}
	if flvMgr != nil {
		reg.Register(&api.FLVStreamHandler{Mgr: flvMgr})
	}
	// WebSocket stream handler is always available
	reg.Register(&api.WSStreamHandler{})
	// MJPEG stream handler for JPEG/MJPEG cameras (proxy on-demand)
	reg.Register(&api.MJPEGStreamHandler{})
	handler.SetStreamRegistry(reg)

	// Wire FFmpeg downloader for transcoding status/download APIs
	if deps.transcodeMgr != nil {
		handler.SetDownloader(deps.transcodeMgr.Downloader())
		handler.SetTranscodeManager(deps.transcodeMgr)
	} else {
		// Always provide a downloader so FFmpeg status APIs work even when transcoding is disabled
		transcoding.DownloadMirror = cfg.Transcoding.DownloadMirror
		handler.SetDownloader(transcoding.NewDownloader(cfg.Storage.RootDir, nil))
	}

	// WebDAV: always constructed and mounted — the enabled gate lives inside
	// the handler (SetEnabled, settings PUT hook) so toggling applies without
	// a restart. Disabled answers 404, matching an unmounted route.
	davSrv := webdav.NewServer(store, cfg.WebDAV.PathPrefix, authMW, db, cfg.WebDAV.ReadWrite)
	davSrv.SetEnabled(cfg.WebDAV.Enabled != nil && *cfg.WebDAV.Enabled)
	deps.webdavSrv = davSrv
	davHandler := davSrv.Handler()
	// Settings hot-reload hooks read these through systemapi's Deps snapshot,
	// which is taken when the router is built below (buildRouter) — wire them
	// BEFORE that or the PUT falls back to restart_required / a silent no-op.
	handler.SetCleanupManager(deps.cleanupMgr)
	handler.SetWebDAVServer(davSrv)

	// Upload handler
	uploadHandler := upload.NewHandler(store, db, 100<<20) // 100MB max

	// Register WebDAV methods with chi so it doesn't reject them as 405.
	chi.RegisterMethod("PROPFIND")
	chi.RegisterMethod("MKCOL")
	chi.RegisterMethod("LOCK")
	chi.RegisterMethod("UNLOCK")
	chi.RegisterMethod("COPY")
	chi.RegisterMethod("MOVE")

	// ---- Build HTTP router ----
	r, err := buildRouter(cfg, authMW, handler, m, davSrv, davHandler, uploadHandler, apiKeyStore)
	if err != nil {
		return err
	}
	deps.handler = handler
	deps.router = r

	deps.httpServer = &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally not set: SSE endpoints, large file
		// downloads (ServeFile), and video streaming need long-lived connections.
		// Setting it would kill legitimate long responses.
	}
	return nil
}

// validAPIKeysFromConfig extracts the non-revoked API keys (token → name)
// from the config, for seeding the live APIKeyStore.
func validAPIKeysFromConfig(cfg *config.Config) map[string]string {
	valid := make(map[string]string)
	for _, k := range cfg.APIKeys {
		if !k.Revoked && k.Key != "" {
			valid[k.Key] = k.Name
		}
	}
	return valid
}
