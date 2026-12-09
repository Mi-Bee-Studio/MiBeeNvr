package webrtc

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"

	"github.com/google/uuid"
	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/frametrace"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model/nalutil"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
)

var logger = slogx.Component("webrtc-manager")

const (
	defaultMaxPeers       = 2
	defaultIdleTimeout    = 60 * time.Second
	defaultFrameBufSize   = 100
	defaultAudioBufSize   = 50
	defaultFPS            = 30
	h264ClockRate         = 90000
	g711ClockRate         = 8000
	opusClockRate         = 48000
	highDropRateThreshold = 0.20                  // 20% — trigger frame skipping
	lowDropRateThreshold  = 0.05                  // 5% — restore full frame rate
	defaultAudioFrameDur  = 20 * time.Millisecond // typical G.711/Opus frame
	// disconnectGrace keeps a WHEP session through a transient ICE
	// "disconnected" state before treating it as terminal (#1169). Pion can
	// recover a disconnected pair; an immediate Close prevents that.
	disconnectGrace = 10 * time.Second
)

// Manager manages WebRTC WHEP sessions for camera streaming.
// H.264 video with optional G.711 (PCMU/PCMA) or Opus audio — the WebRTC
// mandatory codecs, passed through with zero transcoding. AAC cameras stay
// video-only (AAC is not a WebRTC codec; those keep the separate audio WS).
type Manager struct {
	mu            sync.RWMutex
	peers         map[string]*peerEntry       // sessionID -> entry
	camPeers      map[string][]string         // streamKey -> []sessionID (main key or camID+"/sub")
	hubSubs       map[string]*hubSubscription // streamKey -> subscription info
	streamProfile map[string]string           // streamKey → H.264 fmtp variant (fmtpForProfile)
	audioCfgs     map[string]audioConfig      // camID → negotiated audio (absent = video-only; main key only)
	stopped       bool
	api           *webrtc.API
	maxPeers      int
	idleTimeout   time.Duration
	frameBufSize  int
	audioBufSize  int
	iceServers    []webrtc.ICEServer // STUN/TURN servers for cross-network ICE; nil = LAN-only
	drainWg       sync.WaitGroup     // tracks RTCP drain goroutines for clean shutdown
	mets          *metrics.Metrics
	// onSessionEnd (set once at wiring time) fires after a WHEP session was
	// deleted, with the session's stream key. The app layer uses it to drop
	// the sub-stream puller reference acquired for that session (#513) —
	// WHEP sessions outlive their creating HTTP request, so this is the only
	// reliable per-session release anchor.
	onSessionEnd func(streamKey string)
	// hubProvider resolves the camera's CURRENT StreamHub. It lets the idle
	// watchdog tell "the source was replaced by a recorder restart" (rebind and
	// keep the session) from "the source is dead" (evict). Nil = no rebinding.
	hubProvider func(cameraID string) *streamhub.StreamHub
}

// audioConfig is the per-camera audio wire format for WHEP tracks (#372).
type audioConfig struct {
	codec     string // "pcmu", "pcma", "opus"
	clockRate int    // RTP clock: 8000 (G.711) / 48000 (Opus)
	sampleHz  int    // source sample rate (informational)
	channels  int
}

// audioCapability maps a negotiated audio config to the pion track capability.
func (a audioConfig) capability() webrtc.RTPCodecCapability {
	codecCap := webrtc.RTPCodecCapability{ClockRate: uint32(a.clockRate)}
	switch a.codec {
	case "pcmu":
		codecCap.MimeType = webrtc.MimeTypePCMU
	case "pcma":
		codecCap.MimeType = webrtc.MimeTypePCMA
	case "opus":
		codecCap.MimeType = webrtc.MimeTypeOpus
		// Matches the conventional browser-offered Opus fmtp; pion requires
		// the capability to be one of the registered variants.
		codecCap.SDPFmtpLine = "minptime=10;useinbandfec=1"
	}
	return codecCap
}

// hubSubscription tracks a StreamHub subscription for a camera.
type hubSubscription struct {
	hub             *streamhub.StreamHub
	subID           string
	audioSubscribed bool // SetAudioInfo ran against this hub instance
}

// ManagerOption configures a Manager.
type ManagerOption func(*Manager)

// WithMaxPeers sets the maximum number of concurrent WHEP peers per camera.
func WithMaxPeers(n int) ManagerOption {
	return func(m *Manager) {
		if n > 0 {
			m.maxPeers = n
		}
	}
}

// WithIdleTimeout sets the idle timeout for WHEP sessions.
func WithIdleTimeout(d time.Duration) ManagerOption {
	return func(m *Manager) {
		if d > 0 {
			m.idleTimeout = d
		}
	}
}

// withFrameBufSize sets the per-peer frame buffer size.
func withFrameBufSize(n int) ManagerOption {
	return func(m *Manager) {
		if n > 0 {
			m.frameBufSize = n
		}
	}
}

// WithMetrics sets the Prometheus metrics collector.
func WithMetrics(m *metrics.Metrics) ManagerOption {
	return func(mgr *Manager) {
		mgr.mets = m
	}
}

// WithICEServers sets STUN/TURN servers used when creating PeerConnections.
// This enables cross-network (WAN/4G/remote WiFi) WHEP access. Leave empty for
// LAN-only deployments (preserves the legacy behavior).
func WithICEServers(servers []webrtc.ICEServer) ManagerOption {
	return func(m *Manager) {
		m.iceServers = servers
	}
}

// SetMaxPeers updates the per-camera WHEP viewer cap at runtime (Settings
// PUT). Ignored when n <= 0 to preserve the default.
func (m *Manager) SetMaxPeers(n int) {
	if n <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxPeers = n
}

// MaxPeers reports the current per-camera viewer cap.
func (m *Manager) MaxPeers() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.maxPeers
}

// SetIdleTimeout updates the idle eviction timeout at runtime. Running
// watchdogs read it on every tick, so existing sessions adopt it too.
func (m *Manager) SetIdleTimeout(d time.Duration) {
	if d <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.idleTimeout = d
}

// IdleTimeout reports the current idle eviction timeout.
func (m *Manager) IdleTimeout() time.Duration {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.idleTimeout
}

// NewManager creates a new WebRTC Manager with H.264 video-only support.
func NewManager(opts ...ManagerOption) *Manager {
	mediaEngine := &webrtc.MediaEngine{}
	// Register the common H.264 profiles (the same set go2rtc/MediaMTX
	// offer): browsers answer with the variant they can decode, and the
	// per-camera track is created with the variant matching the ACTUAL
	// stream profile. Registering only Constrained Baseline (42001f)
	// black-screened every High-profile camera (e.g. GB28181 cascades,
	// profile 0x64 level 4.0): the answer locked the decoder to Baseline
	// and every frame was silently rejected.
	h264Profiles := []string{
		"level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f",
		"level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
		"level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f",
		"level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=640028",
		"level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=640c1f",
	}
	for i, fmtp := range h264Profiles {
		if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:    webrtc.MimeTypeH264,
				ClockRate:   h264ClockRate,
				SDPFmtpLine: fmtp,
			},
			PayloadType: webrtc.PayloadType(96 + i),
		}, webrtc.RTPCodecTypeVideo); err != nil {
			logger.Error("failed to register H264 codec", "fmtp", fmtp, "error", err)
		}
	}

	// Audio codecs for WHEP muxing (#372) — all WebRTC mandatory codecs, so
	// the NVR passes raw hub bytes through with zero transcoding. Static
	// payload types for G.711, the conventional 111 for Opus. Opus must be
	// registered as stereo (2 channels) per RFC 7587 / browser convention.
	audioCodecs := []struct {
		cap webrtc.RTPCodecCapability
		pt  webrtc.PayloadType
	}{
		{webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: g711ClockRate, Channels: 1}, 0},
		{webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMA, ClockRate: g711ClockRate, Channels: 1}, 8},
		{webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: opusClockRate, Channels: 2}, 111},
	}
	for _, ac := range audioCodecs {
		if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: ac.cap,
			PayloadType:        ac.pt,
		}, webrtc.RTPCodecTypeAudio); err != nil {
			logger.Error("failed to register audio codec", "mime", ac.cap.MimeType, "error", err)
		}
	}

	interceptorRegistry := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(mediaEngine, interceptorRegistry); err != nil {
		logger.Error("failed to register default interceptors", "error", err)
	}

	api := webrtc.NewAPI(
		webrtc.WithMediaEngine(mediaEngine),
		webrtc.WithInterceptorRegistry(interceptorRegistry),
	)

	m := &Manager{
		peers:         make(map[string]*peerEntry),
		camPeers:      make(map[string][]string),
		hubSubs:       make(map[string]*hubSubscription),
		streamProfile: make(map[string]string),
		audioCfgs:     make(map[string]audioConfig),
		api:           api,
		maxPeers:      defaultMaxPeers,
		idleTimeout:   defaultIdleTimeout,
		frameBufSize:  defaultFrameBufSize,
		audioBufSize:  defaultAudioBufSize,
	}

	for _, opt := range opts {
		opt(m)
	}

	return m
}

// CanHandle returns true if the codec format is supported for WebRTC streaming.
// Only H.264 is supported (no H.265, no MJPEG).
func (m *Manager) CanHandle(codec model.Format) bool {
	return codec == model.FormatH264
}

// RegisterStream subscribes to a StreamHub for live frames. key is normally
// the camera ID (main stream) but may carry the sub-stream suffix
// (camID+streamhub.SubStreamKeySuffix) when the api handler serves quality=sub —
// main and sub entries then coexist as independent buckets. If hub is nil,
// this is a no-op. Safe to call multiple times for the same key.
// sps (optional, the stream's codec params) selects the H.264 profile
// variant offered for this stream's track — see NewManager's codec list.
func (m *Manager) RegisterStream(key string, hub *streamhub.StreamHub, sps []byte) {
	if hub == nil {
		return
	}
	m.mu.Lock()
	m.streamProfile[key] = fmtpForProfile(sps)
	if sub, ok := m.hubSubs[key]; ok {
		if sub.hub == hub {
			m.mu.Unlock()
			return // already registered on this hub
		}
		m.mu.Unlock()
		// The GB session was recycled (or the recorder restarted) and handed
		// out a NEW hub — resubscribe, or every viewer stays fed by the dead
		// one (frozen video until a page reload re-registers).
		sub.hub.Unsubscribe(sub.subID)
		m.mu.Lock()
	}
	subID := "webrtc-" + key
	_ = hub.Subscribe(subID, func(pts int64, au [][]byte) {
		m.WriteH264(key, pts, au)
	})
	m.hubSubs[key] = &hubSubscription{hub: hub, subID: subID}
	m.mu.Unlock()
	logger.Info("WebRTC stream registered", "stream_key", key)
}

// RegisteredHub returns the StreamHub a stream key is currently subscribed to,
// or nil when the key has no registration. Callers use it to detect a stale
// hub (recycled sub-stream puller) before unregistering (#513).
func (m *Manager) RegisteredHub(key string) *streamhub.StreamHub {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if sub, ok := m.hubSubs[key]; ok {
		return sub.hub
	}
	return nil
}

// SetAudioInfo configures the audio track offered for a camera's WHEP
// sessions (#372). Must be called after RegisterStream. codec is the
// recorder's audio codec ("g711", "opus", ...); muLaw selects PCMU vs PCMA
// for G.711. AAC is not a WebRTC codec — it returns without configuring
// (those cameras keep the separate audio-WS path).
func (m *Manager) SetAudioInfo(camID string, codec string, muLaw bool, sampleRate, channels int) error {
	var cfg audioConfig
	switch codec {
	case "g711":
		cfg = audioConfig{codec: "pcmu", clockRate: g711ClockRate, sampleHz: sampleRate, channels: 1}
		if !muLaw {
			cfg.codec = "pcma"
		}
	case "opus":
		cfg = audioConfig{codec: "opus", clockRate: opusClockRate, sampleHz: sampleRate, channels: channels}
	default:
		// AAC and unknown codecs: leave video-only. No error — callers treat
		// audio setup as best-effort.
		return nil
	}

	m.mu.Lock()
	m.audioCfgs[camID] = cfg
	sub, hasSub := m.hubSubs[camID]
	needSubscribe := hasSub && sub != nil && !sub.audioSubscribed
	if needSubscribe {
		sub.audioSubscribed = true
	}
	m.mu.Unlock()
	if !hasSub {
		return fmt.Errorf("webrtc: SetAudioInfo before RegisterStream (camera %s)", camID)
	}
	if !needSubscribe {
		return nil // already subscribed on this hub (codec update only)
	}

	// Idempotent: the subscription fan-outs to every peer entry, so a single
	// audio subscription per camera is enough regardless of peer count.
	audioSubID := "webrtc-audio-" + camID
	if err := sub.hub.SubscribeAudio(audioSubID, func(pts int64, audioCodec model.AudioCodec, data []byte) {
		m.WriteAudio(camID, pts, data)
	}); err != nil {
		return fmt.Errorf("webrtc: subscribe audio: %w", err)
	}
	logger.Info("WebRTC audio configured", "camera_id", camID, "codec", cfg.codec, "sample_rate", sampleRate, "channels", cfg.channels)
	return nil
}

// fmtpForProfile maps a recorder SPS to the H.264 SDP fmtp line matching
// its profile: High-family (profile_idc 100/110/122/244) offers 640028,
// everything else stays on Constrained Baseline 42001f. The variant must be
// one of the codecs registered in NewManager (answers bind by exact fmtp).
func fmtpForProfile(sps []byte) string {
	const base = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id="
	if len(sps) >= 4 {
		switch sps[1] {
		case 100, 110, 122, 244:
			return base + "640028"
		}
	}
	return base + "42001f"
}

// UnregisterStream unsubscribes from the StreamHub registered under key.
func (m *Manager) UnregisterStream(key string) {
	m.mu.Lock()
	sub, ok := m.hubSubs[key]
	if ok {
		delete(m.hubSubs, key)
	}
	delete(m.audioCfgs, key)
	m.mu.Unlock()
	if ok {
		sub.hub.Unsubscribe(sub.subID)
		sub.hub.UnsubscribeAudio("webrtc-audio-" + key)
		logger.Info("WebRTC stream unregistered", "stream_key", key)
	}
}

// WriteAudio queues an audio frame for async writing to all WHEP peers of
// the given camera. Non-blocking — frames are dropped if a peer's audio
// buffer is full (audio glitches are preferable to stalling the pipeline).
func (m *Manager) WriteAudio(camID string, pts int64, data []byte) {
	m.mu.RLock()
	sids := m.camPeers[camID]
	entries := make([]*peerEntry, 0, len(sids))
	for _, sid := range sids {
		if e, ok := m.peers[sid]; ok && e.audioCh != nil {
			entries = append(entries, e)
		}
	}
	m.mu.RUnlock()

	for _, entry := range entries {
		select {
		case entry.audioCh <- model.AudioFrame{PTS: pts, Data: data}:
		default:
			// Audio buffer full — drop this frame.
		}
	}
}

// WriteH264 queues an H.264 access unit for async writing to all WHEP peers
// registered under the stream key (main camera ID or a sub-stream key — the
// hub subscription closures pass whichever key they registered under). This
// is non-blocking — frames are dropped if a peer's buffer is full to protect
// the recording pipeline.
func (m *Manager) WriteH264(key string, pts int64, au [][]byte) {
	m.mu.RLock()
	sids := m.camPeers[key]
	if len(sids) == 0 {
		m.mu.RUnlock()
		return
	}
	// Snapshot entries to avoid holding lock during sends
	entries := make([]*peerEntry, 0, len(sids))
	for _, sid := range sids {
		if e, ok := m.peers[sid]; ok {
			entries = append(entries, e)
		}
	}
	m.mu.RUnlock()

	// Loop invariants hoisted (#875 H3): the AU is identical for every peer,
	// and lastUsed only needs second granularity for idle eviction — an
	// atomic store replaces the per-peer mutex round-trip per frame.
	isKeyframe := nalutil.IsIDR(au, false)
	traceID := "no-trace"
	if isKeyframe {
		traceID = fmt.Sprintf("%s-%d", key, pts)
	}

	// Encode ONCE and share the buffer across peers (#875 M1) — with N
	// viewers this replaces N annexB passes with one. An empty encode (no
	// NALUs) previously cost every peer an encode-then-skip round-trip; now
	// the whole fan-out is skipped.
	data := annexBEncode(au)
	if len(data) == 0 {
		return
	}

	for _, entry := range entries {
		entry.lastUsed.Store(time.Now().UnixMilli())

		// Non-blocking send — drop frame if buffer full
		select {
		case entry.frameCh <- encodedFrame{data: data, pts: pts, isIDR: isKeyframe}:
			if frametrace.Active(key) {
				frametrace.Log(
					key,
					"trace_id", traceID,
					"camera_id", key,
					"stage", "webrtc_recv",
					"is_idr", isKeyframe,
				)
			}
		default:
			if frametrace.Active(key) {
				frametrace.Log(
					key,
					"trace_id", traceID,
					"camera_id", key,
					"stage", "webrtc_drop",
					"is_idr", isKeyframe,
					"session_id", entry.sessionID,
					"queue_depth", len(entry.frameCh),
				)
			}
			dropCount := atomic.AddUint64(&entry.drops, 1)
			entry.congestion.recordDropped()
			if m.mets != nil {
				m.mets.WebRTCFramesDropped.WithLabelValues(key).Inc()
			}
			if dropCount%100 == 0 {
				logger.Warn("WebRTC frames dropped",
					"camera_id", key,
					"session_id", entry.sessionID,
					"total_drops", dropCount)
			}
		}
	}
}

// CreateWHEPSession creates a new WHEP session for the given stream. streamKey
// is normally the camera ID (main stream); the api handler passes the
// sub-stream key (camID+streamhub.SubStreamKeySuffix) for quality=sub sessions —
// main and sub sessions live in independent peer buckets. It processes the SDP
// offer, creates a PeerConnection with H.264 video only, and returns the SDP
// answer and session ID.
func (m *Manager) CreateWHEPSession(streamKey string, offerSDP []byte) (answerSDP []byte, sessionID string, err error) {
	camID := strings.TrimSuffix(streamKey, streamhub.SubStreamKeySuffix)
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.camPeers[streamKey]) >= m.maxPeers {
		return nil, "", ErrMaxPeersReached
	}

	// Create PeerConnection via shared API factory. ICEServers is populated from
	// config when configured for cross-network access; empty (nil) preserves the
	// legacy LAN-only behavior.
	pc, err := m.api.NewPeerConnection(webrtc.Configuration{
		ICEServers: m.iceServers,
	})
	if err != nil {
		return nil, "", err
	}

	// Create H.264 video track. The SDP fmtp mirrors the camera's actual
	// stream profile so browsers negotiate a decoder that accepts it.
	// (CreateWHEPSession already holds m.mu — do not re-lock.)
	profileFmtp := m.streamProfile[streamKey]
	if profileFmtp == "" {
		profileFmtp = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f"
	}
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeH264,
			ClockRate:   h264ClockRate,
			SDPFmtpLine: profileFmtp,
		},
		"video", camID,
	)
	if err != nil {
		pc.Close()
		return nil, "", err
	}

	sender, err := pc.AddTrack(track)
	if err != nil {
		pc.Close()
		return nil, "", err
	}

	// Audio track (#372): added only when the camera negotiated a
	// WebRTC-compatible audio codec. Video-only cameras leave the browser's
	// audio m-line rejected (pion answers port 0 automatically — no track,
	// no transceiver).
	var audioTrack *webrtc.TrackLocalStaticSample
	var audioSender *webrtc.RTPSender
	var audioClock int
	if cfg, ok := m.audioCfgs[camID]; ok {
		audioTrack, err = webrtc.NewTrackLocalStaticSample(cfg.capability(), "audio", camID)
		if err != nil {
			pc.Close()
			return nil, "", err
		}
		audioSender, err = pc.AddTrack(audioTrack)
		if err != nil {
			pc.Close()
			return nil, "", err
		}
		audioClock = cfg.clockRate
	}

	// Context for goroutine lifecycle
	ctx, cancel := context.WithCancel(context.Background())

	// Drain RTCP for interceptors (NACK, etc.) to function
	m.drainWg.Add(1)
	go func() {
		defer m.drainWg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.Warn("RTCP drain goroutine panic recovered", "error", r)
			}
		}()
		buf := make([]byte, 1500)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if _, _, readErr := sender.Read(buf); readErr != nil {
				return
			}
		}
	}()

	// Separate RTCP drain for the audio sender (if present).
	if audioSender != nil {
		m.drainWg.Add(1)
		go func() {
			defer m.drainWg.Done()
			defer func() {
				if r := recover(); r != nil {
					logger.Warn("audio RTCP drain goroutine panic recovered", "error", r)
				}
			}()
			buf := make([]byte, 1500)
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				if _, _, readErr := audioSender.Read(buf); readErr != nil {
					return
				}
			}
		}()
	}

	// Generate session ID
	sid := uuid.New().String()

	// Set up connection state monitor — auto-cleanup on failure/close.
	// Disconnected gets a grace window: it can be a transient ICE blip that
	// Pion recovers from, and closing immediately guarantees a client reconnect.
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if m.mets != nil {
			m.mets.WebRTCConnectionStateChanges.WithLabelValues(camID, state.String()).Inc()
		}
		switch state {
		case webrtc.PeerConnectionStateConnected:
			m.cancelDisconnectEviction(sid)
		case webrtc.PeerConnectionStateDisconnected:
			m.scheduleDisconnectEviction(sid, disconnectGrace)
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			m.cancelDisconnectEviction(sid)
			_ = m.DeleteWHEPSession(sid)
		}
	})

	// Set remote description (offer from WHEP client)
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  string(offerSDP),
	}); err != nil {
		cancel()
		pc.Close()
		return nil, "", err
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		cancel()
		pc.Close()
		return nil, "", err
	}

	// Set local description and wait for ICE gathering to complete (with timeout)
	gatherCtx, gatherCancel := context.WithTimeout(ctx, 10*time.Second)
	defer gatherCancel()
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		cancel()
		pc.Close()
		return nil, "", err
	}
	select {
	case <-gatherComplete:
	case <-gatherCtx.Done():
		logger.Warn("ICE gathering timed out, proceeding with gathered candidates", "camera_id", camID)
	}

	entry := &peerEntry{
		pc:         pc,
		track:      track,
		sender:     sender,
		audioTrack: audioTrack,
		audioClock: audioClock,
		cancel:     cancel,
		camID:      camID,
		streamKey:  streamKey,
		sessionID:  sid,
		frameCh:    make(chan encodedFrame, m.frameBufSize),
		congestion: newCongestionTracker(m.frameBufSize),
	}
	entry.lastUsed.Store(time.Now().UnixMilli())

	if audioTrack != nil {
		entry.audioCh = make(chan model.AudioFrame, m.audioBufSize)
	}

	if m.mets != nil {
		entry.framesSent = m.mets.WebRTCFramesSent.WithLabelValues(camID)
	}

	m.peers[sid] = entry
	m.camPeers[streamKey] = append(m.camPeers[streamKey], sid)
	if m.mets != nil {
		m.mets.WebRTCActivePeers.WithLabelValues(camID).Set(float64(len(m.camPeers[streamKey])))
	}

	go m.writeLoop(ctx, entry)

	// Start async audio writer goroutine (no-op for video-only peers)
	if audioTrack != nil {
		go m.audioWriteLoop(ctx, entry)
	}

	go m.idleWatchdog(ctx, entry)

	logger.Info("WHEP session created", "camera_id", camID, "stream_key", streamKey, "session_id", sid, "audio", audioTrack != nil)
	if audioTrack == nil {
		// Video-only peer: pion leaves the offered audio m-line answerable
		// (port 9 + engine codecs) even without a track — reject it
		// explicitly so browsers don't wait for audio that never comes.
		return []byte(rejectAudioInSDP(pc.LocalDescription().SDP)), sid, nil
	}
	return []byte(pc.LocalDescription().SDP), sid, nil
}

// scheduleDisconnectEviction arms a one-shot teardown after the ICE pair has
// been disconnected for grace. Idempotent: an existing timer wins.
func (m *Manager) scheduleDisconnectEviction(sessionID string, grace time.Duration) {
	m.mu.RLock()
	entry := m.peers[sessionID]
	m.mu.RUnlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	if entry.disconnectTimer == nil {
		entry.disconnectTimer = time.AfterFunc(grace, func() {
			_ = m.DeleteWHEPSession(sessionID)
		})
	}
	entry.mu.Unlock()
}

// cancelDisconnectEviction clears a pending grace teardown after ICE recovers
// (or the session is being deleted for another reason).
func (m *Manager) cancelDisconnectEviction(sessionID string) {
	m.mu.RLock()
	entry := m.peers[sessionID]
	m.mu.RUnlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	if entry.disconnectTimer != nil {
		entry.disconnectTimer.Stop()
		entry.disconnectTimer = nil
	}
	entry.mu.Unlock()
}

// DeleteWHEPSession removes a WHEP session and cleans up all associated resources.
// Returns ErrSessionNotFound if the session does not exist.
func (m *Manager) DeleteWHEPSession(sessionID string) error {
	m.mu.Lock()
	entry, ok := m.peers[sessionID]
	if !ok {
		m.mu.Unlock()
		return ErrSessionNotFound
	}
	delete(m.peers, sessionID)

	// Remove session from its stream's peer list
	sids := m.camPeers[entry.streamKey]
	for i, sid := range sids {
		if sid == sessionID {
			m.camPeers[entry.streamKey] = append(sids[:i], sids[i+1:]...)
			break
		}
	}
	camID := entry.camID
	key := entry.streamKey
	if m.mets != nil {
		cameraTotal := len(m.camPeers[camID]) + len(m.camPeers[camID+streamhub.SubStreamKeySuffix])
		if cameraTotal == 0 {
			m.mets.WebRTCActivePeers.DeleteLabelValues(camID)
		} else {
			m.mets.WebRTCActivePeers.WithLabelValues(camID).Set(float64(cameraTotal))
		}
	}
	if len(m.camPeers[key]) == 0 {
		delete(m.camPeers, key)
	}
	_, hasSub := m.hubSubs[key]
	m.mu.Unlock()

	entry.mu.Lock()
	if entry.disconnectTimer != nil {
		entry.disconnectTimer.Stop()
		entry.disconnectTimer = nil
	}
	entry.mu.Unlock()

	if hasSub {
		// Schedule cleanup — don't unsubscribe immediately in case a new peer connects
		go func() {
			time.Sleep(5 * time.Second)
			m.mu.RLock()
			if m.stopped {
				m.mu.RUnlock()
				return
			}
			remaining := len(m.camPeers[key])
			m.mu.RUnlock()
			if remaining == 0 {
				m.UnregisterStream(key)
			}
		}()
	}
	// Clean up outside the lock to avoid deadlock with OnConnectionStateChange
	entry.cancel()
	if entry.pc != nil {
		_ = entry.pc.Close()
	}

	// Session-scoped teardown hook (#513): the api handler acquires a
	// sub-stream reference per quality=sub session; this is the symmetric
	// release anchor. Fired once per successful delete — the map delete under
	// the lock guarantees single delivery.
	if m.onSessionEnd != nil {
		m.onSessionEnd(key)
	}

	logger.Info("WHEP session deleted", "camera_id", entry.camID, "stream_key", key, "session_id", sessionID)
	return nil
}

// StopAll closes all active WHEP sessions and releases resources.
func (m *Manager) StopAll() {
	m.mu.Lock()
	m.stopped = true
	entries := make([]*peerEntry, 0, len(m.peers))
	for sid, entry := range m.peers {
		entries = append(entries, entry)
		delete(m.peers, sid)
	}
	// Collect hub subscriptions to clean up outside lock
	hubSubs := make(map[string]*hubSubscription)
	for id, sub := range m.hubSubs {
		hubSubs[id] = sub
	}
	m.hubSubs = make(map[string]*hubSubscription)
	m.camPeers = make(map[string][]string)
	m.mu.Unlock()

	// Clean up outside the lock to avoid deadlock with callbacks
	for _, entry := range entries {
		entry.cancel()
		if entry.pc != nil {
			_ = entry.pc.Close()
		}
	}

	// Unsubscribe from all StreamHubs
	for camID, sub := range hubSubs {
		sub.hub.Unsubscribe(sub.subID)
		sub.hub.UnsubscribeAudio("webrtc-audio-" + camID)
	}

	// Wait for all RTCP drain goroutines to exit
	m.drainWg.Wait()
}

// writeLoop drains frames from the async buffer and writes them to the WebRTC track.
// This decouples the non-blocking WriteH264 path from the actual RTP packetization.
func (m *Manager) writeLoop(ctx context.Context, entry *peerEntry) {
	defer func() {
		if r := recover(); r != nil {
			logger.Warn("WebRTC writeLoop panic recovered",
				"session_id", entry.sessionID, "error", r)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-entry.frameCh:
			data := frame.data
			if len(data) == 0 {
				continue
			}

			// Congestion detection: skip non-IDR frames if drop rate is high
			if entry.congestion.shouldSkipFrame(frame.isIDR) {
				slog.Debug("webrtc_congestion_skip",
					"session_id", entry.sessionID,
					"is_idr", frame.isIDR,
					"drop_rate", entry.congestion.dropRate())
				continue
			}

			// Duration from PTS delta (90kHz clock). lastPTS is private to
			// this writeLoop goroutine — the historical entry.mu round-trip
			// was pure residue (#875 L4).
			var dur time.Duration
			if entry.lastPTS == 0 {
				dur = time.Second / defaultFPS
			} else {
				delta := frame.pts - entry.lastPTS
				if delta > 0 {
					dur = time.Duration(delta) * time.Second / h264ClockRate
					// Cap at 1 second to prevent huge durations from PTS anomalies
					if dur > time.Second {
						dur = time.Second / defaultFPS
					}
				} else {
					dur = time.Second / defaultFPS
				}
			}
			entry.lastPTS = frame.pts

			if dur < time.Millisecond {
				dur = time.Millisecond
			}

			if err := entry.track.WriteSample(media.Sample{
				Data:     data,
				Duration: dur,
			}); err != nil {
				// Non-fatal: log and continue (never crash the goroutine)
				if !strings.Contains(err.Error(), "use of closed") {
					logger.Warn("WebRTC write sample error",
						"session_id", entry.sessionID, "error", err)
				}
			}
			// Record successful send for congestion tracking
			entry.congestion.recordSent()
			if entry.framesSent != nil {
				entry.framesSent.Inc()
			}
		}
	}
}

// audioWriteLoop drains audio frames and writes them to the audio track.
// Duration comes from the PTS delta on the codec's RTP clock with a 20ms
// fallback (typical G.711/Opus frame length).
func (m *Manager) audioWriteLoop(ctx context.Context, entry *peerEntry) {
	defer func() {
		if r := recover(); r != nil {
			logger.Warn("WebRTC audioWriteLoop panic recovered",
				"session_id", entry.sessionID, "error", r)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-entry.audioCh:
			// lastAudioPTS is private to this audioWriteLoop goroutine — no
			// lock needed (#875 L4, same as the video writeLoop).
			var dur time.Duration
			if entry.lastAudioPTS == 0 {
				dur = defaultAudioFrameDur
			} else {
				delta := frame.PTS - entry.lastAudioPTS
				if delta > 0 {
					dur = time.Duration(delta) * time.Second / time.Duration(entry.audioClock)
					if dur > time.Second {
						dur = defaultAudioFrameDur
					}
				} else {
					dur = defaultAudioFrameDur
				}
			}
			entry.lastAudioPTS = frame.PTS
			if dur < time.Millisecond {
				dur = time.Millisecond
			}

			if err := entry.audioTrack.WriteSample(media.Sample{
				Data:     frame.Data,
				Duration: dur,
			}); err != nil {
				// Non-fatal: log and continue (never crash the goroutine)
				if !strings.Contains(err.Error(), "use of closed") {
					logger.Warn("WebRTC audio write sample error",
						"session_id", entry.sessionID, "error", err)
				}
			}
		}
	}
}

// idleWatchdog monitors the peer's lastUsed timestamp and evicts idle sessions.
// Same pattern as HLS manager's idle watchdog.
func (m *Manager) idleWatchdog(ctx context.Context, entry *peerEntry) {
	defer func() {
		if r := recover(); r != nil {
			logger.Warn("WebRTC idleWatchdog panic recovered",
				"session_id", entry.sessionID, "error", r)
		}
	}()

	// Re-arm the wait each iteration from the LIVE timeout so a shortened
	// idle_timeout (Settings PUT) applies to already-running sessions instead
	// of waiting out a ticker sized for the old value.
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(m.idleTickInterval()):
			entry.mu.Lock()
			lastUsed := time.UnixMilli(entry.lastUsed.Load())
			entry.mu.Unlock()

			if time.Since(lastUsed) > m.IdleTimeout() {
				// The camera may have been restarted (new hub) while the
				// viewer is still connected: rebind and keep the session.
				if m.rebindStaleHub(entry.streamKey) {
					entry.lastUsed.Store(time.Now().UnixMilli())
					logger.Info("WebRTC session kept across hub replacement",
						"camera_id", entry.camID, "session_id", entry.sessionID)
					continue
				}
				logger.Info("WebRTC peer idle timeout, closing",
					"camera_id", entry.camID, "session_id", entry.sessionID)
				_ = m.DeleteWHEPSession(entry.sessionID)
				return
			}
		}
	}
}

// idleTickInterval is the watchdog polling period: half the live idle
// timeout, clamped to [10ms, 1s] so a shortened timeout reacts within a
// second and long ones don't wake needlessly often.
func (m *Manager) idleTickInterval() time.Duration {
	interval := m.IdleTimeout() / 2
	if interval < 10*time.Millisecond {
		interval = 10 * time.Millisecond
	}
	if interval > time.Second {
		interval = time.Second
	}
	return interval
}

// activePeerCount returns the number of active WHEP peers for the given
// camera across BOTH quality buckets (main + sub) — viewers count per camera,
// not per stream key.
func (m *Manager) activePeerCount(camID string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.camPeers[camID]) + len(m.camPeers[camID+streamhub.SubStreamKeySuffix])
}

// PeerCount returns the number of active WHEP peers for the given camera
// (public — used by the /api/streams flow view, #469).
func (m *Manager) PeerCount(camID string) int {
	return m.activePeerCount(camID)
}

// SetOnSessionEnd registers the per-session teardown hook fired from
// DeleteWHEPSession (#513). Set once at wiring time, before traffic arrives.
func (m *Manager) SetOnSessionEnd(cb func(streamKey string)) {
	m.onSessionEnd = cb
}

// SetHubProvider wires the camera→current-StreamHub resolver. The idle
// watchdog uses it to rebind a session whose recorder was restarted (new hub)
// instead of evicting a viewer that is still connected (#1169). Set once at
// wiring time, before sessions are created.
func (m *Manager) SetHubProvider(p func(cameraID string) *streamhub.StreamHub) {
	m.mu.Lock()
	m.hubProvider = p
	m.mu.Unlock()
}

// rebindStaleHub moves a stream key's video/audio subscriptions to the
// camera's current hub. Returns false when there is no replacement (source
// still dead) or the key is a sub-stream bucket (recycled by the substream
// manager, not by the camera recorder). Called from the idle watchdog.
func (m *Manager) rebindStaleHub(streamKey string) bool {
	if m.hubProvider == nil || strings.HasSuffix(streamKey, streamhub.SubStreamKeySuffix) {
		return false
	}
	m.mu.RLock()
	stopped := m.stopped
	m.mu.RUnlock()
	if stopped {
		return false
	}
	hub := m.hubProvider(streamKey)
	if hub == nil {
		return false
	}

	m.mu.Lock()
	sub, ok := m.hubSubs[streamKey]
	if !ok || sub == nil || sub.hub == nil || sub.hub == hub {
		m.mu.Unlock()
		return false
	}
	oldHub := sub.hub
	subID := sub.subID
	audioSubscribed := sub.audioSubscribed
	m.mu.Unlock()

	// Move subscriptions outside the manager lock: Unsubscribe waits for the
	// hub's drain goroutine, which may call back into WriteH264.
	audioSubID := "webrtc-audio-" + streamKey
	oldHub.Unsubscribe(subID)
	if audioSubscribed {
		oldHub.UnsubscribeAudio(audioSubID)
	}
	_ = hub.Subscribe(subID, func(pts int64, au [][]byte) {
		m.WriteH264(streamKey, pts, au)
	})
	if audioSubscribed {
		_ = hub.SubscribeAudio(audioSubID, func(pts int64, codec model.AudioCodec, data []byte) {
			m.WriteAudio(streamKey, pts, data)
		})
	}

	// A concurrent UnregisterStream wins: drop the just-created subscriptions
	// instead of leaking them on a hub nobody references.
	m.mu.Lock()
	cur, stillRegistered := m.hubSubs[streamKey]
	stillRegistered = stillRegistered && cur == sub && !m.stopped
	if stillRegistered {
		sub.hub = hub
	}
	m.mu.Unlock()
	if !stillRegistered {
		hub.Unsubscribe(subID)
		if audioSubscribed {
			hub.UnsubscribeAudio(audioSubID)
		}
		return false
	}
	logger.Info("WebRTC stream rebound to replacement hub", "stream_key", streamKey)
	return true
}

// totalPeerCount returns the total number of active WHEP sessions across all cameras.
func (m *Manager) totalPeerCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.peers)
}
