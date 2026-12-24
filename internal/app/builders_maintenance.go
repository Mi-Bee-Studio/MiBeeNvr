package app

// builders_maintenance.go — buildAppDeps phase 4: cleanup manager, snapshot
// capturer/runner, MQTT client + trigger dispatcher and the FTP server.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/backup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/cleanup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/codec"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/dlna"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/doorbell"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/ftp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mqtt"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/notify"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/objectstore"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/offload"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/snapshot"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
)

// buildMaintenanceDeps mutates deps with the maintenance/integration domain
// and returns the three values consumed by the HTTP wiring phase but not
// stored in appDeps: the timelapse source deleter, the shared snapshot
// capturer and the trigger dispatcher.
func buildMaintenanceDeps(deps *appDeps) (timelapseSourceDeleter, *snapshot.Capturer, triggerDispatcherFunc, error) {
	cfg := deps.cfg
	db := deps.db
	store := deps.store
	m := deps.metrics

	// Step 8: Cleanup manager
	cleanupMgr, err := cleanup.NewCleanupManager(db, store, cfg.Cleanup, m)
	deps.cleanupMgr = cleanupMgr
	if err != nil {
		return timelapseSourceDeleter{}, nil, nil, fmt.Errorf("cleanup: %w", err)
	}
	cleanupMgr.SetEventBus(deps.eventBus)
	// Wire the live yaml camera set so directory-scanning cleanup (orphan /
	// stale-record) skips dirs belonging to cameras that were removed from the
	// config but whose rows/files linger — avoids recurring O(N) stat
	// scans over orphan dirs on slow USB HDD storage. Retention/disk-threshold
	// cleanup intentionally stays DB-driven so recordings of removed cameras
	// still age out via SQL. Mirrors the provider pattern used by the merge
	// coordinators above.
	cleanupMgr.SetActiveCameraProvider(func() []config.CameraConfig { return cfg.Cameras })
	if cfg.Health.Enabled {
		healthRetention, err := time.ParseDuration(cfg.Health.EventsRetention)
		if err != nil {
			slog.Warn("invalid health events_retention, disabling health cleanup", "error", err)
		} else {
			cleanupMgr.SetHealthConfig(true, healthRetention, cfg.Health.EventsMaxCount)
		}
	}

	// Wire transcode orphan cleanup into periodic cleanup unconditionally so
	// transcoding enabled at runtime gets orphan cleanup without a restart.
	cleanupMgr.SetTranscodeOrphanCleanup(func(ctx context.Context) error {
		return transcoding.CleanOrphanedTranscodes(ctx, cfg.Storage.RootDir, db)
	})
	// Wire transcode history retention cleanup
	if cfg.Transcoding.HistoryRetention != "" {
		if hr, err := time.ParseDuration(cfg.Transcoding.HistoryRetention); err == nil {
			cleanupMgr.SetTranscodeHistoryRetention(hr)
		}
	}
	// Pace directory-form (MJPEG/timelapse frame-tree) recording deletion so
	// the opt-in delete_recordings_after_merge cleanup cannot saturate the
	// ext4 journal (jbd2) and starve online recording IO (#748).
	cleanupMgr.SetDirectoryDeleteThrottle(200, 200*time.Millisecond)
	// Disk-pressure write guard: the storage layer refuses new segments once
	// the volume reaches the cleanup threshold, and nudges the sweeper so
	// space is reclaimed immediately instead of at the next hourly tick.
	store.SetDiskLimitPercent(cfg.Cleanup.DiskThresholdPercent)
	store.SetDiskGuardHook(cleanupMgr.Nudge)
	// Bill reclaim I/O to the shared background budget (#751) when enabled;
	// the unlink guardrail replaces the fixed time-slice pacing above (#755).
	if deps.ioBudget != nil {
		cleanupMgr.SetIOBudget(deps.ioBudget)
		cleanupMgr.SetUnlinkBudget(deps.unlinkBudget)
	}
	deps.cleanupMgr = cleanupMgr
	deps.archiveDeleter = cleanup.NewArchiveDeleter(db, store)

	// Step 8.5: offload (optional, issue #874 batch 1) — upload merged
	// recordings to S3-compatible object storage. Pure side channel: the
	// recording hot path is untouched; uploads ride the shared I/O budget as
	// the "offload" tenant. Construction only validates config (no dial) —
	// an unreachable endpoint surfaces as retried upload errors, never a
	// startup crash.
	buildRemoteOffload := func() (objectstore.Store, *offload.Manager, *offload.Proxy, error) {
		rc := cfg.Storage.Remote
		os, err := objectstore.NewS3(objectstore.Config{
			EndpointURL:     rc.EndpointURL,
			Region:          rc.Region,
			Bucket:          rc.Bucket,
			PathStyle:       rc.PathStyle == nil || *rc.PathStyle,
			AccessKeyID:     rc.AccessKeyID,
			SecretAccessKey: rc.SecretAccessKey,
		})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("offload store: %w", err)
		}
		routes := make(map[string]offload.CameraRoute, len(rc.CameraOverrides))
		for camID, ov := range rc.CameraOverrides {
			routes[camID] = offload.CameraRoute{Bucket: ov.Bucket, Prefix: ov.Prefix}
		}
		mgr := offload.NewManager(db, offload.Options{
			Store: os,
			NewBucketStore: func(bucket string) (objectstore.Store, error) {
				return objectstore.NewS3(objectstore.Config{
					EndpointURL:     rc.EndpointURL,
					Region:          rc.Region,
					Bucket:          bucket,
					PathStyle:       rc.PathStyle == nil || *rc.PathStyle,
					AccessKeyID:     rc.AccessKeyID,
					SecretAccessKey: rc.SecretAccessKey,
				})
			},
			CameraRoutes:   routes,
			Budget:         deps.ioBudget,
			Prefix:         rc.Prefix,
			ScanInterval:   time.Duration(rc.Upload.ScanIntervalS) * time.Second,
			MinAge:         time.Duration(rc.Upload.MinAgeS) * time.Second,
			Workers:        rc.Upload.MaxConcurrency,
			BacklogLimit:   rc.Upload.BacklogLimit,
			EvictAfterDays: time.Duration(rc.Evict.AfterDays) * 24 * time.Hour,
			OnStatusCounts: func(counts map[string]int) {
				for status, n := range counts {
					m.OffloadOutboxRows.WithLabelValues(status).Set(float64(n))
				}
			},
			OnUploaded: func(bytes int64) {
				m.OffloadUploadedBytesTotal.Add(float64(bytes))
			},
		})
		proxy := offload.NewProxy(os, offload.ProxyOptions{
			NewBucketStore: func(bucket string) (objectstore.Store, error) {
				return objectstore.NewS3(objectstore.Config{
					EndpointURL:     rc.EndpointURL,
					Region:          rc.Region,
					Bucket:          bucket,
					PathStyle:       rc.PathStyle == nil || *rc.PathStyle,
					AccessKeyID:     rc.AccessKeyID,
					SecretAccessKey: rc.SecretAccessKey,
				})
			},
			PresignFor: func(bucket string) (objectstore.Presigner, error) {
				// Presign against the browser-reachable endpoint when
				// configured; otherwise the store's own endpoint. '' (the
				// default bucket) must resolve to the CONFIGURED bucket —
				// NewS3 rejects an empty one.
				if bucket == "" {
					bucket = rc.Bucket
				}
				pc := objectstore.Config{
					Region:          rc.Region,
					Bucket:          bucket,
					PathStyle:       rc.PathStyle == nil || *rc.PathStyle,
					AccessKeyID:     rc.AccessKeyID,
					SecretAccessKey: rc.SecretAccessKey,
					EndpointURL:     rc.EndpointURL,
				}
				if rc.Playback.EndpointURL != "" {
					pc.EndpointURL = rc.Playback.EndpointURL
				}
				return objectstore.NewS3Presigner(pc)
			},
		})
		return os, mgr, proxy, nil
	}
	if cfg.Storage.Remote.Enabled {
		os, mgr, proxy, err := buildRemoteOffload()
		if err != nil {
			return timelapseSourceDeleter{}, nil, nil, err
		}
		deps.offloadStore = os
		deps.offloadMgr = mgr
		deps.offloadProxy = proxy
		rc := cfg.Storage.Remote
		slog.Info("remote offload enabled",
			"bucket", rc.Bucket, "prefix", rc.Prefix, "workers", rc.Upload.MaxConcurrency,
			"auto_evict_after_days", rc.Evict.AfterDays)
	}
	// Scheduled automatic backups (#63): disabled by default. Shares the S3
	// store with offload when storage.remote is configured, and the I/O budget
	// so VACUUM INTO yields to foreground recording writes.
	if cfg.BackupSchedule.Enabled {
		sched, err := backup.NewScheduler(backup.Options{
			Config:     cfg.BackupSchedule,
			DBPath:     db.Path(),
			ConfigPath: deps.configPath,
			AppVersion: cfg.Version,
			IOBudget:   deps.ioBudget,
			Store:      deps.offloadStore,
		})
		if err != nil {
			return timelapseSourceDeleter{}, nil, nil, fmt.Errorf("backup schedule: %w", err)
		}
		deps.backupScheduler = sched
	}

	// Hot-rebuild hook for PUT /api/settings storage.remote: build and validate
	// the new S3 client/manager/proxy BEFORE stopping the running instance so
	// an invalid config never drops an active uploader.
	deps.onRemoteOffloadChanged = func() error {
		deps.offloadMu.Lock()
		defer deps.offloadMu.Unlock()

		var (
			newStore objectstore.Store
			newMgr   *offload.Manager
			newProxy *offload.Proxy
			err      error
		)
		if cfg.Storage.Remote.Enabled {
			newStore, newMgr, newProxy, err = buildRemoteOffload()
			if err != nil {
				return err
			}
		}

		// Stop the previous uploader (if any).
		if deps.offloadCancel != nil {
			deps.offloadCancel()
			deps.offloadCancel = nil
		}
		if deps.offloadMgr != nil {
			if serr := deps.offloadMgr.Stop(); serr != nil {
				slog.Warn("offload stop (hot rebuild)", "error", serr)
			}
		}

		deps.offloadStore = newStore
		deps.offloadMgr = newMgr
		deps.offloadProxy = newProxy
		if deps.handler != nil {
			if newProxy != nil {
				deps.handler.SetOffloadPlayback(newProxy)
			} else {
				deps.handler.SetOffloadPlayback(nil)
			}
		}
		if newMgr == nil {
			slog.Info("remote offload disabled (hot)")
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		deps.offloadCancel = cancel
		if err := newMgr.Start(ctx); err != nil {
			cancel()
			deps.offloadCancel = nil
			deps.offloadStore = nil
			deps.offloadMgr = nil
			deps.offloadProxy = nil
			if deps.handler != nil {
				deps.handler.SetOffloadPlayback(nil)
			}
			return err
		}
		rc := cfg.Storage.Remote
		slog.Info("remote offload rebuilt (hot)",
			"bucket", rc.Bucket, "prefix", rc.Prefix, "workers", rc.Upload.MaxConcurrency,
			"auto_evict_after_days", rc.Evict.AfterDays)
		return nil
	}

	// Wire the opt-in delete_recordings_after_merge source deleter into the
	// periodic-merge managers. The per-camera enable flags were applied at
	// manager construction; the mechanism is wired here because the cleanup
	// manager is built after them. BatchDeleteRecordingsWithFiles skips
	// recordings being processed by MiBeeVision.
	tlSourceDeleter := timelapseSourceDeleter{cm: cleanupMgr}
	deps.timelapseSourceDeleter = tlSourceDeleter
	for _, mgr := range deps.periodicMergeManagers {
		mgr.SetSourceRecordingDeleter(tlSourceDeleter)
	}

	// Shared snapshot capturer (#657): pure-Go hub-IDR decode for H.264/H.265
	// cameras (internal/codec) with the FFmpeg subprocess as per-frame
	// fallback for streams the pure-Go decoders reject, plus device
	// snapshot-URL fallback. Wired into the latest-frame API below and the
	// MQTT snapshot runner (Step 9). Every consumer degrades gracefully when
	// both decode paths fail — callers fall back / answer 404. The decoder
	// counts purego/ffmpeg outcomes (#73 — the FFmpeg fallback rate) and the
	// capturer grades the ladder.
	snapDecoder := &snapshotDecoder{metrics: deps.metrics}
	snapCapturer := &snapshot.Capturer{
		Decode:   snapDecoder.decodeAUToJPEG,
		Client:   http.DefaultClient,
		Recorder: deps.camMgr,
		Config:   deps.camMgr,
		Metrics:  deps.metrics,
	}

	// Step 9: Optional MQTT client + shared trigger dispatcher. The dispatcher
	// wires record/stop actions to the camera manager (camMgr is built at Step
	// 5.6) and the snapshot action to the capture→persist→event runner (#656).
	// Built unconditionally so the HTTP webhook trigger (#709) works without
	// MQTT — both trigger sources share this ONE dispatcher (identical action
	// semantics by construction).
	deps.snapRunner = &snapshot.Runner{
		Source:  snapCapturer,
		Storage: &snapshot.Persistor{Root: store.RootDir()},
		Bus:     deps.eventBus,
	}
	triggerDispatcher := mqtt.NewActionDispatcher(deps.camMgr, deps.snapRunner)
	if cfg.MQTT.Enabled {
		deps.mqttClient = mqtt.NewClient(cfg.MQTT.Broker, cfg.MQTT.ClientID, cfg.MQTT.Topic, cfg.MQTT.Username, cfg.MQTT.Password, triggerDispatcher)
	}

	// Wire MQTT client into health manager for event publishing
	if deps.healthMgr != nil && deps.mqttClient != nil {
		deps.healthMgr.SetMQTTClient(deps.mqttClient)
	}

	// Opt-in event-bus → MQTT forwarding (`{prefix}/event/<topic>`) so
	// smart-home platforms consume NVR state without REST polling or an
	// SSE bridge. mqtt.status_events must be explicitly enabled.
	if cfg.MQTT.Enabled && cfg.MQTT.StatusEvents {
		deps.mqttStatusPub = mqtt.NewStatusPublisher(deps.eventBus, deps.mqttClient)
	}

	// Step 9b: Optional outbound alert forwarding (notifications): the
	// dispatcher subscribes to whitelisted event-bus topics and, via the
	// health pipeline sink, camera offline/frozen events. Config errors fail
	// startup — a silently dead alert path is worse than no startup.
	// Hot-rebuild hook (settings PUT): stop the current dispatcher, rebuild
	// from the live config, start on a fresh context owned by the hook (the
	// boot registry context only covers the boot instance). The health alert
	// sink is re-pointed to the new instance.
	deps.onNotificationsChanged = func() error {
		if deps.notifySvc != nil {
			if deps.notifyCancel != nil {
				deps.notifyCancel()
				deps.notifyCancel = nil
			}
			_ = deps.notifySvc.Stop()
			deps.notifySvc = nil
		}
		if deps.handler != nil {
			deps.handler.SetNotifyService(nil)
		}
		if !cfg.Notifications.Enabled {
			if deps.healthMgr != nil {
				deps.healthMgr.SetAlertSink(nil)
			}
			return nil
		}
		svc, err := buildNotifyService(cfg, deps)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		deps.notifySvc = svc
		deps.notifyCancel = cancel
		if deps.handler != nil {
			deps.handler.SetNotifyService(svc)
		}
		if deps.healthMgr != nil {
			deps.healthMgr.SetAlertSink(svc)
		}
		go func() {
			if err := svc.Start(ctx); err != nil {
				slog.Error("notifications dispatcher (hot restart)", "error", err)
			}
		}()
		return nil
	}
	if cfg.Notifications.Enabled {
		svc, err := buildNotifyService(cfg, deps)
		if err != nil {
			return timelapseSourceDeleter{}, nil, nil, err
		}
		deps.notifySvc = svc
		if deps.healthMgr != nil {
			deps.healthMgr.SetAlertSink(svc)
		}
	}

	// Step 10: Optional FTP server
	if cfg.FTP.Enabled != nil && *cfg.FTP.Enabled {
		ftpAddr := config.ListenAddr(cfg.FTP.Port)
		ftpUser, ftpPass := cfg.Auth.Username, cfg.Auth.Password
		if cfg.FTP.Username != "" && cfg.FTP.Password != "" {
			ftpUser, ftpPass = cfg.FTP.Username, cfg.FTP.Password
		} else {
			slog.Warn("ftp: 未设置独立凭据,回退到管理员账号——FTP 为明文协议,建议配置 ftp.username/ftp.password / dedicated ftp.username/password recommended (FTP is cleartext)")
		}
		deps.ftpServer = ftp.NewServer(ftpAddr, cfg.FTP.PassivePortRange, ftpUser, ftpPass, store, db)
	}

	// Step 10b: Optional DLNA media server (#970) — SSDP + ContentDirectory
	// for TVs/players on the LAN. Default off; binds only to the configured
	// (or auto-detected LAN) interfaces.
	// Hot-rebuild hook (settings PUT): stop the running server, rebuild from
	// the live config, start on a hook-owned context. Start stays
	// best-effort (bind failure logs and disables, same as boot).
	deps.onDLNAChanged = func() error {
		if deps.dlnaServer != nil {
			if deps.dlnaCancel != nil {
				deps.dlnaCancel()
				deps.dlnaCancel = nil
			}
			if err := deps.dlnaServer.Stop(); err != nil {
				slog.Warn("dlna stop (hot rebuild)", "error", err)
			}
			deps.dlnaServer = nil
		}
		if !cfg.DLNA.Enabled {
			return nil
		}
		srv := buildDLNAServer(cfg, deps)
		ctx, cancel := context.WithCancel(context.Background())
		deps.dlnaServer = srv
		deps.dlnaCancel = cancel
		go func() {
			if err := srv.Start(ctx); err != nil {
				slog.Error("dlna (hot restart)", "error", err)
			}
		}()
		return nil
	}
	if cfg.DLNA.Enabled {
		deps.dlnaServer = buildDLNAServer(cfg, deps)
	}

	// Step 10c: Optional SIP doorbell ingress (#971) — registrar + INVITE
	// handling; ring events flow to the bus, snapshots reuse the shared
	// runner (#656). Default off; lan_only refuses WAN sources outright.
	// Same hot-rebuild hook shape as DLNA.
	deps.onDoorbellChanged = func() error {
		if deps.doorbellServer != nil {
			if deps.doorbellCancel != nil {
				deps.doorbellCancel()
				deps.doorbellCancel = nil
			}
			deps.doorbellServer.Stop()
			deps.doorbellServer = nil
		}
		if deps.handler != nil {
			deps.handler.SetDoorbellService(nil)
		}
		if !cfg.Doorbell.Enabled {
			return nil
		}
		srv := doorbell.NewServer(doorbell.ConfigFrom(cfg.Doorbell), deps.eventBus, deps.snapRunner)
		ctx, cancel := context.WithCancel(context.Background())
		deps.doorbellServer = srv
		deps.doorbellCancel = cancel
		if deps.handler != nil {
			deps.handler.SetDoorbellService(api.NewDoorbellAdapter(srv, store))
		}
		go func() {
			if err := srv.Start(ctx); err != nil {
				slog.Error("doorbell (hot restart)", "error", err)
			}
		}()
		return nil
	}
	if cfg.Doorbell.Enabled {
		deps.doorbellServer = doorbell.NewServer(doorbell.ConfigFrom(cfg.Doorbell), deps.eventBus, deps.snapRunner)
	}

	return tlSourceDeleter, snapCapturer, triggerDispatcher, nil
}

// buildDLNAServer maps the DLNA config onto the media server (shared by the
// boot construction and the settings PUT hot-rebuild hook).
func buildDLNAServer(cfg *config.Config, deps *appDeps) *dlna.Server {
	friendly := cfg.DLNA.FriendlyName
	if friendly == "" {
		friendly = cfg.Server.DeviceName
	}
	host, _ := os.Hostname()
	return dlna.NewServer(dlna.ServerConfig{
		Port:         cfg.DLNA.Port,
		Interfaces:   cfg.DLNA.Interfaces,
		FriendlyName: friendly,
	}, deps.db, deps.store, host+"|"+deps.store.RootDir())
}

// buildNotifyService maps the notifications config onto the dispatcher,
// wiring the DB-backed enrichment closures (camera display names, stored AI
// event details). Snapshot links fall back to server.advertise_url when the
// section does not override the base.
func buildNotifyService(cfg *config.Config, deps *appDeps) (*notify.Service, error) {
	sinks := make([]notify.SinkOptions, 0, len(cfg.Notifications.Sinks))
	for _, s := range cfg.Notifications.Sinks {
		sinks = append(sinks, notify.SinkOptions{
			Name:        s.Name,
			URL:         s.URL,
			Token:       s.Token,
			Events:      s.Events,
			SeverityMin: s.SeverityMin,
			TimeoutS:    s.TimeoutS,
			BurstPerMin: s.BurstPerMin,
		})
	}

	baseURL := cfg.Notifications.BaseURL
	if baseURL == "" {
		baseURL = cfg.Server.AdvertiseURL
	}

	db := deps.db
	var nameOf notify.CameraNamer
	if db != nil {
		nameOf = func(cameraID string) string {
			row, err := db.GetCamera(context.Background(), cameraID)
			if err != nil || row == nil {
				return ""
			}
			return row.Name
		}
	}
	var aiLookup notify.AILookup
	if db != nil {
		aiLookup = func(eventID int64) (notify.AIEventInfo, bool) {
			evt, err := db.GetAIEvent(context.Background(), eventID)
			if err != nil || evt == nil {
				return notify.AIEventInfo{}, false
			}
			return notify.AIEventInfo{
				EventType: evt.EventType,
				Severity:  evt.Severity,
				ClassName: evt.ClassName,
				ZoneName:  evt.ZoneName,
				CameraID:  evt.CameraID,
			}, true
		}
	}

	return notify.NewService(notify.ServiceOptions{
		Bus:         deps.eventBus,
		Sinks:       sinks,
		CameraNamer: nameOf,
		AILookup:    aiLookup,
		Snapshots: notify.Snapshots{
			BaseURL: baseURL,
			APIKey:  cfg.Notifications.APIKey,
		},
	})
}

// snapshotDecoder decodes one hub-IDR access unit for the shared snapshot
// capturer: the pure-Go decoder (internal/codec) runs first and the FFmpeg
// subprocess stays as the per-frame fallback for streams it rejects
// (10-bit, 4:2:2, exotic profiles). When FFmpeg is absent the second call
// just reports ErrFFmpegUnavailable and the capturer's snapshot-URL / 404
// ladder proceeds unchanged. Every attempt is counted (#73) — the
// purego_ok/ffmpeg_ok share per codec is the FFmpeg fallback rate.
type snapshotDecoder struct {
	metrics *metrics.Metrics
}

func (d *snapshotDecoder) decodeAUToJPEG(au [][]byte) ([]byte, error) {
	start := time.Now()
	name := codec.Codec(au)
	// Codec split (#73): HEVC is the slow pure-Go path on ARM — a 1080p IRAP
	// can take ~1.5s, enough to punch through typical 3-5s client timeouts —
	// so when FFmpeg exists it serves HEVC first and the pure-Go decoder
	// becomes the fallback. H.264 keeps pure-Go first (fast, and FFmpeg-free
	// installs keep working).
	hevcFFmpegFirst := name == "h265" && transcoding.LookupFFmpeg() != ""
	if !hevcFFmpegFirst {
		jpegBytes, err := codec.DecodeAUToJPEG(au)
		if err == nil {
			d.metrics.RecordCodecDecode(name, "purego_ok", time.Since(start))
			return jpegBytes, nil
		}
	}
	jpegBytes, err := transcoding.DecodeAUToJPEG(au)
	if err != nil {
		if hevcFFmpegFirst {
			// The subprocess rejected it — give the pure-Go decoder its chance
			// before giving up (a genuinely broken AU fails both, quickly).
			jpegBytes, perr := codec.DecodeAUToJPEG(au)
			if perr == nil {
				d.metrics.RecordCodecDecode(name, "purego_ok", time.Since(start))
				return jpegBytes, nil
			}
		}
		result := "error"
		if errors.Is(err, transcoding.ErrFFmpegUnavailable) {
			result = "unsupported"
		}
		d.metrics.RecordCodecDecode(name, result, time.Since(start))
		return nil, err
	}
	d.metrics.RecordCodecDecode(name, "ffmpeg_ok", time.Since(start))
	return jpegBytes, nil
}
