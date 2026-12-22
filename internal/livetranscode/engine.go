package livetranscode

import (
	"context"
	"errors"
)

// Transcode engine identifiers (config transcode_engine values).
const (
	EngineKindFFmpeg = "ffmpeg"
	EngineKindAuto   = "auto"
	EngineKindNative = "native"
)

var (
	// ErrInputQueueFull is returned when a native transcode engine's bounded
	// input queue overflows. Dropping an HEVC access unit would corrupt the
	// reference chain, so overflow is fatal and lets the relay fall back.
	ErrInputQueueFull = errors.New("livetranscode: input queue full")
	// ErrNotStarted is returned by a native engine used before Start.
	ErrNotStarted = errors.New("livetranscode: engine not started")
	// ErrEngineStopped is returned after Stop or a fatal engine error.
	ErrEngineStopped = errors.New("livetranscode: engine stopped")
	// ErrMalformedNAL reports a NAL unit that cannot be parsed.
	ErrMalformedNAL = errors.New("livetranscode: malformed NAL unit")
	// ErrUnsupportedBitstream reports a valid-looking HEVC stream this
	// pipeline cannot normalize/transcode.
	ErrUnsupportedBitstream = errors.New("livetranscode: unsupported bitstream")
	// ErrResolutionChanged reports a mid-stream decoded resolution change.
	ErrResolutionChanged = errors.New("livetranscode: source resolution changed")
	// ErrColorRangeChanged reports a mid-stream video_full_range_flag change.
	ErrColorRangeChanged = errors.New("livetranscode: source color range changed")
)

// TimedAccessUnit is one encoded output access unit with its output PTS in
// 90 kHz ticks, relative to the first output frame and monotonically
// increasing at the preset frame cadence.
type TimedAccessUnit struct {
	PTS        int64
	AU         AccessUnit
	SourcePTS  int64 // source 90 kHz PTS mapped through Picture.Tag; -1 for duplicated frames
	Keyframe   bool
	Duplicated bool
}

// ParamSetSeeder is implemented by engines that can bootstrap their decoder
// from out-of-band SDP parameter sets (typical RTSP H.265 cameras carry
// VPS/SPS/PPS only in the SDP, not in every in-band IDR access unit).
type ParamSetSeeder interface {
	SeedParameterSets(vps, sps, pps []byte)
}

// Engine is the common contract implemented by both the FFmpeg subprocess
// backend and the in-process native backend. Relay code only depends on this
// interface, which keeps fallback and status reporting engine-agnostic.
type Engine interface {
	Start(ctx context.Context) error
	Stop() error
	// WriteInput enqueues one source access unit together with its source PTS
	// in 90 kHz ticks. Implementations must not block the StreamHub callback.
	WriteInput(pts int64, au AccessUnit) error
	// Output yields encoded H.264 access units with monotonic PTS. The channel
	// is closed when the engine exits (Stop, fatal error, or FFmpeg exit).
	Output() <-chan TimedAccessUnit
	ParamSets() ParamSets
	EncoderName() string
	PresetResolution() string
	// EngineType is "ffmpeg" or "native".
	EngineType() string
	// Degraded lists explicit capability degradations applied to this session
	// (for example bframes=0 or baseline fallback below 720p).
	Degraded() []string
	// Done is closed when the engine has exited. Err returns the fatal error
	// that caused a native engine to stop, if any.
	Done() <-chan struct{}
	Err() error
}
