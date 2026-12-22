package app

// builders_streaming.go — buildAppDeps phase 3: egress streaming managers
// (HLS/WebRTC/FLV/WS), relay, and the ingest/protocol servers (RTMP, WHIP,
// RTSP output, SRT, GB28181 platform + cascade).

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mickeyzzc/gb28181-go/platform"
	gbcascade "github.com/mickeyzzc/gb28181-go/platform/cascade"
	gbsip "github.com/mickeyzzc/gb28181-go/platform/sip"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/flv"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/gb28181"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/hls"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/relay"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/rtmp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/rtsp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/srt"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webrtc"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/whip"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/wsstream"
)

// buildStreamingDeps mutates deps with the streaming/ingest domain and returns
// the two values that intentionally do NOT live in appDeps:
//   - flvMgr: consumed by the stream registry + API wiring only, never a
//     service (FLV has no Stop lifecycle);
//   - gbLibEvents: the gb28181-go library event bus, shared with the GB28181
//     snapshot session manager wired later in the HTTP phase.
//
// The only error path is the GB 35114 security seam (boot-fatal by design).
func buildStreamingDeps(deps *appDeps) (flvMgr *flv.Manager, gbLibEvents *gbsip.EventBus, err error) {
	cfg := deps.cfg
	db := deps.db
	m := deps.metrics
	camMgr := deps.camMgr

	// Step 7: HLS manager
	// HLS is a transient live-stream cache — keep it on the data volume so
	// the recordings volume holds only recordings (and survives root switches).
	hlsDataDir := filepath.Join(cfg.Storage.RootDir, "hls")
	if dd := dataDir(); dd != "" {
		hlsDataDir = filepath.Join(dd, "hls")
	}
	hlsMgr := hls.NewManagerWithOpts(context.Background(), hlsDataDir, cfg.HLS.WriteBufferSize, cfg.HLS.SegmentMaxSizeMB*1024*1024, cfg.HLS.SegmentCount, m)
	// Low-Latency HLS is wired to hls.low_latency (#772): it defaults to on
	// (the SPA's hls.js mounts with lowLatencyMode and native iOS/AVPlayer
	// players consume parts); an explicit `low_latency: false` switches egress
	// to classic segment playlists (H264→MPEG-TS, H265→fMP4) for plain-HLS
	// clients. Takes effect at startup.
	partDur, _ := time.ParseDuration(cfg.HLS.PartMinDuration)
	hlsMgr.SetLowLatency(cfg.HLS.LowLatencyEnabled(), partDur)
	// The stream budget is the global LRU-eviction threshold shared by all
	// HLS consumers (grid tiles on the degrade chain, LiveView, expand,
	// mobile). Config range is validated 1-20 at load (apply_defaults fills
	// the default). Takes effect at startup.
	hlsMgr.SetMaxStreams(cfg.HLS.MaxStreams)
	deps.hlsMgr = hlsMgr

	// Step 7.5: WebRTC manager (H.264 only). ALWAYS constructed (like WebDAV
	// and auto-discover): the enabled gate is checked per WHEP request from the
	// live config, so the Settings toggle applies without a restart, and
	// max_viewers/idle_timeout are updated through the manager's setters.
	{
		idleTimeout, _ := time.ParseDuration(cfg.Streaming.WebRTC.IdleTimeout)
		deps.webrtcMgr = webrtc.NewManager(
			webrtc.WithMaxPeers(cfg.Streaming.WebRTC.MaxViewers),
			webrtc.WithIdleTimeout(idleTimeout),
			webrtc.WithMetrics(m),
			webrtc.WithICEServers(webrtcICEServers(cfg.Streaming.WebRTC.ICEServers)),
		)
		// Per-session teardown anchor for quality=sub WHEP sessions (#513):
		// the handler acquires one sub-stream reference per session (WHEP
		// sessions outlive their HTTP request); this hook releases it when
		// the session is deleted (viewer DELETE, connection-state failure, or
		// the idle watchdog). Main-key sessions carry no suffix and no-op.
		deps.webrtcMgr.SetOnSessionEnd(func(streamKey string) {
			if id, isSub := strings.CutSuffix(streamKey, streamhub.SubStreamKeySuffix); isSub {
				camMgr.ReleaseSubStream(id)
			}
		})
		// Keep viewers across recorder restarts: the watchdog re-resolves the
		// camera's current hub and rebinds instead of evicting (#1169).
		deps.webrtcMgr.SetHubProvider(camMgr.GetHub)
		slog.Info(
			"WebRTC manager initialized",
			"enabled", cfg.Streaming.WebRTC.IsEnabled(),
			"max_viewers", cfg.Streaming.WebRTC.MaxViewers,
			"ice_servers", len(cfg.Streaming.WebRTC.ICEServers),
		)
	}

	// Step 7.6: FLV manager (always constructed for the stream registry + hot
	// toggle via settings PUT; not registered as a service — FLV has no Stop
	// lifecycle).
	flvMgr = flv.NewManager(
		flv.WithMaxViewers(cfg.Streaming.FLV.MaxViewers),
		flv.WithMetrics(m),
	)
	flvEnabled := cfg.Streaming.FLV.Enabled != nil && *cfg.Streaming.FLV.Enabled
	flvMgr.SetEnabled(flvEnabled)
	if flvEnabled {
		slog.Info("FLV manager initialized", "max_viewers", cfg.Streaming.FLV.MaxViewers)
	}

	// Step 7.7: WebSocket stream manager (always available)
	wsMgr := wsstream.NewManager(
		wsstream.WithMaxViewers(cfg.WebSocket.MaxViewers),
		wsstream.WithWriteBufSize(cfg.WebSocket.WriteBufSize),
		wsstream.WithIdleTimeout(cfg.WebSocket.IdleTimeout),
		wsstream.WithMetrics(m),
	)
	slog.Info("WebSocket stream manager initialized", "max_viewers", cfg.WebSocket.MaxViewers, "write_buf_size", cfg.WebSocket.WriteBufSize, "idle_timeout", cfg.WebSocket.IdleTimeout)
	deps.wsMgr = wsMgr

	// Step 7.6b: Relay (push-out) manager. Always constructed when cameras may
	// have push_targets — it's nil-safe and only runs goroutines for cameras
	// that actually have enabled targets. Wired to the camera manager so Add/
	// Update/Remove reconcile targets automatically.
	relayMgr := relay.NewManager(camMgr.GetHub, camMgr.GetSPS)
	// Codec info (video VPS/SPS/PPS + audio params) for relay targets — the
	// H.265 passthrough policy (#433) needs the VPS alongside SPS/PPS, and
	// audio-aware targets use the audio fields.
	relayMgr.SetCodecInfoProvider(camMgr.GetCodecInfo)
	relayMgr.SetMetrics(deps.metrics)
	camMgr.SetRelayManager(relayMgr)

	// Step 7.6c: sub-stream recycle callback (#513). When the on-demand
	// puller for a camera is torn down (idle/failed/camera lifecycle), drop
	// the egress entries registered under the camera's "/sub" key so stale
	// entries don't sit subscribed to a dead hub. The hub comparison gates a
	// race where a new viewer re-acquires and rebinds the entry between the
	// recycle decision and this callback — an entry already on a FRESH hub
	// belongs to the new pull generation and must survive. WS/FLV
	// unregister their own hub consumers; the HLS entry does not track its
	// hub consumer ID, so it is unsubscribed explicitly here. WHEP sessions
	// ride the same gate: their hub subscription is dropped so a new viewer
	// re-registers on the fresh pull (existing sessions idle-timeout).
	if subMgr := camMgr.SubStreams(); subMgr != nil {
		subMgr.SetOnRecycle(func(cameraID string, recycledHub *streamhub.StreamHub) {
			key := cameraID + streamhub.SubStreamKeySuffix
			if wsMgr.ActiveHub(key) == recycledHub {
				wsMgr.UnregisterStream(key)
			}
			if flvMgr != nil && flvMgr.ActiveHub(key) == recycledHub {
				flvMgr.UnregisterStream(key)
			}
			if hlsMgr.ActiveHub(key) == recycledHub {
				hlsMgr.StopStream(key)
				recycledHub.Unsubscribe("hls")
			}
			if deps.webrtcMgr != nil && deps.webrtcMgr.RegisteredHub(key) == recycledHub {
				deps.webrtcMgr.UnregisterStream(key)
			}
		})
	}

	// Wire transcoding dependencies for relay targets (H.265→H.264 transcode).
	// These must be set before Start so targets can resolve presets and hardware caps.
	relayFFmpegPath := cfg.Transcoding.FFmpegPath
	relayHwCap := transcoding.ProbeHardwareCapabilities(relayFFmpegPath)
	slog.Info(
		"relay: hardware capabilities",
		"arch", relayHwCap.Arch,
		"h264_encoder", relayHwCap.H264EncoderType,
		"ffmpeg_available", relayHwCap.FFmpegAvailable,
	)

	// Warn about software-only encoding on ARM (H.265→H.264 transcode will be slow).
	if (relayHwCap.Arch == "arm" || relayHwCap.Arch == "arm64") &&
		relayHwCap.H264EncoderType == transcoding.EncoderSoftware {
		slog.Warn("relay: ARM architecture with software-only H.264 encoder — H.265→H.264 transcode will be very slow",
			"arch", relayHwCap.Arch)
	}
	relayMgr.SetFFmpegPath(relayFFmpegPath)
	relayMgr.SetHardwareCap(relayHwCap)
	// Wire the source-codec resolver so push targets fail fast on MJPEG/JPEG
	// sources instead of engaging the H.265 transcode path that can never
	// decode them (#423).
	relayMgr.SetSourceCodecProvider(camMgr.GetSourceCodec)
	// Wire the source-URL resolver used by FFmpeg relay mode. Without this,
	// connectViaFFmpeg() sees an empty provider, cannot resolve the camera's
	// RTSP URL, and returns errPermanent on every retry (the 'permanent relay
	// error (no retry)' log spam). Native (gortmplib) relay is unaffected — it
	// subscribes to the StreamHub directly and never needs the source URL.
	relayMgr.SetStreamURLProvider(camMgr.GetStreamURL)

	// Load optional relay preset overrides from deploy/relay-presets.yaml.
	// Falls back to built-in defaults on any error (missing file, invalid YAML).
	relayPresets := relay.NewPresetRegistry()
	if err := relayPresets.Load("deploy/relay-presets.yaml"); err != nil {
		slog.Warn("relay: cannot load preset overrides, using built-in defaults", "error", err)
	}
	relayMgr.SetPresetRegistry(relayPresets)
	deps.relayMgr = relayMgr

	// Step 7.7: RTMP server (optional)
	// Hot-rebuild hooks (settings PUT): stop → rebuild → start on hook-owned
	// contexts. A port rebind drops in-flight publisher/puller connections —
	// publish clients auto-retry. SRT starts without a context (own
	// goroutines), so it needs no cancel slot.
	deps.onRTMPChanged = func() error {
		if deps.rtmpServer != nil {
			if deps.rtmpCancel != nil {
				deps.rtmpCancel()
				deps.rtmpCancel = nil
			}
			if err := deps.rtmpServer.Stop(); err != nil {
				slog.Warn("rtmp stop (hot rebuild)", "error", err)
			}
			deps.rtmpServer = nil
		}
		if cfg.RTMP.Enabled == nil || !*cfg.RTMP.Enabled {
			return nil
		}
		srv := buildRTMPServer(cfg, camMgr)
		ctx, cancel := context.WithCancel(context.Background())
		deps.rtmpServer = srv
		deps.rtmpCancel = cancel
		go func() {
			if err := srv.Start(ctx); err != nil {
				slog.Error("rtmp (hot restart)", "error", err)
			}
		}()
		return nil
	}
	if cfg.RTMP.Enabled != nil && *cfg.RTMP.Enabled {
		deps.rtmpServer = buildRTMPServer(cfg, camMgr)
		slog.Info("RTMP server configured", "port", cfg.RTMP.Port)
	}

	// Step 7.7b: WHIP push-in ingest over the main HTTP listener (#369).
	// Mirrors the RTMP wiring: stream key → camera, same IngestRecorder
	// lifecycle hooks. Opus audio reaches the recorder via SetAudioFormat +
	// WriteAudio (SRT/RTMP have no audio path today).
	if cfg.WHIP.Enabled != nil && *cfg.WHIP.Enabled {
		deps.whipServer = whip.NewServer(
			camMgr.ResolveWHIPKey,
			camMgr.GetOrCreateHub,
			func(cameraID string, _ *streamhub.StreamHub) {
				if ar := camMgr.GetAudioPushRecorder(cameraID); ar != nil {
					ar.PushConnected()
					return
				}
				if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
					ir.WriteConnected()
				}
			},
			func(cameraID string) {
				if ar := camMgr.GetAudioPushRecorder(cameraID); ar != nil {
					ar.PushDisconnected()
					return
				}
				if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
					ir.OnDisconnect()
				}
			},
			nil,
		)
		deps.whipServer.NALUProvider = func(cameraID string) whip.NALUCallback {
			ir := camMgr.GetIngestRecorder(cameraID)
			if ir == nil {
				return nil
			}
			return func(au [][]byte, ptsTicks int64, isIDR bool) {
				ir.WriteNALU(au, ptsTicks, isIDR)
			}
		}
		deps.whipServer.AudioFormatter = func(cameraID string, codec string, sampleRate, channels int) {
			// WHIP microphone (v43): arm the push-mode AudioRecorder's codec
			// snapshot so its segments mux with the right track config.
			if ar := camMgr.GetAudioPushRecorder(cameraID); ar != nil {
				ar.ArmPushFormat(codec, sampleRate, channels)
				return
			}
			if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
				ir.SetAudioFormat(codec, sampleRate, channels)
			}
		}
		deps.whipServer.AudioProvider = func(cameraID string) whip.AudioCallback {
			if ar := camMgr.GetAudioPushRecorder(cameraID); ar != nil {
				return func(codec string, ptsTicks int64, data []byte, dur time.Duration) {
					ar.WritePushAU(data)
				}
			}
			ir := camMgr.GetIngestRecorder(cameraID)
			if ir == nil {
				return nil
			}
			return func(codec string, ptsTicks int64, data []byte, dur time.Duration) {
				ir.WriteAudio(codec, ptsTicks, data, dur)
			}
		}
		slog.Info("WHIP ingest endpoint enabled", "path", "/whip/{streamKey}")
	}

	// Step 7.7c: RTSP output server (#522/#499) — serves
	// rtsp://<host>:<port>/<camera_id> pull URLs for third-party platforms.
	// Enabled by default; a bind failure only logs (see register.go).
	deps.onRTSPOutputChanged = func() error {
		if deps.rtspServer != nil {
			if deps.rtspOutCancel != nil {
				deps.rtspOutCancel()
				deps.rtspOutCancel = nil
			}
			if err := deps.rtspServer.Stop(); err != nil {
				slog.Warn("rtsp-out stop (hot rebuild)", "error", err)
			}
			deps.rtspServer = nil
		}
		if cfg.Server.RTSP.Enabled == nil || !*cfg.Server.RTSP.Enabled {
			return nil
		}
		srv := buildRTSPOutServer(cfg, camMgr)
		ctx, cancel := context.WithCancel(context.Background())
		deps.rtspServer = srv
		deps.rtspOutCancel = cancel
		go func() {
			if err := srv.Start(ctx); err != nil {
				slog.Error("rtsp-out (hot restart)", "error", err)
			}
		}()
		return nil
	}
	if cfg.Server.RTSP.Enabled != nil && *cfg.Server.RTSP.Enabled {
		deps.rtspServer = buildRTSPOutServer(cfg, camMgr)
		slog.Info("RTSP output server configured", "port", cfg.Server.RTSP.Port,
			"auth", cfg.Server.RTSP.Username != "" || cfg.Server.RTSP.Password != "")
	}

	// Step 7.8: SRT listener (optional) — hot-rebuild hook, same shape as
	// RTMP. The stream-table merge into cfg.SRT.Streams is idempotent (the
	// lookup updates in place), so re-running the factory on apply is safe.
	deps.onSRTChanged = func() error {
		if deps.srtListener != nil {
			if err := deps.srtListener.Stop(); err != nil {
				slog.Warn("srt stop (hot rebuild)", "error", err)
			}
			deps.srtListener = nil
		}
		if cfg.SRT.Enabled == nil || !*cfg.SRT.Enabled {
			return nil
		}
		deps.srtListener = buildSRTListener(cfg, camMgr)
		go func() {
			if err := deps.srtListener.Start(); err != nil {
				slog.Error("srt (hot restart)", "error", err)
			}
		}()
		if err := deps.srtListener.StartCallers(); err != nil {
			slog.Error("srt callers (hot restart)", "error", err)
		}
		return nil
	}
	if cfg.SRT.Enabled != nil && *cfg.SRT.Enabled {
		deps.srtListener = buildSRTListener(cfg, camMgr)
		slog.Info("SRT listener configured", "port", cfg.SRT.Port)
	}
	// Step 7.9: GB28181 SIP platform server (optional). Constructed after the
	// ingest listeners (SRT) and before cleanup; registered as the "gb28181"
	// service between srt and ws. The DeviceManager heartbeat checker is owned
	// by the SIP server's service lifecycle.
	if cfg.GB28181.Enabled {
		devMgr, sessMgr, srv, uplinks, evBus, err := buildGB28181Stack(deps)
		if err != nil {
			return nil, nil, err
		}
		deps.gb28181DevMgr = devMgr
		deps.gb28181SessionMgr = sessMgr
		deps.gb28181Server = srv
		deps.talkUplinks = uplinks
		gbLibEvents = evBus
	}

	// Step 7.95: GB28181 cascade client (optional, #364). The NVR registers
	// to the configured upper platform as a lower-level device; cameras are
	// aggregated into its catalog and forwarded (PS mux) on INVITE.
	if cfg.GB28181Cascade.Enabled {
		deps.gb28181Cascade = gbcascade.New(gb28181.CascadeConfig(cfg.GB28181Cascade), camera.NewCascadeSource(camMgr, db), gb28181.NewCascadeStore(db))
		deps.gb28181Cascade.SetSegmentParser(gb28181.SegmentParser())
		deps.gb28181Cascade.SetSubStreamAcquirer(camera.NewCascadeSubAcquirer(camMgr))
		// Multi-level cascade (#451): an upper INVITE for a not-currently-
		// recording GB child camera starts a bounded on-demand local INVITE.
		deps.gb28181Cascade.SetHubActivator(camera.NewCascadeHubActivator(camMgr))
		slog.Info("GB28181 cascade client configured",
			"upper", cfg.GB28181Cascade.ServerAddr, "device", cfg.GB28181Cascade.LocalDeviceID)
	}

	return flvMgr, gbLibEvents, nil
}

// buildGB28181Stack constructs the GB28181 platform SIP stack from live config
// (shared by boot wiring and the settings PUT hot-rebuild hook). Does not bind
// sockets yet — Start(ctx) performs the bind.
func buildGB28181Stack(deps *appDeps) (*platform.DeviceManager, *platform.SessionManager, *gbsip.Server, *gb28181.TalkUplinkRegistry, *gbsip.EventBus, error) {
	cfg := deps.cfg
	db := deps.db
	if len(cfg.GB28181.AllowedDeviceIDs) == 0 {
		slog.Warn("gb28181: allowed_device_ids 未配置——知晓共享口令的任意设备均可注册;列出设备 ID 以限制接入 / allowed_device_ids is empty: any device holding the shared password can register")
	}
	heartbeatInterval, err := time.ParseDuration(cfg.GB28181.HeartbeatInterval)
	if err != nil {
		heartbeatInterval = platform.DefaultHeartbeatInterval
	}
	devMgr := platform.NewDeviceManager(heartbeatInterval)
	sessionMgr := newGB28181SessionManager(cfg.GB28181)
	sipCfg := gb28181.SIPConfig(cfg.GB28181)
	// GB 35114 A-level seam (#707): no-op in default builds, wires the
	// SM2 REGISTER authenticator under -tags gb35114. Fails fast when the
	// section is enabled but the certificates don't load.
	if err := gb28181.ApplySecurity35114(&sipCfg, cfg.GB28181); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	srv := gbsip.NewServer(sipCfg, devMgr, sessionMgr, gb28181.NewDeviceStore(db))
	devMgr.SetOfflineCallback(func(id string) {
		if err := db.MarkDeviceOffline(context.Background(), id); err != nil {
			slog.Warn("gb28181: failed to mark device offline in DB", "device", id, "error", err)
		}
		// Tear down the device's media sessions and flip its cameras'
		// recorders to Reconnecting (they recover on the next re-REGISTER).
		srv.OnDeviceOffline(id)
	})
	// GB35114 B/C observability (#1079): AU-signature failures land in
	// the metrics registry and a rate-limited tamper warning.
	srv.SetMetricsHooks(gb28181.NewMetricsBridge(deps.metrics.GB35114AUVerifyFailures))
	// Return audio (#341 full duplex): the uplink hook must be wired
	// before serving — the library captures it per session at StartTalk.
	uplinks := gb28181.NewTalkUplinkRegistry()
	uplinks.Attach(srv)
	// Alarm notifications surface on the event bus (SSE /api/events).
	gbLibEvents := gb28181.NewEventBridge(deps.eventBus)
	srv.SetEventBus(gbLibEvents)
	slog.Info("GB28181 SIP server configured", "sip_listen", cfg.GB28181.SIPListen)
	return devMgr, sessionMgr, srv, uplinks, gbLibEvents, nil
}

// stopGB28181Locked tears down the running GB28181 SIP server, media sessions,
// and snapshot session sweeper cleanly. Caller must hold deps.gbMu.
func stopGB28181Locked(deps *appDeps) {
	if deps.gb28181Server != nil {
		// BYE active dialogs FIRST (while the SIP stack is still up)
		// so single-stream devices release their dialog, resume
		// re-registering, and stop streaming into recycled ports.
		deps.gb28181Server.ByeAllSessions()
		_ = deps.gb28181Server.Stop()
		deps.gb28181Server = nil
	}
	if deps.gbCancel != nil {
		deps.gbCancel()
		deps.gbCancel = nil
	}
	if deps.gb28181SessionMgr != nil {
		// Reap all media sessions (UDP sockets, receiver goroutines,
		// port pool) before rebind or exit.
		deps.gb28181SessionMgr.StopAll()
		deps.gb28181SessionMgr = nil
	}
	if deps.gbSnapMgr != nil {
		deps.gbSnapMgr.Stop()
		deps.gbSnapMgr = nil
	}
	deps.gb28181DevMgr = nil
	deps.talkUplinks = nil
	deps.gbPTZ = nil
}

// newGB28181SessionManager builds the media SessionManager from config. The
// port pool is parsed from PortRange ("start-end"); on parse failure the
// default pool 30000-30050 is used (config validation already rejects bad
// ranges, so this is defensive only).
func newGB28181SessionManager(cfg config.GB28181ServerConfig) *platform.SessionManager {
	start, end := uint16(30000), uint16(30050)
	if parts := strings.SplitN(cfg.PortRange, "-", 2); len(parts) == 2 {
		if s, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
			start = uint16(s)
		}
		if e, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
			end = uint16(e)
		}
	}
	return platform.NewSessionManager(platform.NewPortManager(start, end), cfg.ServerID)
}

// armGB28181StallWatchdog arms the session stall supervisor from
// gb28181.stall_watchdog (ApplyDefaults fills "90s"; an explicit "off" or a
// non-positive duration keeps it disarmed). Wedged sessions — RTP arriving
// while the demuxer produces nothing — are recycled BYE-first by the
// library, then re-invited immediately through the SIP server. The check
// cadence derives from the window (quarter, clamped to 5s–60s) instead of
// being a second knob.
func armGB28181StallWatchdog(deps *appDeps) {
	if deps.gb28181SessionMgr == nil {
		return
	}
	window, err := time.ParseDuration(strings.TrimSpace(deps.cfg.GB28181.StallWatchdog))
	if err != nil || window <= 0 {
		return
	}
	checkEvery := window / 4
	if checkEvery < 5*time.Second {
		checkEvery = 5 * time.Second
	} else if checkEvery > 60*time.Second {
		checkEvery = 60 * time.Second
	}
	sessionMgr := deps.gb28181SessionMgr
	inviter := deps.gb28181Server
	camMgr := deps.camMgr
	sessionMgr.SetStallWatchdog(checkEvery, window, func(channelID string) {
		// Resolve by channel scan, not the "gb-<channelID>" ID convention —
		// manually created GB cameras must re-invite too.
		cfg, ok := camMgr.GB28181CameraConfigByChannelID(channelID)
		if !ok || cfg.GB28181.DeviceID == "" {
			slog.Warn("gb28181: stall recycle: no bound camera — auto-INVITE on next REGISTER still applies",
				"channel_id", channelID)
			return
		}
		if err := inviter.InviteChannel(cfg.GB28181.DeviceID, channelID); err != nil {
			slog.Warn("gb28181: stall recycle: immediate re-INVITE failed — auto-INVITE on next REGISTER still applies",
				"channel_id", channelID, "error", err)
		}
	})
	slog.Info("gb28181: session stall watchdog armed",
		"stall_window", window, "check_every", checkEvery)
}

// buildRTMPServer maps the RTMP config onto the ingest server (shared by the
// boot construction and the settings PUT hot-rebuild hook): stream-key
// resolution, hub ownership, ingest recorder lifecycle and codec syncing are
// all wired against the live camera manager.
func buildRTMPServer(cfg *config.Config, camMgr *camera.CameraManager) *rtmp.Server {
	srv := rtmp.NewServer(
		rtmp.Config{Addr: fmt.Sprintf(":%d", cfg.RTMP.Port)},
		// StreamKeyResolver: LIVE lookup (reflects cameras added at runtime,
		// not just those present at startup).
		camMgr.ResolveStreamKey,
		// CameraHubProvider: hand the publisher the SAME hub the recorder owns.
		camMgr.GetOrCreateHub,
		// OnPublisherConnect: mark the IngestRecorder as streaming.
		func(cameraID string, _ *streamhub.StreamHub) {
			if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
				ir.WriteConnected()
			}
		},
		// OnPublisherDisconnect: close in-flight segment, return to Idle.
		func(cameraID string) {
			if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
				ir.OnDisconnect()
			}
		},
	)
	// NALUProvider: forward each access unit to the IngestRecorder for MP4 recording.
	srv.NALUProvider = func(cameraID string) rtmp.NALUCallback {
		ir := camMgr.GetIngestRecorder(cameraID)
		if ir == nil {
			return nil
		}
		return func(au [][]byte, ptsTicks int64, isIDR bool) {
			ir.WriteNALU(au, ptsTicks, isIDR)
		}
	}
	// CodecSink: keep the camera entry's encoding in sync with what the
	// publisher actually sends (auto-detect first, manual config as
	// fallback) — a stale annotation sends the player down an unplayable
	// protocol path. Two destinations: the IngestRecorder's runtime codec
	// (what CodecParams()/resolveEncoding serve, effective immediately)
	// and the persisted config+DB (what survives restarts).
	srv.CodecSink = func(cameraID, encoding string) {
		if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
			ir.SetObservedCodec(encoding)
		}
		camMgr.SyncIngestEncoding(cameraID, encoding)
	}
	return srv
}

// buildSRTListener maps the SRT config plus the camera manager's per-camera
// push params onto the listener (shared by boot and the hot-rebuild hook).
func buildSRTListener(cfg *config.Config, camMgr *camera.CameraManager) *srt.Listener {
	// Merge per-camera SRT push params into cfg.SRT.Streams so the listener's
	// passphrase/streamid lookup covers both configuration styles.
	for _, sc := range camMgr.SRTStreamConfigs() {
		found := false
		for i := range cfg.SRT.Streams {
			if cfg.SRT.Streams[i].CameraID == sc.CameraID {
				if sc.Passphrase != "" {
					cfg.SRT.Streams[i].Passphrase = sc.Passphrase
				}
				if sc.StreamID != "" {
					cfg.SRT.Streams[i].StreamID = sc.StreamID
				}
				found = true
				break
			}
		}
		if !found {
			cfg.SRT.Streams = append(cfg.SRT.Streams, sc)
		}
	}
	l := srt.NewListener(cfg.SRT)
	l.HubProvider = camMgr.GetOrCreateHub
	l.OnConnect = func(cameraID string, _ *streamhub.StreamHub) {
		if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
			ir.WriteConnected()
		}
	}
	l.OnDisconnect = func(cameraID string) {
		if ir := camMgr.GetIngestRecorder(cameraID); ir != nil {
			ir.OnDisconnect()
		}
	}
	l.NALUProvider = func(cameraID string) func(au [][]byte, ptsTicks int64, isIDR bool) {
		ir := camMgr.GetIngestRecorder(cameraID)
		if ir == nil {
			return nil
		}
		return func(au [][]byte, ptsTicks int64, isIDR bool) {
			ir.WriteNALU(au, ptsTicks, isIDR)
		}
	}
	return l
}

// buildRTSPOutServer maps the RTSP-output config onto the egress server
// (shared by boot and the hot-rebuild hook).
func buildRTSPOutServer(cfg *config.Config, camMgr *camera.CameraManager) *rtsp.Server {
	return rtsp.NewServer(
		rtsp.Config{
			Addr:     config.ListenAddr(cfg.Server.RTSP.Port),
			Username: cfg.Server.RTSP.Username,
			Password: cfg.Server.RTSP.Password,
		},
		rtspStreamProvider(camMgr),
	)
}
