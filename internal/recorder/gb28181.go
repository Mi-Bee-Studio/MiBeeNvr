package recorder

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model/nalutil"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/muxer"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
)

var gb28181Logger = slogx.Component("gb28181-recorder")

// GB28181Config configures the passive GB28181 recorder. It mirrors
// IngestConfig: Store/DB/Metrics/EventBus wire the recorder into the normal
// NVR recording pipeline (segments on disk + recordings rows + events), and
// RecordEnabled=false keeps the camera live-only (hub fan-out, no segments).
type GB28181Config struct {
	CameraID      string
	Encoding      string
	SegmentDur    time.Duration
	Store         *storage.Manager
	DB            *storage.DB
	Metrics       *metrics.Metrics
	EventBus      *event.EventBus
	RecordEnabled bool
	// Gate overrides RecordEnabled at runtime (#1225).
	Gate *RecordGate
	// AudioEnabled gates the PS audio path: demuxed G.711/AAC frames are
	// muxed into MP4 segments and broadcast on the hub only when set
	// (mirrors the per-camera audio_enabled flag of the RTSP recorders).
	AudioEnabled bool
	// Adaptive arms the dynamic-timelapse write gate (issue #435) — same
	// semantics as the Xiaomi plugin gate (issue #468): sustained compressed-
	// domain calm drops the disk write to one keyframe per TimelapseInterval,
	// an activity spike flushes the retained GOP and resumes full rate. Live
	// hub fan-out is never gated. H.264/H.265 PS streams only (config
	// validation already restricts recording_mode=adaptive to those).
	Adaptive *AdaptiveConfig
}

// GB28181Recorder is a passive recorder for GB/T 28181 channels: media does
// not arrive from a client connection we dial — the SIP server INVITEs the
// channel and bridges RTP receiver output into WriteNALU. Start puts the
// recorder into Reconnecting ("waiting for INVITE"); the SIP server flips it
// to Recording via OnInvite once the INVITE succeeds.
type GB28181Recorder struct {
	cfg GB28181Config
	// Hub is set by camera.initStreamHub (same pattern as H264Recorder.Hub).
	Hub             *streamhub.StreamHub
	mu              sync.Mutex
	status          model.RecorderStatus
	sps, pps, vps   []byte
	paramGate       nalutil.ParamRotationGate // bounds param-set rotations (#642)
	codecType       string
	codecDefinitive bool // codecType came from a parameter-set NALU, not the encoding fallback
	muxer           *muxer.MP4Muxer
	trackID         int
	curTemp         string
	curFinal        string
	segStart        time.Time
	lastFrameTime   time.Time
	frameCount      int
	ptsBase         int64 // first AU's RTP timestamp (90kHz), PTS origin
	lastPtsTicks    int64 // last written AU's RTP timestamp (monotonic guard)
	lastRxPtsTicks  int64 // last received AU's RTP timestamp (clock-jump guard)
	hasRxPts        bool  // lastRxPtsTicks initialized

	// Audio state (PS audio demux, #340). The audio track is added lazily on
	// the first frame — GB28181 streams may start video-only and interleave
	// audio PES later.
	audioTrackID   int
	audioCodec     string // "g711a" | "g711u" | "aac"
	audioSampleRat int    // Hz (G.711: 8000, AAC: from ASC)
	audioChannels  int    // AAC only (G.711 is always 1)
	aacConfig      []byte // AudioSpecificConfig
	audioWarned    bool   // one-time warning for unusable AAC frames
	lastAudioPts   int64  // monotonic guard
	audioBytes     int64  // diagnostics

	// Adaptive write-density state (issue #435). The gate is owned by
	// WriteNALU under r.mu — the single video-ingress path — so it needs no
	// lock of its own; Stop/OnBye touch it via closeCurrentSegmentLocked
	// under the same mutex. Rebuilt per INVITE session (OnInvite) so a
	// session recycle starts in NORMAL mode with a fresh baseline, matching
	// the per-connection rebuild rule of the base recorder and the Xiaomi
	// plugin (issue #468).
	gate *AdaptiveGate
	// audioSparse gates DISK audio writes while the gate is in sparse mode;
	// live audio fan-out continues. Written by WriteNALU under r.mu, read by
	// WriteAudio from the PS demux path.
	audioSparse atomic.Bool

	// sessionSpan tracks the INVITE→BYE media session (OTel, no-op span when
	// tracing is disabled). Sessions are long (hours); the span exports on
	// End, giving per-session start/duration in the trace backend. Guarded by
	// r.mu alongside the status it mirrors.
	sessionSpan oteltrace.Span
}

var (
	_ model.Recorder    = (*GB28181Recorder)(nil)
	_ model.HLSProvider = (*GB28181Recorder)(nil)
)

// NewGB28181Recorder creates a recorder for a GB28181 channel camera.
func NewGB28181Recorder(cfg GB28181Config, hub *streamhub.StreamHub) *GB28181Recorder {
	if cfg.SegmentDur < time.Millisecond {
		cfg.SegmentDur = 10 * time.Minute
	}
	r := &GB28181Recorder{cfg: cfg, Hub: hub, status: model.StatusStopped}
	if cfg.Adaptive != nil {
		r.gate = NewAdaptiveGate(*cfg.Adaptive, cfg.CameraID, gb28181Logger)
	}
	return r
}

// AdaptiveArmed reports whether the dynamic-timelapse write gate is active
// (diagnostics / camera-manager wiring tests).
func (r *GB28181Recorder) AdaptiveArmed() bool {
	return r.gate != nil
}

// Start marks the recorder as waiting for its INVITE (Reconnecting). The SIP
// server calls OnInvite after the INVITE handshake completes; the recorder
// turns Recording on the first access unit that arrives (WriteNALU).
func (r *GB28181Recorder) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == model.StatusRecording || r.status == model.StatusReconnecting {
		return nil
	}
	r.status = model.StatusReconnecting
	return nil
}

func (r *GB28181Recorder) Stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == model.StatusStopped {
		return nil
	}
	r.closeCurrentSegmentLocked()
	r.endSessionSpanLocked("stopped")
	r.status = model.StatusStopped
	return nil
}

func (r *GB28181Recorder) Status() model.RecorderStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *GB28181Recorder) GetHub() *streamhub.StreamHub {
	return r.Hub
}

// SetHub wires the StreamHub for frame fan-out (streamhub.HubHost).
func (r *GB28181Recorder) SetHub(hub *streamhub.StreamHub) { r.Hub = hub }

// HubSource labels the hub for the flow-path observability view.
func (r *GB28181Recorder) HubSource() string { return "gb28181" }

func (r *GB28181Recorder) CodecParams() (codec model.Format, sps, pps, vps []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.codecType == "h265" {
		return model.FormatH265, r.sps, r.pps, r.vps
	}
	return model.FormatH264, r.sps, r.pps, nil
}

// OnInvite records that the SIP dialog is up — called by the SIP server after
// the INVITE 200 OK + ACK handshake succeeded. It does NOT make the recorder
// Recording: an answered INVITE is no proof of media. A device whose encoder
// is wedged answers the INVITE and never sends a packet, and such a camera
// used to report recording for as long as the zombie session lasted — with
// nothing on disk, and invisible to the reconnect handling that would have
// retried it. Media is the proof; WriteNALU flips the status.
//
// A new session gets a fresh gate: the media state during the gap is unknown,
// so full-rate writing resumes and the calm clock restarts (per-connection
// rebuild rule).
func (r *GB28181Recorder) OnInvite() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == model.StatusStopped {
		return
	}
	if r.cfg.Adaptive != nil {
		r.gate = NewAdaptiveGate(*r.cfg.Adaptive, r.cfg.CameraID, gb28181Logger)
	}
	// Session-recycle without an intervening OnBye: close the stale span
	// before opening the new one so sessions stay 1:1 with INVITEs.
	r.endSessionSpanLocked("recycled")
	_, r.sessionSpan = reconnectTracer.Start(context.Background(), "gb28181.session",
		oteltrace.WithAttributes(attribute.String("camera_id", r.cfg.CameraID)))
}

// OnBye transitions back to Reconnecting — the session ended (device BYE,
// device offline); the periodic re-REGISTER auto-INVITE will resume media.
func (r *GB28181Recorder) OnBye() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == model.StatusStopped {
		return
	}
	r.closeCurrentSegmentLocked()
	r.endSessionSpanLocked("bye")
	r.status = model.StatusReconnecting
}

// endSessionSpanLocked closes the GB28181 session span (if any); reason is
// recorded as an attribute for session-outcome filtering (bye/stopped/recycled).
// Caller holds r.mu.
func (r *GB28181Recorder) endSessionSpanLocked(reason string) {
	if r.sessionSpan == nil {
		return
	}
	r.sessionSpan.SetAttributes(attribute.String("gb28181.session.end_reason", reason))
	if reason != "bye" {
		r.sessionSpan.SetStatus(codes.Error, "session ended: "+reason)
	}
	r.sessionSpan.End()
	r.sessionSpan = nil
}

// maxClockJumpTicks bounds the plausible PTS advance between two consecutive
// AUs (5s @ 90kHz). A larger forward gap means the RTP clock switched to a
// new domain (upstream session recycle / source switch) — not slow motion.
const maxClockJumpTicks = int64(5 * 90000)

// WriteNALU ingests one complete access unit from the RTP receiver bridge.
// ptsTicks is the RTP timestamp (90kHz) of the AU.
func (r *GB28181Recorder) WriteNALU(au [][]byte, ptsTicks int64, isIDR bool) {
	defer func() {
		if panicErr := recover(); panicErr != nil {
			buf := make([]byte, 4096)
			buf = buf[:runtime.Stack(buf, false)]
			gb28181Logger.Error("PANIC recovered in WriteNALU", "camera_id", r.cfg.CameraID, "panic", panicErr, "stack", string(buf))
		}
	}()

	r.mu.Lock()
	// A stopped recorder must stay stopped: stale RTP from a torn-down
	// session must not resurrect segments for a removed/archived camera.
	if r.status == model.StatusStopped {
		r.mu.Unlock()
		return
	}
	if r.status == model.StatusReconnecting {
		// First media of the session — the only proof that it works (see
		// OnInvite).
		r.status = model.StatusRecording
	}

	// RTP clock-domain jump guard (#75): compare CONSECUTIVE RECEIVED AUs,
	// not consecutive WRITTEN samples. Adaptive timelapse intentionally skips
	// disk writes (one IDR per TimelapseInterval); measuring the gap against
	// lastPtsTicks misclassified that sparse cadence as a 5s clock jump on
	// .62.104 whenever a gated window exceeded maxClockJumpTicks (409 false
	// segment splits in 7 days). Genuine clock recycles still jump between
	// adjacent received AUs and are caught here.
	if r.hasRxPts && r.muxer != nil && ptsTicks-r.lastRxPtsTicks > maxClockJumpTicks {
		RecordRTPClockJump(r.cfg.CameraID)
		gb28181Logger.Warn("gb28181: RTP clock jumped — closing segment at discontinuity",
			"camera_id", r.cfg.CameraID,
			"gap", ticksToDuration(ptsTicks-r.lastRxPtsTicks))
		r.closeCurrentSegmentLocked()
	}
	r.lastRxPtsTicks = ptsTicks
	r.hasRxPts = true
	if r.codecType == "" || !r.codecDefinitive {
		if c, definitive := detectCodecDetailed(au, r.cfg.Encoding); c != "" {
			// A definitive parameter-set detection overrides an earlier
			// encoding fallback: a session whose first AUs were P-frames
			// mid-GOP latches the configured guess (default h264) and would
			// otherwise wait for the wrong parameter sets forever when the
			// real stream is the other codec (MiBeeNvr #625 — FLV/WS 503
			// on H.265 cascade channels).
			if r.codecType == "" || definitive {
				if r.codecType != "" && r.codecType != c {
					r.closeCurrentSegmentLocked()
				}
				r.codecType = c
			}
			r.codecDefinitive = r.codecDefinitive || definitive
		}
	}
	if r.codecType == "h264" {
		newSPS, newPPS, changed := updateParamSetsH264(au, r.sps, r.pps, &r.paramGate, time.Now())
		if changed {
			r.closeCurrentSegmentLocked()
		}
		if newSPS != nil {
			r.sps = newSPS
		}
		if newPPS != nil {
			r.pps = newPPS
		}
	} else if r.codecType == "h265" {
		newVPS, newSPS, newPPS, changed := updateParamSetsH265(au, r.vps, r.sps, r.pps, &r.paramGate, time.Now())
		if changed {
			r.closeCurrentSegmentLocked()
		}
		if newVPS != nil {
			r.vps = newVPS
		}
		if newSPS != nil {
			r.sps = newSPS
		}
		if newPPS != nil {
			r.pps = newPPS
		}
	}
	hub := r.Hub
	localSPS, localPPS, localVPS, localCodecType, curMux := r.sps, r.pps, r.vps, r.codecType, r.muxer
	recordEnabled := r.cfg.RecordEnabled && r.cfg.Store != nil
	if r.cfg.Gate != nil {
		recordEnabled = r.cfg.Gate.Enabled() && r.cfg.Store != nil
	}
	if curMux == nil && (!isIDR || !recordEnabled) {
		r.mu.Unlock()
		// Live-only or waiting for an IDR: fan out to the hub, no segment.
		if hub != nil {
			broadcastAU := prepareBroadcastAU(au, isIDR, localCodecType, localSPS, localPPS, localVPS)
			hub.Broadcast(ptsTicks, broadcastAU, isIDR)
		}
		return
	}
	if curMux == nil {
		if localCodecType == "h264" && (localSPS == nil || localPPS == nil) {
			r.mu.Unlock()
			return
		}
		if localCodecType == "h265" && (localVPS == nil || localSPS == nil || localPPS == nil) {
			r.mu.Unlock()
			return
		}
	}
	trackID := r.trackID
	r.mu.Unlock()

	// Hub fan-out (live view) happens for every AU, recording or not.
	if hub != nil {
		broadcastAU := prepareBroadcastAU(au, isIDR, localCodecType, localSPS, localPPS, localVPS)
		hub.Broadcast(ptsTicks, broadcastAU, isIDR)
	}

	if !recordEnabled {
		return
	}

	vclNALU := findVCLNALU(au, localCodecType)
	if vclNALU == nil {
		return
	}

	r.mu.Lock()
	// Adaptive write-density gate (issue #435): classify the AU's VCL NALU,
	// drop the disk write in sparse mode, and flush the retained GOP on the
	// timelapse→normal exit BEFORE the current frame. The hub fan-out above
	// already ran — live view is never gated.
	if r.gate != nil {
		_, skip, flush := r.gate.Observe(vclNALU, isIDR, time.Now())
		r.audioSparse.Store(r.gate.Timelapse() && !(r.cfg.Adaptive != nil && r.cfg.Adaptive.AmbientAudio))
		if len(flush) > 0 {
			r.writeFlushedGOP(flush)
		}
		if skip {
			r.mu.Unlock()
			return
		}
	}
	// #953 对齐：时长轮转只发生在 IDR 上——本帧 IDR 落进新开段，段
	// 边界两侧零丢弃（此前在写后任意帧上关段，新段等下一个 IDR，每
	// 个边界丢最多一个 GOP 的画面）。
	if curMux != nil {
		if elapsed := time.Since(r.segStart); isIDR && elapsed >= r.cfg.SegmentDur {
			r.closeCurrentSegmentLocked()
			curMux = nil
			// fall through: the open block below opens the fresh segment at
			// this IDR.
		} else if elapsed >= 2*r.cfg.SegmentDur {
			// 无 IDR 流的段长兜底：关段后本帧交回等-IDR 门——新段只
			// 能以 IDR 开（hub 广播已在上面完成，直播不受影响）。
			r.closeCurrentSegmentLocked()
			r.mu.Unlock()
			return
		}
	}
	if curMux == nil {
		tempPath, finalPath, err := r.cfg.Store.CreateSegment(r.cfg.CameraID, localCodecType)
		if err != nil {
			r.mu.Unlock()
			gb28181Logger.Error("failed to create segment", "camera_id", r.cfg.CameraID, "error", err)
			return
		}
		newMux := muxer.NewMP4Muxer(tempPath)
		var newTrackID int
		if localCodecType == "h265" {
			newTrackID, err = newMux.AddH265Track(localVPS, localSPS, localPPS)
		} else {
			newTrackID, err = newMux.AddH264Track(localSPS, localPPS)
		}
		if err != nil {
			r.mu.Unlock()
			gb28181Logger.Error("failed to add video track", "camera_id", r.cfg.CameraID, "codec", localCodecType, "error", err)
			os.Remove(tempPath)
			return
		}
		now := time.Now()
		r.muxer = newMux
		r.trackID = newTrackID
		r.segStart = now
		r.curTemp = tempPath
		r.curFinal = finalPath
		r.lastFrameTime = now
		r.frameCount = 0
		r.ptsBase = ptsTicks
		r.lastPtsTicks = ptsTicks
		curMux = newMux
		trackID = newTrackID
	}

	// PTS from the RTP 90kHz clock, anchored at the first AU of the segment.
	// Monotonic guard: RTP timestamp wrap or jitter must never move backwards.
	if ptsTicks <= r.ptsBase {
		ptsTicks = r.lastPtsTicks + 1
	}
	lastPts := r.lastPtsTicks
	if lastPts < r.ptsBase {
		lastPts = r.ptsBase
	}
	r.lastPtsTicks = ptsTicks
	r.mu.Unlock()

	pts := ticksToDuration(ptsTicks - r.ptsBase)
	dur := ticksToDuration(ptsTicks - lastPts)
	if dur < time.Millisecond {
		dur = time.Millisecond
	}

	if err := curMux.WriteSample(trackID, vclNALU, pts, dur); err != nil {
		gb28181Logger.Error("failed to write sample", "camera_id", r.cfg.CameraID, "error", err)
		return
	}

	r.mu.Lock()
	r.lastFrameTime = time.Now()
	r.frameCount++
	if r.gate != nil {
		// The AU just observed into the GOP ring is now on disk; a later
		// timelapse-exit flush into this segment must skip it.
		r.gate.MarkLastWritten()
	}
	r.mu.Unlock()
}

// writeFlushedGOP writes the adaptive gate's retained GOP frames (complete
// reference chain since the last IDR) into the current segment on the
// timelapse→normal transition. If the segment just rotated (muxer == nil)
// the flush is dropped — the triggering AU's own IDR creates a fresh
// segment, matching the Xiaomi plugin's boundary handling (#468). Flushed
// PTS comes from capture wall time relative to segStart: over one segment
// the 90kHz RTP timeline and the wall clock agree to within drift, and the
// frames carry no RTP timestamps of their own. Callers hold r.mu.
func (r *GB28181Recorder) writeFlushedGOP(frames []AdaptiveFrame) {
	if r.muxer == nil {
		return
	}
	for _, f := range frames {
		if f.Written {
			// Already on disk in this segment — re-writing duplicates the
			// ring's IDR anchor.
			continue
		}
		pts := f.At.Sub(r.segStart)
		if pts < 0 {
			pts = 0
		}
		dur := f.At.Sub(r.lastFrameTime)
		if dur < time.Millisecond {
			dur = time.Millisecond
		}
		if err := r.muxer.WriteSample(r.trackID, f.Nalu, pts, dur); err != nil {
			gb28181Logger.Error("failed to write flushed sample", "camera_id", r.cfg.CameraID, "error", err)
			continue
		}
		r.lastFrameTime = f.At
		r.frameCount++
	}
}

// ticksToDuration converts 90kHz RTP clock ticks to a duration.
func ticksToDuration(ticks int64) time.Duration {
	return time.Duration(ticks) * time.Second / 90000
}

// WriteAudio ingests one demuxed audio frame from the PS stream.
// codec: "g711a" | "g711u" | "aac". config is the AAC AudioSpecificConfig
// (nil for G.711); samples is the frame's sample count for duration math.
// Frames are broadcast on the hub (live WS audio) and muxed into the open
// MP4 segment. A no-op when the camera has audio_enabled=false.
func (r *GB28181Recorder) WriteAudio(codec string, data, config []byte, ptsTicks int64, samples int) {
	if !r.cfg.AudioEnabled || len(data) == 0 {
		return
	}

	r.mu.Lock()
	if r.status == model.StatusStopped {
		r.mu.Unlock()
		return
	}
	if r.audioCodec == "" {
		r.audioCodec = codec
		r.audioSampleRat = 8000
		r.audioChannels = 1
		if codec == "aac" {
			r.aacConfig = append([]byte(nil), config...)
			if rate := ascSampleRate(config); rate > 0 {
				r.audioSampleRat = rate
			}
			if ch := ascChannels(config); ch > 0 {
				r.audioChannels = ch
			}
		}
	} else if r.audioCodec != codec {
		// Mid-stream codec switches are not remuxable — keep the first.
		r.mu.Unlock()
		return
	}
	if codec == "aac" && r.aacConfig == nil {
		// Raw AAC without a derivable ASC cannot be muxed or decoded.
		if !r.audioWarned {
			r.audioWarned = true
			gb28181Logger.Warn("gb28181: AAC frames carry no ADTS — cannot derive config; audio dropped",
				"camera_id", r.cfg.CameraID)
		}
		r.mu.Unlock()
		return
	}
	hub, curMux, audioTrack := r.Hub, r.muxer, r.audioTrackID
	if ptsTicks <= r.lastAudioPts {
		ptsTicks = r.lastAudioPts + 1
	}
	r.lastAudioPts = ptsTicks
	r.audioBytes += int64(len(data))
	r.mu.Unlock()

	if hub != nil {
		switch codec {
		case "g711a":
			// Law-specific values keep the law observable downstream
			// (cascade PS muxing maps A-law/μ-law to distinct stream types).
			hub.BroadcastAudio(ptsTicks, model.AudioG711A, data)
		case "g711u":
			hub.BroadcastAudio(ptsTicks, model.AudioG711U, data)
		case "aac":
			hub.BroadcastAudio(ptsTicks, model.AudioAAC, data)
		}
	}

	if curMux == nil {
		return // no open video segment — audio before first IDR is dropped
	}
	// Sparse (adaptive-timelapse) mode drops DISK audio; the live fan-out
	// above already ran. audioSparse is cleared while adaptive.ambient_audio
	// is on (#496), so the continuous G.711 track still lands in the MP4
	// segment and the merge renders its atmosphere bed — same semantics as
	// the RTSP/Xiaomi recorders. The optional ambient_archive sidecar is
	// not wired here (product decision) — only the in-segment track is.
	if r.audioSparse.Load() {
		return
	}

	r.mu.Lock()
	if r.audioTrackID == 0 {
		muxCodec := "g711"
		var trackConfig []byte
		if codec == "aac" {
			muxCodec = "aac"
			trackConfig = r.aacConfig
		} else {
			// Muxer G.711 config: [0]=μ-law flag (0=A-law, 1=μ-law), [1:5]=rate BE.
			muLaw := byte(0)
			if codec == "g711u" {
				muLaw = 1
			}
			trackConfig = []byte{muLaw, 0, 0, 0x1F, 0x40} // 8000 Hz
		}
		tid, err := curMux.AddAudioTrack(muxCodec, trackConfig)
		if err != nil {
			r.mu.Unlock()
			gb28181Logger.Error("failed to add audio track", "camera_id", r.cfg.CameraID, "codec", codec, "error", err)
			return
		}
		r.audioTrackID = tid
		audioTrack = tid
	}
	ptsBase := r.ptsBase
	r.mu.Unlock()

	rel := ptsTicks - ptsBase
	if rel < 0 {
		rel = 0
	}
	rate := int64(8000)
	if codec == "aac" && r.audioSampleRat > 0 {
		rate = int64(r.audioSampleRat)
	}
	if samples <= 0 {
		samples = 1
	}
	dur := time.Duration(samples) * time.Second / time.Duration(rate)
	if dur < time.Millisecond {
		dur = time.Millisecond
	}
	if err := curMux.WriteAudioSample(audioTrack, data, ticksToDuration(rel), dur); err != nil &&
		!errors.Is(err, muxer.ErrClosed) {
		gb28181Logger.Error("failed to write audio sample", "camera_id", r.cfg.CameraID, "error", err)
	}
}

// AudioCodec implements the audioInfoProvider interface consumed by the WS
// streaming layer (handlers_ws.go). Returns "" until the first audio frame.
func (r *GB28181Recorder) AudioCodec() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.audioCodec {
	case "g711a", "g711u":
		return "g711"
	case "aac":
		return "aac"
	default:
		return ""
	}
}

// AudioSampleRate implements audioInfoProvider.
func (r *GB28181Recorder) AudioSampleRate() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.audioSampleRat == 0 {
		return 8000
	}
	return r.audioSampleRat
}

// AudioChannels implements audioInfoProvider.
func (r *GB28181Recorder) AudioChannels() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.audioChannels == 0 {
		return 1
	}
	return r.audioChannels
}

// AudioConfig implements audioInfoProvider. G.711: 1-byte μ-law flag + 4-byte
// rate (muxer convention); AAC: the AudioSpecificConfig.
func (r *GB28181Recorder) AudioConfig() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.audioCodec {
	case "g711u":
		return []byte{1, 0, 0, 0x1F, 0x40}
	case "g711a":
		return []byte{0, 0, 0, 0x1F, 0x40}
	case "aac":
		return r.aacConfig
	default:
		return nil
	}
}

// ascSampleRate reads the sampling frequency index from a 2-byte ASC.
func ascSampleRate(asc []byte) int {
	if len(asc) < 2 {
		return 0
	}
	// ASC: 5 bits AOT | 4 bits freqIdx | 4 bits chans (spans both bytes)
	idx := (asc[0] >> 1) & 0x0F
	switch idx {
	case 0:
		return 96000
	case 1:
		return 88200
	case 2:
		return 64000
	case 3:
		return 48000
	case 4:
		return 44100
	case 5:
		return 32000
	case 6:
		return 24000
	case 7:
		return 22050
	case 8:
		return 16000
	case 9:
		return 12000
	case 10:
		return 11025
	case 11:
		return 8000
	case 12:
		return 7350
	default:
		return 0
	}
}

// ascChannels reads the channel configuration from a 2-byte ASC.
func ascChannels(asc []byte) int {
	if len(asc) < 2 {
		return 0
	}
	return int(asc[1] >> 3 & 0x0F)
}

// closeCurrentSegmentLocked flushes the active MP4 segment via the shared
// FinalizeSegment skeleton (issue #1012 block 1). Caller must hold r.mu —
// therefore the hooks deliberately take no locks.
func (r *GB28181Recorder) closeCurrentSegmentLocked() {
	if r.muxer == nil {
		return
	}
	format := model.FormatH264
	if r.codecType == "h265" {
		format = model.FormatH265
	}
	// DB is the concrete *storage.DB here: a nil pointer must stay "no DB"
	// for the skeleton's row gate — assigning it to the interface parameter
	// directly would make a typed-nil interface, which compares non-nil.
	var db segmentRowInserter
	if r.cfg.DB != nil {
		db = r.cfg.DB
	}
	FinalizeSegment(SegmentFinalizeParams{
		Log:        gb28181Logger,
		CameraID:   r.cfg.CameraID,
		Store:      r.cfg.Store,
		DB:         db,
		EventBus:   r.cfg.EventBus,
		Muxer:      r.muxer,
		TempPath:   r.curTemp,
		FinalPath:  r.curFinal,
		SegStart:   r.segStart,
		FrameCount: int64(r.frameCount),
		Format:     format,
		ResetRings: func() {
			// The ring's written flags mean "on disk in the CURRENT segment";
			// that segment just closed, so a later flush into a fresh segment
			// must write the whole retained ring (#498).
			if r.gate != nil {
				r.gate.ClearWritten()
			}
		},
		OnCloseError: func() {
			r.muxer = nil
			r.curTemp = ""
			r.curFinal = ""
			r.frameCount = 0
		},
		OnMetrics: func(fileSize int64, _ time.Duration) {
			if r.cfg.Metrics != nil {
				r.cfg.Metrics.SegmentsCreated.WithLabelValues(r.cfg.CameraID, r.codecType).Inc()
				if fileSize > 0 {
					r.cfg.Metrics.RecordingBytesTotal.WithLabelValues(r.cfg.CameraID, r.codecType).Add(float64(fileSize))
				}
			}
		},
		OnFinished: func() {
			r.muxer = nil
			r.curTemp = ""
			r.curFinal = ""
			r.frameCount = 0
			r.audioTrackID = 0 // the next segment's muxer needs a fresh audio track
		},
	})
}

// SetRecordGate installs the runtime recording switch (#1225).
func (r *GB28181Recorder) SetRecordGate(g *RecordGate) { r.cfg.Gate = g }
