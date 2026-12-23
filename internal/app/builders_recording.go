package app

// builders_recording.go — buildAppDeps phase 2: merge coordinators, transcode
// manager, timezone, timelapse rolling merge, camera manager, vision push,
// health manager and the periodic-merge scheduler.

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"sort"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/credprobe"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/health"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timelapse"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timesync"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/vision"
)

// buildRecordingDeps mutates deps with the recording/merge domain. No failure
// path: every optional manager here degrades to nil or a WARN.
func buildRecordingDeps(deps *appDeps) {
	cfg, configPath := deps.cfg, deps.configPath
	db := deps.db
	store := deps.store
	m := deps.metrics

	// Step 5: Merge manager (created before camera manager so ArchiveCamera can use it)
	deps.mergeMgr = merge.NewMergeManager(
		db, store,
		func() config.MergeConfig { return cfg.Merge },
		func(cameraID string) *config.MergeConfig {
			for _, c := range cfg.Cameras {
				if c.ID == cameraID {
					return c.Merge
				}
			}
			return nil
		},
		func(cameraID string) *config.AdaptiveRecordingConfig {
			for _, c := range cfg.Cameras {
				if c.ID == cameraID {
					return c.Adaptive
				}
			}
			return nil
		},
		func() []config.CameraConfig { return cfg.Cameras },
		m,
	)

	// Step 5.1: Rolling merge coordinator (quasi-real-time, event-driven).
	// Subscribes to SegmentCompleted and merges segments into per-camera window
	// buckets within seconds. Independent of the periodic MergeManager above.
	deps.recordRollingMergeMgr = merge.NewRollingMergeCoordinator(
		db, store,
		func() config.MergeConfig { return cfg.Merge },
		func(cameraID string) *config.MergeConfig {
			for _, c := range cfg.Cameras {
				if c.ID == cameraID {
					return c.Merge
				}
			}
			return nil
		},
		func(cameraID string) *config.AdaptiveRecordingConfig {
			for _, c := range cfg.Cameras {
				if c.ID == cameraID {
					return c.Adaptive
				}
			}
			return nil
		},
		func() []config.CameraConfig { return cfg.Cameras },
		m,
		deps.eventBus,
	)
	// #817 follow-up (M5 2026-09-16): the age rail must resolve transcode
	// enablement EXACTLY like the task creator (global + per-camera merge).
	// The constructor's per-camera-block-only lookup misclassified DB-managed
	// cameras (absent from the yaml snapshot, resolved against the global
	// switch) and silently disabled the rail while their tasks kept flowing.
	deps.recordRollingMergeMgr.SetCameraTranscodeEnabled(func(cameraID string) bool {
		return cfg.ResolveTranscodingConfig(cameraID).Enabled
	})

	// Step 5.5: Transcode manager (after merge, before camera)
	buildTranscodeMgr := func() (*transcoding.TranscodeManager, error) {
		return transcoding.NewTranscodeManager(db, transcoding.ManagerConfig{
			Transcoding:     cfg.Transcoding,
			DataDir:         cfg.Storage.RootDir,
			FFmpegPath:      cfg.Transcoding.FFmpegPath,
			MaxWorkers:      cfg.Transcoding.MaxWorkers,
			ReplaceOriginal: true,
			EventBus:        deps.eventBus,
			Config:          cfg,
		}, m)
	}
	var transcodeMgr *transcoding.TranscodeManager
	if cfg.Transcoding.Enabled {
		// Leave FFmpegPath empty to let probe auto-detect via exec.LookPath
		// Only override when user explicitly configured a custom path
		mgr, err := buildTranscodeMgr()
		if err != nil {
			slog.Warn("Transcoding disabled — FFmpeg is an OPTIONAL dependency; all other features (recording, playback, live streaming, relay, timelapse, merge) work without it. To enable transcoding, install ffmpeg/ffprobe or use the in-app downloader.",
				"error", err)
			transcoding.SetDisabledReason(err.Error())
		} else {
			transcodeMgr = mgr
			slog.Info("Transcoding enabled", "workers", cfg.Transcoding.MaxWorkers)
		}
	}
	deps.transcodeMgr = transcodeMgr
	// Hot-reload hook for PUT /api/settings/transcoding: start the manager
	// on first enable, update worker limits when running, stop cleanly when
	// disabled — no restart required.
	deps.onTranscodingChanged = func() error {
		deps.transcodeMu.Lock()
		defer deps.transcodeMu.Unlock()

		if !cfg.Transcoding.Enabled {
			if deps.transcodeMgr != nil {
				if deps.camMgr != nil {
					deps.camMgr.SetTranscodeManager(nil)
				}
				if deps.handler != nil {
					deps.handler.SetTranscodeManager(nil)
				}
				if deps.transcodeCancel != nil {
					deps.transcodeCancel()
					deps.transcodeCancel = nil
				}
				deps.transcodeMgr.Stop()
				deps.transcodeMgr = nil
				slog.Info("Transcoding stopped (hot)")
			}
			return nil
		}

		if deps.transcodeMgr != nil {
			jt, _ := time.ParseDuration(cfg.Transcoding.JobTimeout)
			deps.transcodeMgr.ApplyRuntimeConfig(cfg.Transcoding.MaxWorkers, jt)
			return nil
		}

		mgr, err := buildTranscodeMgr()
		if err != nil {
			transcoding.SetDisabledReason(err.Error())
			return err
		}
		transcoding.SetDisabledReason("")
		ctx, cancel := context.WithCancel(context.Background())
		deps.transcodeMgr = mgr
		deps.transcodeCancel = cancel
		if deps.camMgr != nil {
			deps.camMgr.SetTranscodeManager(mgr)
		}
		if deps.handler != nil {
			deps.handler.SetTranscodeManager(mgr)
			deps.handler.SetDownloader(mgr.Downloader())
		}
		go mgr.Run(ctx)
		slog.Info("Transcoding started (hot)", "workers", cfg.Transcoding.MaxWorkers)
		return nil
	}

	// Step 5.6: Vision push coordinator — moved below the camera manager
	// construction (the sub-layer analysis tier needs it as its source
	// provider, #514).

	// Load display timezone for merge window alignment and camera scheduling.
	// (Process-local time itself was already pinned to the configured zone in
	// main.go, pre-goroutine, so disk naming follows it too.)
	appLoc := time.Local // Default: use server's local timezone
	if cfg.Timezone != "" && cfg.Timezone != "Local" {
		if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
			appLoc = loc
			slog.Info("using configured timezone", "timezone", cfg.Timezone)
		} else {
			slog.Warn("invalid timezone, falling back to server local time", "timezone", cfg.Timezone, "error", err)
			appLoc = time.Local
		}
	} else if cfg.Timezone == "Local" {
		slog.Info("using server local timezone")
	}
	deps.appLoc = appLoc

	// Step 5.6: Timelapse rolling merge manager (shared between camera manager and API)
	mergeMerger := timelapse.NewAutoDetectMerger()
	deps.rollingMergeMgr = timelapse.NewRollingMergeManager(mergeMerger, db, 10, false)

	camMgr := camera.NewCameraManager(cfg, store, db, configPath, m, deps.mergeMgr, transcodeMgr, deps.rollingMergeMgr, appLoc, deps.eventBus)
	deps.camMgr = camMgr

	// Camera time-sync (#time-sync): shared service for the auto loop, the
	// manual API operations and the cached clock statuses. The SNTP-enabled
	// probe closes over the server below (nil-safe when disabled).
	// The SNTP server itself is owned by runtimeServices (hot-toggleable);
	// time-sync only needs a live "is it bound?" probe for its status payload.
	deps.timeSyncSvc = timesync.New(cfg.TimeSync, camMgr, deps.eventBus, func() bool {
		return deps.runtime != nil && deps.runtime.SNTPRunning()
	})
	// Default-credential probe (#credprobe): config-file-only feature; acts
	// at autodiscover-enroll time.
	deps.credProbeSvc = credprobe.New(cfg.CredentialProbe, deps.db, camMgr)

	// Step 5.6b: Vision push coordinator (NVR → MiBeeVision active push).
	// Subscribes to segment.completed; pushes segment info to Vision when healthy.
	// Only active when [vision].enabled = true AND Vision sends heartbeats.
	// Constructed AFTER the camera manager — the sub-layer analysis tier
	// (#514) acquires its on-demand sub-stream sources through it.
	// Constructed unconditionally: the coordinator reads cfg.Vision live per
	// segment push and self-noops when disabled, so enabling Vision in
	// settings takes effect without a restart (hot-reload audit 2026-12-07).
	deps.visionMgr = vision.NewCoordinator(
		func() config.VisionConfig { return cfg.Vision },
		func() string { return cfg.Storage.RootDir },
		deps.eventBus,
		db,
		camMgr,
	)
	// 多实例路由:相机的 vision_targets(空 = 全部启用实例)。
	deps.visionMgr.SetCameraTargets(func(cameraID string) []string {
		if cam := camMgr.GetCameraConfig(cameraID); cam != nil {
			return cam.VisionTargets
		}
		return nil
	})
	if cfg.Vision.Enabled {
		slog.Info("Vision push integration enabled",
			"url", cfg.Vision.URL,
			"instances", len(cfg.Vision.EffectiveInstances()),
			"push_mode", cfg.Vision.PushMode,
			"sub_layer_cameras", len(cfg.Vision.SubLayerCameras))
	}

	// Step 6.5: Health manager (after camera manager, before streaming)
	healthMgr := health.NewManager(cfg.Health, db)
	if healthMgr != nil {
		camMgr.SetHealthManager(healthMgr)
		// Inject metrics into the stream stats collector so that
		// nvr_stream_fps / nvr_stream_bitrate_kbps / nvr_stream_idr_interval_seconds
		// gauges are actually written.
		healthMgr.SetMetrics(m)
	}
	// Wire auto-remediation into health manager
	if healthMgr != nil && camMgr != nil {
		healthMgr.SetRestarter(camMgr.RestartRecorder)
		healthMgr.SetCameraEnabledFn(func(cameraID string) bool {
			return camMgr.GetCameraConfig(cameraID) != nil
		})
		// Wire IP self-healing: when a camera is blacklisted after persistent
		// reconnection failure, attempt to relocate it by its ONVIF serial number
		// (cameras that roam across per-subnet-DHCP APs get new IPs). The manager
		// decides per-camera whether rediscovery applies (ONVIF + has stable_id).
		if cfg.Health.Rediscovery.RediscoveryEnabled() {
			healthMgr.SetRediscoverer(func(ctx context.Context, cameraID string) (bool, error) {
				return camMgr.RediscoverAndReconnect(ctx, cameraID)
			})
		}
	}
	deps.healthMgr = healthMgr

	periodicMergeDir := filepath.Join(cfg.Storage.RootDir, "periodic-merge")
	mergeScheduler := timelapse.NewMergeScheduler(appLoc)
	deps.mergeScheduler = mergeScheduler

	// mergeDuration resolves a camera's periodic-merge window (invalid → 24h,
	// matching the startup log).
	mergeDuration := func(tl config.CameraTimelapseConfig) time.Duration {
		if tl.MergeDuration == "" {
			return 24 * time.Hour
		}
		dur, err := config.ParseMergeDuration(tl.MergeDuration)
		if err != nil {
			slog.Warn(
				"merge scheduler: invalid merge duration, defaulting to 24h",
				"merge_duration", tl.MergeDuration,
				"error", err,
			)
			return 24 * time.Hour
		}
		return dur
	}

	// newPeriodicMergeManager builds a manager from a camera's CURRENT
	// timelapse config. Constructor options (interval/fps/retention) are baked
	// in, so an edited config needs a fresh manager (see runScheduledMerge).
	// The timezone comes from the scheduler's live location, not the boot one.
	newPeriodicMergeManager := func(cam config.CameraConfig) *timelapse.PeriodicMergeManager {
		tl := cam.Timelapse
		// Use per-camera MergeOutputFPS (default 30 via ApplyDefaults), fallback to 10.
		fps := 10
		if tl.MergeOutputFPS > 0 {
			fps = tl.MergeOutputFPS
		}
		// Frame-sampling interval for recording→timelapse extraction
		// (timelapse.interval, default 30s via ApplyDefaults). This is the
		// timelapse compression knob, independent of the output fps above.
		extractInterval := 30 * time.Second
		if d, err := time.ParseDuration(tl.Interval); err == nil && d > 0 {
			extractInterval = d
		}
		return timelapse.NewPeriodicMergeManager(
			db, db, timelapse.NewGoMerger(), fps, periodicMergeDir, mergeDuration(*tl), mergeScheduler.Loc(),
			timelapse.WithRecordingEnabledProvider(func(cameraID string) bool {
				cam := camMgr.GetCameraConfig(cameraID)
				if cam == nil {
					return true
				}
				return cfg.RecordingGate(cam.RecordingEnabled)
			}),
			// Persist periodic-merge outputs to the timelapse_merges table so
			// the frontend can discover / play / delete long-window videos.
			timelapse.WithMergeStore(db),
			// Preserve the user-facing label so DB rows record "natural-day"
			// rather than "24h0m0s".
			timelapse.WithDurationLabel(tl.MergeDuration),
			// Prune per-segment rolling-merge .mp4 outputs after the periodic
			// merge folds them in, unless the camera opts to retain them.
			timelapse.WithRetainIntermediateMP4(tl.RetainIntermediateMP4Value()),
			timelapse.WithIntermediateMP4Pruner(db),
			timelapse.WithExtractionInterval(extractInterval),
			timelapse.WithDeleteRecordingsAfterMerge(tl.DeleteRecordingsAfterMerge),
			// Temp-dir sweep grace (storage.periodic_temp_grace_s, #797
			// review): one global value for every manager — the temp base
			// is shared, per-camera granularity would let the strictest
			// camera silently win.
			timelapse.WithTempDirGrace(time.Duration(cfg.Storage.PeriodicTempGraceS)*time.Second),
		)
	}

	// Pre-create per-camera merge managers and register them in the scheduler.
	periodicMergeManagers := make(map[string]*timelapse.PeriodicMergeManager)
	// bootTimelapseCfg is a write-once snapshot used by runScheduledMerge to
	// detect a config edited at runtime. The map is never written after boot,
	// so the run goroutine can read it without locking.
	bootTimelapseCfg := make(map[string]config.CameraTimelapseConfig)
	// Catch-up specs mirror the scheduler registrations (same duration + the
	// duration_label the manager stamps its timelapse_merges rows with) so the
	// startup pass can tell missed windows from completed ones.
	var catchUpSpecs []timelapse.CatchUpCamera
	for _, cam := range cfg.Cameras {
		if cam.Timelapse != nil {
			dur := mergeDuration(*cam.Timelapse)
			periodicMergeManagers[cam.ID] = newPeriodicMergeManager(cam)
			bootTimelapseCfg[cam.ID] = *cam.Timelapse
			mergeScheduler.AddOrUpdate(cam.ID, dur)
			catchUpSpecs = append(catchUpSpecs, timelapse.CatchUpCamera{
				CameraID:      cam.ID,
				Duration:      dur,
				DurationLabel: cam.Timelapse.MergeDuration,
			})
			slog.Info(
				"merge scheduler: configured camera",
				"camera_id", cam.ID,
				"duration", dur.String(),
			)
		}
	}
	deps.periodicMergeManagers = periodicMergeManagers
	// Deterministic order (map iteration is randomized) so the catch-up pass
	// walks cameras in a stable sequence.
	sort.Slice(catchUpSpecs, func(i, j int) bool { return catchUpSpecs[i].CameraID < catchUpSpecs[j].CameraID })
	deps.mergeCatchUpSpecs = catchUpSpecs
	runScheduledMerge := func(ctx context.Context, cameraID string, refTime time.Time) error {
		cam := camMgr.GetCameraConfig(cameraID)
		if cam == nil || cam.Timelapse == nil {
			return fmt.Errorf("merge scheduler: no timelapse config for camera %s", cameraID)
		}
		manager := periodicMergeManagers[cameraID]
		if manager == nil || !reflect.DeepEqual(bootTimelapseCfg[cameraID], *cam.Timelapse) {
			// Enabled after boot or edited since: the boot manager's baked-in
			// options are stale. Build a throwaway manager from the live
			// config (the boot map stays read-only, so no locking).
			manager = newPeriodicMergeManager(*cam)
			if deps.timelapseSourceDeleter != nil {
				manager.SetSourceRecordingDeleter(deps.timelapseSourceDeleter)
			}
		}
		return manager.Run(ctx, cameraID, refTime)
	}
	mergeScheduler.SetRunFunc(runScheduledMerge)
	deps.mergeRunFunc = runScheduledMerge
}
