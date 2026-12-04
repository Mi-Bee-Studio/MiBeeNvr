// audio_trigger.go — loudness-triggered adaptive recording (issue #478, P0).
//
// Audio is an OR-input to the adaptive gate next to the compressed-domain
// P-frame signal: a static picture with an abnormal sound (glass breaking,
// shouting, alarm) must resume full-rate recording, and the sound itself must
// reach the disk — sparse (timelapse) segments otherwise carry neither the
// frames nor the audio track.
//
// Signal path (G.711 µ-law/A-law is a table lookup; AAC access units decode
// through the pure-Go gen2brain/aac decoder — both keep the CGO-free static
// build. Opus still has no pure-Go decoder; cameras streaming it log that
// the trigger is inactive):
//
//	audio RTP callback → decode → 1s RMS window → dBFS ≥ MinDBFS
//	  → tracker.audioLoud (mutex-guarded cross-thread input)
//	  → next video frame's observe(): timelapse exit + GOP flush (same path
//	    as a spike burst); timelapse entry additionally requires the audio
//	    to have been quiet for CalmThreshold.
//
// Pre-event audio: while armed, packets are also retained in a
// small ring (PreCapture deep, default 3s) — G.711 bytes for G.711 cameras,
// raw AAC access units for AAC cameras (the muxer track stores AUs verbatim,
// so the back-fill keeps the undecoded bytes). The timelapse-exit flush writes
// the unwritten ring samples into the segment before live audio resumes, so
// the recording starts PreCapture seconds before the trigger — the 1s RMS
// window alone would otherwise eat the onset of the very event that fired.
package recorder

import (
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/gen2brain/aac"
)

// AudioTriggerConfig is the resolved per-camera audio-trigger configuration
// (camera-level `audio_trigger`, effective with recording_mode: adaptive).
type AudioTriggerConfig struct {
	// Enabled arms the loudness input; when false (or nil at the config
	// layer) the recorder behaves exactly as before #478.
	Enabled bool
	// MinDBFS is the loudness threshold over a 1-second window, in dBFS
	// (20·log10(rms/32768)). Default -45.
	MinDBFS float64
	// PreCapture is the audio ring depth — how much pre-trigger audio a
	// timelapse-exit flush back-fills into the segment. Default 3s.
	PreCapture time.Duration
}

// DefaultAudioTriggerConfig returns the validated defaults.
func DefaultAudioTriggerConfig() AudioTriggerConfig {
	return AudioTriggerConfig{
		Enabled:    true,
		MinDBFS:    -45,
		PreCapture: 3 * time.Second,
	}
}

// ResolveAudioTriggerConfig builds the resolved form from raw overrides
// (zero = default), shared by the camera-manager factory and plugin
// recorders so every path resolves identically.
func ResolveAudioTriggerConfig(minDBFS float64, preCaptureS int) AudioTriggerConfig {
	at := DefaultAudioTriggerConfig()
	if minDBFS < 0 {
		at.MinDBFS = minDBFS
	}
	if preCaptureS > 0 {
		at.PreCapture = time.Duration(preCaptureS) * time.Second
	}
	return at
}

// DecodeMuLaw converts one µ-law byte to its 16-bit linear sample (ITU-T
// G.711, Sun ulaw2linear form: transmitted bytes are complemented, the sign
// bit after complement marks negative).
func DecodeMuLaw(u byte) int16 {
	u = ^u
	mag := int16(((int(u&0x0F) << 3) + 0x84) << ((u >> 4) & 0x07))
	if u&0x80 != 0 {
		return 0x84 - mag
	}
	return mag - 0x84
}

// DecodeALaw converts one A-law byte to its 16-bit linear sample (ITU-T G.711,
// Sun alaw2linear form: every other bit is inverted, the sign bit marks
// positive).
func DecodeALaw(a byte) int16 {
	a ^= 0x55
	t := int(a&0x0F) << 4
	switch seg := (a >> 4) & 0x07; seg {
	case 0:
		t += 8
	case 1:
		t += 0x108
	default:
		t = (t + 0x108) << (seg - 1)
	}
	if a&0x80 != 0 {
		return int16(t)
	}
	return -int16(t)
}

// audioLevelMeter turns a decoded sample stream into 1-second loudness
// windows. The window target is the interleaved samples-per-second of the
// negotiated codec, passed per call (8000/16000 for G.711; rate×channels for
// AAC). Owned by the audio callback goroutine — not safe for concurrent use.
type audioLevelMeter struct {
	minDBFS float64

	sumSq    float64
	n        int
	lastDBFS float64
}

// addG711 accumulates one G.711 packet. It reports windowClosed=true when a
// full 1-second window completed, with its dBFS level and whether the level
// was at or above the threshold.
func (m *audioLevelMeter) addG711(muLaw bool, payload []byte, sampleRate int) (windowClosed bool, dbfs float64, loud bool) {
	for _, b := range payload {
		var s int16
		if muLaw {
			s = DecodeMuLaw(b)
		} else {
			s = DecodeALaw(b)
		}
		m.sumSq += float64(s) * float64(s)
	}
	return m.closeWindow(len(payload), sampleRate)
}

// addSamples accumulates one packet of already-decoded interleaved PCM
// samples (the AAC path).
func (m *audioLevelMeter) addSamples(samples []int16, samplesPerSec int) (windowClosed bool, dbfs float64, loud bool) {
	for _, s := range samples {
		m.sumSq += float64(s) * float64(s)
	}
	return m.closeWindow(len(samples), samplesPerSec)
}

// closeWindow advances the sample count and reports a completed window.
func (m *audioLevelMeter) closeWindow(n, samplesPerSec int) (windowClosed bool, dbfs float64, loud bool) {
	if samplesPerSec <= 0 {
		samplesPerSec = 8000
	}
	m.n += n
	if m.n < samplesPerSec {
		return false, m.lastDBFS, false
	}
	dbfs = 20 * math.Log10(math.Sqrt(m.sumSq/float64(m.n))/32768)
	m.lastDBFS = dbfs
	m.sumSq, m.n = 0, 0
	return true, dbfs, dbfs >= m.minDBFS
}

// AudioSample is one retained audio packet for pre-trigger back-fill.
type AudioSample struct {
	// Codec identifies the payload: "g711" (MuLaw selects the law) or "aac"
	// (Data is one raw access unit — exactly what the muxer's AAC track
	// stores). Empty is treated as G.711.
	Codec string
	MuLaw bool
	Data  []byte
	Dur   time.Duration
	At    time.Time
	// Written: the packet is already on disk via the live write path — a
	// flush into the existing segment skips it (the audio twin of the
	// gopFrame.written fix, issue #473).
	Written bool
}

// Codec values stored in AudioSample.
const (
	AudioCodecG711 = "g711"
	AudioCodecAAC  = "aac"
)

// audioRing retains the last max worth of audio packets. append/markWritten
// run on the audio callback goroutine, drain on the video goroutine at a
// timelapse exit — hence the mutex.
type audioRing struct {
	max time.Duration
	mu  sync.Mutex
	s   []AudioSample
}

func newAudioRing(depth time.Duration) *audioRing {
	if depth <= 0 {
		depth = 3 * time.Second
	}
	return &audioRing{max: depth}
}

// push retains a deep copy and trims samples older than max (ring mu held).
func (r *audioRing) push(s AudioSample) {
	s.Data = append([]byte(nil), s.Data...)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.s = append(r.s, s)
	limit := s.At.Add(-r.max)
	drop := 0
	for drop < len(r.s) && r.s[drop].At.Before(limit) {
		drop++
	}
	if drop > 0 {
		n := copy(r.s, r.s[drop:])
		r.s = r.s[:n]
	}
}

// append retains one G.711 packet.
func (r *audioRing) append(muLaw bool, data []byte, dur time.Duration, at time.Time) {
	r.push(AudioSample{Codec: AudioCodecG711, MuLaw: muLaw, Data: data, Dur: dur, At: at})
}

// appendAAC retains one raw AAC access unit for pre-trigger back-fill.
func (r *audioRing) appendAAC(au []byte, dur time.Duration, at time.Time) {
	r.push(AudioSample{Codec: AudioCodecAAC, Data: au, Dur: dur, At: at})
}

// markWritten flags the newest retained packet as already on disk.
func (r *audioRing) markWritten() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := len(r.s); n > 0 {
		r.s[n-1].Written = true
	}
}

// clearWritten forgets the on-disk markings when the segment they were
// written to closes — a later flush into a fresh segment must not skip
// samples that only exist in the closed file (issue #498, the audio twin
// of adaptiveTracker.clearWritten).
func (r *audioRing) clearWritten() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.s {
		r.s[i].Written = false
	}
}

// drain returns all retained packets (oldest first) and clears the ring.
func (r *audioRing) drain() []AudioSample {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.s
	r.s = nil
	return s
}

// AudioTriggerRuntime bundles the per-connection audio-trigger state shared
// by the built-in recorders (via baseRecorder) and plugin recorders (Xiaomi).
// Ingest/IngestAAC/MarkWritten run on the audio goroutine; Drain runs on the
// video goroutine at a timelapse-exit flush.
type AudioTriggerRuntime struct {
	cfg   AudioTriggerConfig
	meter audioLevelMeter
	ring  *audioRing
	log   *slog.Logger

	prevLoud bool // edge detection for the loud-window log lines
	windows  int  // completed windows since connect (debug cadence)
}

// NewAudioTriggerRuntime arms the loudness meter and pre-trigger ring.
func NewAudioTriggerRuntime(cfg AudioTriggerConfig, camID string, log *slog.Logger) *AudioTriggerRuntime {
	return &AudioTriggerRuntime{
		cfg:   cfg,
		meter: audioLevelMeter{minDBFS: cfg.MinDBFS},
		ring:  newAudioRing(cfg.PreCapture),
		log:   log.With("component", "audio-trigger", "camera_id", camID),
	}
}

// Ingest feeds one G.711 packet (µ-law or A-law at sampleRate). A loud
// completed window invokes onLoud(at) — the caller forwards it into the
// adaptive gate (tracker.audioLoud / AdaptiveGate.AudioLoud). Every packet
// is retained in the ring regardless of loudness: the trigger decision lags
// the signal by up to one window, so the onset must be recoverable from
// history.
func (rt *AudioTriggerRuntime) Ingest(muLaw bool, payload []byte, sampleRate int, at time.Time, onLoud func(at time.Time)) {
	if len(payload) == 0 {
		return
	}
	dur := time.Duration(len(payload)) * time.Second / time.Duration(max(sampleRate, 1))
	closed, dbfs, loud := rt.meter.addG711(muLaw, payload, sampleRate)
	rt.noteWindow(closed, dbfs, loud)
	if loud && onLoud != nil {
		onLoud(at)
	}
	rt.ring.append(muLaw, payload, dur, at)
}

// IngestAAC feeds one AAC access unit: the decoded interleaved PCM samples
// drive the loudness meter while the raw AU goes into the pre-trigger ring
// (the muxer's AAC track stores AUs verbatim, so the back-fill writes the
// undecoded bytes). Same loud-window semantics as Ingest.
func (rt *AudioTriggerRuntime) IngestAAC(pcm []int16, outRate, channels int, rawAU []byte, at time.Time, onLoud func(at time.Time)) {
	if len(pcm) == 0 || len(rawAU) == 0 {
		return
	}
	if channels <= 0 {
		channels = 1
	}
	perSec := max(outRate, 1) * channels
	dur := time.Duration(len(pcm)) * time.Second / time.Duration(perSec)
	closed, dbfs, loud := rt.meter.addSamples(pcm, perSec)
	rt.noteWindow(closed, dbfs, loud)
	if loud && onLoud != nil {
		onLoud(at)
	}
	rt.ring.appendAAC(rawAU, dur, at)
}

// noteWindow logs the loud-window edges (called on the audio goroutine only).
func (rt *AudioTriggerRuntime) noteWindow(closed bool, dbfs float64, loud bool) {
	if !closed {
		return
	}
	rt.windows++
	if loud && !rt.prevLoud {
		rt.log.Info("audio trigger: loud window started",
			"dbfs", math.Round(dbfs*10)/10, "min_dbfs", rt.cfg.MinDBFS)
	} else if !loud && rt.prevLoud {
		rt.log.Info("audio trigger: loud window ended",
			"dbfs", math.Round(dbfs*10)/10)
	} else if rt.windows%10 == 0 {
		rt.log.Debug("audio level", "dbfs", math.Round(dbfs*10)/10)
	}
	rt.prevLoud = loud
}

// aacTriggerDecoder wraps the pure-Go AAC decoder (github.com/gen2brain/aac,
// MIT — no CGO, the static build stays CGO-free) for the loudness path: raw
// access units in — exactly what the RTP depacketizer yields and what the
// muxer's AAC track stores — interleaved 16-bit PCM out. Owned by the audio
// RTP callback goroutine, not safe for concurrent use.
type aacTriggerDecoder struct {
	dec *aac.Decoder
	dst []float32 // decode scratch, reused across AUs
	pcm []int16   // converted samples, reused across AUs

	rate     int // output sample rate per channel (SBR doubles the core rate)
	channels int // output channel count (PS expands mono HE-AAC v2 to stereo)
}

// newAACTriggerDecoder arms the AAC loudness path from the stream's
// AudioSpecificConfig (the SDP fmtp config, already marshaled by the caller).
func newAACTriggerDecoder(asc []byte) (*aacTriggerDecoder, error) {
	cfg, err := aac.ParseConfig(asc)
	if err != nil {
		return nil, fmt.Errorf("parse AudioSpecificConfig: %w", err)
	}
	dec, err := aac.NewDecoder(cfg)
	if err != nil {
		return nil, fmt.Errorf("create decoder: %w", err)
	}
	return &aacTriggerDecoder{dec: dec}, nil
}

// decode converts one access unit. Output rate/channels settle only once
// SBR/PS have signalled (HE-AAC doubles the rate, HE-AAC v2 expands mono to
// stereo), so they are re-read per call. The returned slice is owned by the
// decoder and valid until the next call.
func (d *aacTriggerDecoder) decode(au []byte) ([]int16, error) {
	f, err := d.dec.Decode(d.dst[:0], au)
	if err != nil {
		return nil, err
	}
	d.dst = f
	c := d.dec.Config()
	rate := c.SampleRate
	if c.SBR && c.ExtSampleRate > 0 {
		rate = c.ExtSampleRate
	}
	d.rate, d.channels = rate, max(c.Channels, 1)
	if cap(d.pcm) < len(f) {
		d.pcm = make([]int16, len(f))
	} else {
		d.pcm = d.pcm[:len(f)]
	}
	for i, s := range f {
		v := int32(s * 32767)
		switch {
		case v > 32767:
			v = 32767
		case v < -32768:
			v = -32768
		}
		d.pcm[i] = int16(v)
	}
	return d.pcm, nil
}

// MarkWritten flags the newest retained packet as written by the live path.
func (rt *AudioTriggerRuntime) MarkWritten() {
	rt.ring.markWritten()
}

// ClearWritten forgets the per-segment written markings after the caller's
// current segment closes (issue #498 — see audioRing.clearWritten).
func (rt *AudioTriggerRuntime) ClearWritten() {
	rt.ring.clearWritten()
}

// Drain returns the retained pre-trigger packets (oldest first) and clears
// the ring. The timelapse-exit flush writes the unwritten ones.
func (rt *AudioTriggerRuntime) Drain() []AudioSample {
	return rt.ring.drain()
}
