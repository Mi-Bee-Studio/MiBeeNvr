package camera

// This file holds the camera lifecycle entry points: Start (all cameras at
// startup), Stop (graceful shutdown), and the per-camera manual controls
// (StartCamera / StopCamera / RestartRecorder) plus the protocol-disable path.
// All of these serialize per-camera via withCameraLifecycle (registry.go) and
// perform slow I/O (rec.Start/Stop, ONVIF handshakes) OUTSIDE any registry
// lock; the snapshot is mutated only through the short apply() swap.
//
// Extracted from manager.go (#225). The struct definition, constructor, and
// type declarations remain in manager.go.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/recorder"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
)

// startupBringupConcurrency bounds how many cameras dial out simultaneously
// during boot (#48). Serial bring-up spent 80-90s on a 21-camera fleet —
// each recorder Start does blocking network I/O (RTSP/ONVIF/HTTP dial,
// multi-second timeouts for unreachable cameras) — stretching every restart's
// recording gap. Four wide keeps the box's dial storms (and the camera-side
// SYN bursts) modest while cutting the tail ~4x; per-camera bring-up is
// lifecycle-guarded and registry mutations go through apply(), so cross-
// camera concurrency was already the runtime shape (manual restarts race
// boot on live systems today).
const startupBringupConcurrency = 4

// Start creates and starts recorders for all enabled cameras in the config.
// If a single camera fails to start, it logs the error and continues with the rest.
// Name returns the service identifier used by internal/app.App.
// *CameraManager satisfies internal/app.Service via Name + Start + Stop.
func (cm *CameraManager) Name() string { return "camera" }

func (cm *CameraManager) Start(ctx context.Context) error {
	// Serialized against Stop: app wiring launches Start detached, so a Stop
	// racing an in-flight Start would tear down state the registration is
	// still writing and leak the recorders it hasn't applied yet.
	cm.startStopMu.Lock()
	defer cm.startStopMu.Unlock()

	if _, err := time.ParseDuration(cm.cfg.Storage.SegmentDuration); err != nil {
		return fmt.Errorf("camera manager: invalid segment duration %q: %w", cm.cfg.Storage.SegmentDuration, err)
	}

	// Periodic exporter of hub per-consumer atomics to Prometheus (#469).
	cm.startHubStatsFlusher()

	// Boot defense against archived-but-still-configured residuals (Gitea #70,
	// same lineage as the cascade-side #546 fix): ArchiveCamera removes the
	// yaml entry and marks the DB row archived; if the yaml removal ever fails
	// midway, a residual entry would re-dial its address on every boot and
	// feed the health engine fake anomalies. Skip DB-archived rows here.
	// Fail-open: if the lookup errors, start everything as before.
	archived := make(map[string]bool)
	if cm.db != nil {
		rows, err := cm.db.ListArchivedCameras(ctx)
		if err != nil {
			logger.Warn("camera manager: archived lookup failed — starting all configured cameras", "error", err)
		} else {
			for _, row := range rows {
				archived[row.ID] = true
			}
		}
	}
	cams := make([]config.CameraConfig, 0, len(cm.cfg.Cameras))
	for _, cam := range cm.cfg.Cameras {
		if archived[cam.ID] {
			logger.Warn("camera manager: skipping camera archived in DB but still present in config — remove the yaml entry to silence", "camera_id", cam.ID)
			continue
		}
		cams = append(cams, cam)
	}

	// DB upserts stay serial: they are quick, and ordered writes keep the
	// boot log legible. Only the slow network bring-up fans out (#48).
	for _, cam := range cams {
		if err := cm.db.UpsertCamera(ctx, cam.ID, cam.Name, string(cam.Protocol), cam.Encoding, cam.URL, cam.Username, cam.Password, cam.ONVIFEndpoint, cam.ProfileToken, cam.StreamEncoding, cam.StableID); err != nil {
			logger.Error("failed to insert camera record", "camera_id", cam.ID, "error", err)
		} else {
			logger.Info("inserted camera record", "camera_id", cam.ID)
		}
	}

	jobs := make([]func(), 0, len(cams))
	for _, cam := range cams {
		jobs = append(jobs, func() { cm.bringUpCamera(ctx, cam) })
	}
	runBounded(startupBringupConcurrency, jobs)

	// Camera-side ONVIF motion subscriptions (#711): async like the relay
	// replay below — Subscribe dials the camera and must not delay boot.
	for _, cam := range cams {
		c := cam
		go cm.EnsureMotionSubscription(ctx, c)
	}
	// Start recording schedule monitors for cameras with a recording_schedule configured.
	for _, cam := range cams {
		if cam.RecordingSchedule != nil && len(cam.RecordingSchedule.TimeRanges) > 0 {
			cm.startRecordingScheduleMonitor(ctx, cam.ID)
		}
	}
	// Replay push-out relay targets for cameras loaded from config. Add/Update
	// reconcile targets at runtime, but Start() loads cameras directly from cfg —
	// without this, every service restart silently drops all push_targets
	// (push-status returns [] and no "relay target started" is ever logged).
	// Run in a goroutine per camera so Start isn't blocked on relay-engine init.
	if cm.relayMgr != nil {
		for _, cam := range cams {
			if len(cam.PushTargets) == 0 {
				continue
			}
			cameraID := cam.ID
			targets := append([]config.PushTargetConfig(nil), cam.PushTargets...)
			go cm.relayMgr.SetCameraTargets(cameraID, targets)
		}
	}
	// Backfill stable_id from YAML config to DB for cameras that have a
	// YAML stable_id but no DB stable_id yet (e.g. pre-migration cameras).
	// For ONVIF cameras without stable_id, attempt to discover via ONVIF.
	// Non-blocking: runs in a goroutine and must not delay Start().
	if cm.db != nil {
		cm.backfillWg.Add(1)
		go func() {
			defer cm.backfillWg.Done()
			cm.backfillStableIDs(ctx)
		}()
	}
	// Backfill encoding from YAML config to DB (one-way sync for cameras whose
	// YAML has an encoding but DB doesn't — e.g. after a partial migration, or
	// when the column was added). Cameras with empty YAML encoding are handled
	// at runtime by ensureEncoding (triggered from startRecorderLocked when the
	// recorder probes the real codec). See issue #112.
	if cm.db != nil {
		cm.backfillWg.Add(1)
		go func() {
			defer cm.backfillWg.Done()
			cm.backfillEncoding(ctx)
		}()
	}
	return nil
}

// bringUpCamera starts one camera's recorder chain (the per-camera body of
// the boot loop, extracted for bounded-parallel bring-up #48). Errors are
// logged, never propagated — one dead camera must not hold back the fleet.
func (cm *CameraManager) bringUpCamera(ctx context.Context, cam config.CameraConfig) {
	switch cam.Protocol {
	case string(model.ProtoRTSP), string(model.ProtoHTTP), string(model.ProtoGB28181):
		rec := cm.createRecorder(cam, cm.segmentDurFor(cam))
		if rec != nil {
			cm.apply(func(s *snapshot) *snapshot {
				s.recorders[cam.ID] = rec
				return s
			})
			if err := rec.Start(ctx); err != nil {
				logger.Error("failed to start recorder", "camera_id", cam.ID, "error", err)
				if cm.metrics != nil {
					cm.metrics.CameraConnectionErrorsTotal.WithLabelValues(cam.ID, classifyError(err)).Inc()
				}
			} else {
				logger.Info("started recorder", "camera_id", cam.ID, "protocol", cam.Protocol, "encoding", cam.Encoding)
				// GB28181 recorders are passive — pull media with a SIP
				// INVITE now that the recorder exists. This also heals a
				// session wired before startup finished (catalog-driven
				// INVITE racing camera-manager boot): the recycle inside
				// replaces the orphan-hub binding with this recorder.
				cm.autoInviteGB28181(cam)
				// Notify health manager of new camera with per-camera overrides
				var hOverrides *config.ResolvedHealthOverrides
				if cm.cfg.Health.Enabled {
					resolved := config.ResolveHealthOverrides(cm.cfg.Health, cam.HealthOverrides)
					hOverrides = &resolved
				}
				cm.healthMgr.OnCameraAdded(cam.ID, rec, hOverrides)
				// Check if recording is enabled (nil = default true).
				// When recording_enabled=true, timelapse frames come from recorded
				// segments via PeriodicMergeManager — skip starting the dedicated
				// capturer (keyframe extractor or frame poller) and rolling merge.
				recordingEnabled := cm.cfg.RecordingGate(cam.RecordingEnabled)
				if recordingEnabled && cam.Timelapse != nil && cam.Timelapse.Enabled {
					logger.Info("skipping timelapse capturer + rolling merge: recording_enabled=true",
						"camera_id", cam.ID)
				} else {
					// Start keyframe extractor if camera has rtsp_keyframe timelapse config
					if effectiveDualModeFrameSource(cam) == "rtsp_keyframe" {
						// Runtime override: an ONVIF camera with empty encoding may have
						// resolved to rtsp_keyframe statically but actually be a JPEG device
						// (e.g. ESP32 MiBeeCam auto-detected as HTTPJPEG delegate). In that
						// case, use a frame poller instead.
						if isRecorderJPEG(rec) {
							if poller, perr := cm.startTimelapseFramePoller(cam.ID, cam, rec); perr != nil {
								logger.Error("failed to start timelapse frame poller", "camera_id", cam.ID, "error", perr)
							} else if poller != nil {
								cm.setFramePoller(cam.ID, poller)
							}
						} else if hub := getRecorderHub(rec); hub != nil {
							if err := cm.startTimelapseKeyframeExtractor(cam.ID, cam, hub, rec); err != nil {
								logger.Error("failed to start keyframe extractor", "camera_id", cam.ID, "error", err)
							}
						}
					} else if effectiveDualModeFrameSource(cam) == "latest_frame" {
						if poller, perr := cm.startTimelapseFramePoller(cam.ID, cam, rec); perr != nil {
							logger.Error("failed to start timelapse frame poller", "camera_id", cam.ID, "error", perr)
						} else if poller != nil {
							cm.setFramePoller(cam.ID, poller)
						}
					}
				}
				// Enforce timelapse schedule for dual-mode cameras (start/stop
				// the keyframe extractor or frame poller based on time-of-day).
				cm.startDualModeTimelapseScheduleMonitorForCamera(ctx, cam.ID, cam, rec)
			}
		}
	case string(model.ProtoONVIF):
		if err := cm.startRecorder(ctx, cam, cm.segmentDurFor(cam)); err != nil {
			logger.Error("failed to start ONVIF recorder", "camera_id", cam.ID, "error", err)
		} else {
			logger.Info("started ONVIF recorder", "camera_id", cam.ID)
		}
	case string(model.ProtoSRT), string(model.ProtoRTMP):
		// Push/ingest cameras: the recorder waits for an incoming publisher
		// (it does not dial out). Its hub is registered in hubRegistry so the
		// SRT listener / RTMP server can find it.
		if err := cm.startRecorder(ctx, cam, cm.segmentDurFor(cam)); err != nil {
			logger.Error("failed to start ingest recorder", "camera_id", cam.ID, "protocol", cam.Protocol, "error", err)
		} else {
			logger.Info("started ingest recorder, awaiting publisher",
				"camera_id", cam.ID, "protocol", cam.Protocol)
		}
	default:
		// Try plugin-registered protocols (e.g. xiaomi)
		if err := cm.startRecorder(ctx, cam, cm.segmentDurFor(cam)); err != nil {
			logger.Warn("camera has unknown protocol, skipping", "camera_id", cam.ID, "protocol", cam.Protocol)
		} else {
			logger.Info("started plugin recorder", "camera_id", cam.ID, "protocol", cam.Protocol)
		}
	}
}

// runBounded executes jobs with at most `limit` running concurrently and
// returns when all have finished. Jobs start in submission order (the head
// of the fleet still comes up first); a panicking job would take the process
// down exactly as the serial loop did — bring-up bodies only log errors.
func runBounded(limit int, jobs []func()) {
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(job func()) {
			defer wg.Done()
			defer func() { <-sem }()
			job()
		}(job)
	}
	wg.Wait()
}

// Stop stops all running recorders and waits for them to complete.
func (cm *CameraManager) Stop() error {
	// Blocks until an in-flight Start has finished registering recorders, so
	// the snapshot below always sees them (see startStopMu on Start).
	cm.startStopMu.Lock()
	defer cm.startStopMu.Unlock()

	// Snapshot the recorders (lock-free) then stop each OUTSIDE any lock —
	// rec.Stop can join a goroutine / do I/O and must not hold configMu.
	s := cm.loadSnapshot()
	recs := make([]model.Recorder, 0, len(s.recorders))
	for _, rec := range s.recorders {
		recs = append(recs, rec)
	}

	var errs []error
	for _, rec := range recs {
		if err := rec.Stop(); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("camera manager: %d recorder(s) failed to stop", len(errs))
	}

	// Tear down camera-side ONVIF event subscriptions (#711) before dropping
	// the shared ONVIF clients they ride on.
	cm.StopAllONVIFEvents(context.Background())
	cm.closeAllONVIFClients()

	// Stop all timelapse schedule monitors
	cm.auxMu.Lock()
	for _, cancel := range cm.scheduleMonitors {
		cancel()
	}
	cm.scheduleMonitors = make(map[string]context.CancelFunc)
	cm.auxMu.Unlock()

	// Stop all timelapse keyframe extractors
	cm.stopAllTimelapseKeyframeExtractors()

	// Stop all timelapse frame pollers
	cm.stopAllTimelapseFramePollers()

	// Wait for the startup stable_id backfill goroutine to exit. It holds the
	// db handle; without this wait it can race with resource teardown and crash
	// with "sql: database is closed". The goroutine checks ctx between cameras
	// so this returns promptly once the caller cancels the start context.
	cm.backfillWg.Wait()

	// Wait for any in-flight per-recorder ONVIF ensure* goroutines
	// (ensureStableID / ensureProfileToken / ensureEncoding). Each does a
	// configMu.Lock + persistConfig + DB write with a 15s timeout; joining
	// them here prevents those writes from racing the teardown performed by
	// Stop / the caller above (#163). Bounded by the ensure* 15s timeout.
	cm.onvifEnsureWg.Wait()

	// Stop every on-demand sub-stream pull (#513) — runs AFTER recorders so
	// recycle callbacks can still touch protocol managers safely (they are
	// idempotent against already-stopped entries anyway).
	if cm.subStreams != nil {
		cm.subStreams.Stop()
	}

	// Stop the hub stats flusher (#469).
	cm.stopHubStatsFlusher()

	return nil
}

// RestartRecorder stops and recreates the recorder for the given camera.
// The camera must be enabled. The stop+start is serialized per-camera via
// withCameraLifecycle so it can't race a concurrent restart/stop (which would
// leak a recorder or interleave with a health auto-remediation restart).
func (cm *CameraManager) RestartRecorder(ctx context.Context, cameraID string) error {
	cam := cm.snapshotConfig(cameraID)
	if cam == nil {
		return &model.CameraNotFoundError{CameraID: cameraID}
	}
	camCopy := *cam
	return cm.withCameraLifecycle(cameraID, func() error {
		// Stop existing recorder (snapshot it, remove from registry via apply,
		// then Stop — rec.Stop can join a goroutine, runs under the per-camera
		// guard but NOT under any registry lock).
		if rec := cm.snapshotRecorder(cameraID); rec != nil {
			cm.apply(func(s *snapshot) *snapshot {
				delete(s.recorders, cameraID)
				return s
			})
			if err := rec.Stop(); err != nil {
				logger.Warn("failed to stop recorder", "camera_id", cameraID, "error", err)
			}
		}
		// Record reconnect attempt
		if cm.metrics != nil {
			cm.metrics.CameraReconnectAttemptsTotal.WithLabelValues(cameraID).Inc()
		}
		// startRecorderLocked registers via apply; safe to call under the guard
		// (it does not re-enter withCameraLifecycle).
		if err := cm.startRecorderLocked(ctx, camCopy, cm.segmentDurFor(camCopy)); err != nil {
			return err
		}
		// A restart replaces the StreamHub. Reconcile push targets so they
		// re-resolve it instead of pushing into the dead one (#1197).
		cm.reconcileRelayTargets(cameraID, camCopy.PushTargets)
		return nil
	})
}

// reconcileRelayTargets replays a camera's push-target config asynchronously.
// SetCameraTargets is idempotent and now restarts targets whose source hub was
// replaced (recorder restart / health remediation). Async because target
// teardown must not block the caller (API response or recorder start).
func (cm *CameraManager) reconcileRelayTargets(cameraID string, targets []config.PushTargetConfig) {
	if cm.relayMgr == nil {
		return
	}
	cfgs := append([]config.PushTargetConfig(nil), targets...)
	go cm.relayMgr.SetCameraTargets(cameraID, cfgs)
}

// StartCamera manually starts the recorder for the given camera. Serialized
// per-camera so it can't race a concurrent restart/stop.
func (cm *CameraManager) StartCamera(ctx context.Context, cameraID string) error {
	cam := cm.snapshotConfig(cameraID)
	if cam == nil {
		return &model.CameraNotFoundError{CameraID: cameraID}
	}
	camCopy := *cam
	return cm.withCameraLifecycle(cameraID, func() error {
		// Check if already running — stale recorders (error/stopped) can be restarted
		if rec := cm.snapshotRecorder(cameraID); rec != nil {
			status := rec.Status()
			if status == model.StatusRecording || status == model.StatusReconnecting {
				return &model.CameraAlreadyRunningError{CameraID: cameraID}
			}
			// Stale recorder — stop and remove so we can start fresh
			cm.apply(func(s *snapshot) *snapshot {
				delete(s.recorders, cameraID)
				return s
			})
			if err := rec.Stop(); err != nil {
				logger.Warn("failed to stop stale recorder", "camera_id", cameraID, "error", err)
			}
			if cm.metrics != nil {
				cm.metrics.ActiveCameras.Dec()
			}
		}
		if err := cm.startRecorderLocked(ctx, camCopy, cm.segmentDurFor(camCopy)); err != nil {
			return err
		}
		cm.reconcileRelayTargets(cameraID, camCopy.PushTargets)
		return nil
	})
}

// ManualRecord arms a timed forced-recording window on the camera (#660):
// segments are written for d even when recording_enabled=false (live-only) —
// the MQTT {"action":"record","duration":"60s"} semantics. A running recorder
// is armed in place; a missing/stale one is started first (StartCamera
// semantics). Recorders without the manual-window surface (push-ingest paths)
// return an explicit error.
func (cm *CameraManager) ManualRecord(ctx context.Context, cameraID string, d time.Duration) error {
	cam := cm.snapshotConfig(cameraID)
	if cam == nil {
		return &model.CameraNotFoundError{CameraID: cameraID}
	}
	if d < time.Second {
		return fmt.Errorf("manual record duration must be at least 1s, got %s", d)
	}
	camCopy := *cam
	return cm.withCameraLifecycle(cameraID, func() error {
		rec := cm.snapshotRecorder(cameraID)
		if rec != nil {
			status := rec.Status()
			if status == model.StatusRecording || status == model.StatusReconnecting {
				return armManualWindow(rec, cameraID, d)
			}
			// Stale recorder — stop and remove so we can start fresh.
			cm.apply(func(s *snapshot) *snapshot {
				delete(s.recorders, cameraID)
				return s
			})
			if err := rec.Stop(); err != nil {
				logger.Warn("failed to stop stale recorder", "camera_id", cameraID, "error", err)
			}
			if cm.metrics != nil {
				cm.metrics.ActiveCameras.Dec()
			}
		}
		if err := cm.startRecorderLocked(ctx, camCopy, cm.segmentDurFor(camCopy)); err != nil {
			return err
		}
		fresh := cm.snapshotRecorder(cameraID)
		if fresh == nil {
			return fmt.Errorf("camera %s: recorder did not register", cameraID)
		}
		return armManualWindow(fresh, cameraID, d)
	})
}

// armManualWindow type-asserts the recorder's manual-recording surface (#660)
// — implemented by the base-shape recorders (H.264/H.265, MJPEG, HTTP-JPEG).
func armManualWindow(rec model.Recorder, cameraID string, d time.Duration) error {
	armed, ok := rec.(interface {
		ArmManualRecording(time.Duration)
	})
	if !ok {
		return fmt.Errorf("camera %s does not support manual recording windows", cameraID)
	}
	armed.ArmManualRecording(d)
	logger.Info("manual recording window armed", "camera_id", cameraID, "duration", d)
	return nil
}

// StopCamera manually stops the recorder for the given camera. Serialized
// per-camera so it can't race a concurrent start/restart.
func (cm *CameraManager) StopCamera(_ context.Context, cameraID string) error {
	return cm.withCameraLifecycle(cameraID, func() error {
		rec := cm.snapshotRecorder(cameraID)
		if rec == nil {
			return fmt.Errorf("camera %q not found", cameraID)
		}

		// Remove from registry first (apply), then Stop (under the per-camera
		// guard, not under any registry lock).
		cm.apply(func(s *snapshot) *snapshot {
			delete(s.recorders, cameraID)
			delete(s.hubs, cameraID)
			return s
		})
		if err := rec.Stop(); err != nil {
			logger.Warn("failed to stop recorder", "camera_id", cameraID, "error", err)
		}
		if cm.metrics != nil {
			cm.metrics.ActiveCameras.Dec()
		}
		logger.Info("stopped recorder for camera", "camera_id", cameraID)

		// Stop keyframe extractor if running (snapshot under auxMu, stop outside)
		cm.auxMu.Lock()
		ext, hasExt := cm.keyframeExtractors[cameraID]
		if hasExt {
			delete(cm.keyframeExtractors, cameraID)
		}
		cm.auxMu.Unlock()
		if hasExt && ext != nil {
			if err := ext.Stop(); err != nil {
				logger.Warn("failed to stop keyframe extractor", "camera_id", cameraID, "error", err)
			}
		}

		// Stop frame poller if running
		cm.stopTimelapseFramePoller(cameraID)

		// Stop dual-mode timelapse schedule monitor if running
		cm.stopDualModeTimelapseScheduleMonitor(cameraID)

		// Tear the on-demand sub-stream pull down with the camera (#513).
		if cm.subStreams != nil {
			cm.subStreams.StopCamera(cameraID)
		}

		return nil
	})
}

// SetProtocolEnabled enables or disables a protocol.
// When disabling, stops all cameras using that protocol.
// When enabling, no auto-start (user starts cameras manually).
func (cm *CameraManager) SetProtocolEnabled(protocol string, enabled bool) {
	if !enabled {
		cm.stopCamerasByProtocol(protocol)
	}
}

func (cm *CameraManager) stopCamerasByProtocol(protocol string) {
	// Snapshot the matching recorders (lock-free), remove each from the
	// registry via apply, then Stop OUTSIDE any lock.
	s := cm.loadSnapshot()
	type stopTarget struct {
		id  string
		rec model.Recorder
	}
	var targets []stopTarget
	for id, rec := range s.recorders {
		if c := s.configs[id]; c != nil && c.Protocol == protocol {
			targets = append(targets, stopTarget{id, rec})
		}
	}
	for _, t := range targets {
		cm.apply(func(st *snapshot) *snapshot {
			delete(st.recorders, t.id)
			return st
		})
		if err := t.rec.Stop(); err != nil {
			logger.Warn("failed to stop recorder", "camera_id", t.id, "error", err)
		}
		if cm.metrics != nil {
			cm.metrics.ActiveCameras.Dec()
		}
		// Stop keyframe extractor if running
		cm.auxMu.Lock()
		ext, ok := cm.keyframeExtractors[t.id]
		if ok {
			delete(cm.keyframeExtractors, t.id)
		}
		cm.auxMu.Unlock()
		if ok && ext != nil {
			if err := ext.Stop(); err != nil {
				logger.Warn("failed to stop keyframe extractor", "camera_id", t.id, "error", err)
			}
		}
		// Stop frame poller if running
		cm.stopTimelapseFramePoller(t.id)
		// Stop dual-mode timelapse schedule monitor
		cm.stopDualModeTimelapseScheduleMonitor(t.id)
	}
}

// getRecorderHub safely extracts the StreamHub from a recorder using type assertion.
// Returns nil if the recorder does not implement the hubber interface.
func getRecorderHub(rec model.Recorder) *streamhub.StreamHub {
	type hubber interface {
		GetHub() *streamhub.StreamHub
	}
	if h, ok := rec.(hubber); ok {
		return h.GetHub()
	}
	return nil
}

// classifyError categorizes a connection error into a Prometheus label value.
// Values: "timeout", "auth", "network", "unknown".
func classifyError(err error) string {
	if err == nil {
		return "unknown"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "401") || strings.Contains(msg, "403") || strings.Contains(msg, "unauthorized") || strings.Contains(msg, "auth"):
		return "auth"
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "network") || strings.Contains(msg, "dial") || strings.Contains(msg, "no such host"):
		return "network"
	default:
		return "unknown"
	}
}

// segmentDurFor resolves the effective segment rotation duration for one
// camera (#758): the per-camera cameras[].segment_duration override when set
// (validated at config load), else the global storage.segment_duration. A
// bad override value (only possible with hand-built configs bypassing
// validation) degrades to the global instead of failing recording.
func (cm *CameraManager) segmentDurFor(cam config.CameraConfig) time.Duration {
	if cam.SegmentDuration != "" {
		if d, err := time.ParseDuration(cam.SegmentDuration); err == nil && d > 0 {
			return d
		}
		logger.Warn("invalid per-camera segment_duration override, falling back to global",
			"camera_id", cam.ID, "override", cam.SegmentDuration)
	}
	if d, err := time.ParseDuration(cm.cfg.Storage.SegmentDuration); err == nil && d > 0 {
		return d
	}
	return recorder.DefaultSegmentDur
}
