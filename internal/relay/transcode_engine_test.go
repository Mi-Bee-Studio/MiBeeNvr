package relay

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/livetranscode"
	"github.com/gen2brain/h265/hevc"
	"github.com/stretchr/testify/require"
)

func nativeRelayPreset() ResolvedPreset {
	return ResolvedPreset{
		Name: "generic", GopSeconds: 1, VideoBitrateKbps: 800, AudioBitrateKbps: 128,
		Resolution: "160x96", Framerate: 30, Profile: "main", Bframes: 0,
	}
}

func TestPlanTranscodeEngine(t *testing.T) {
	p := nativeRelayPreset()

	plan, err := planTranscodeEngine("", p, "amd64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindFFmpeg, plan.engine)
	require.Empty(t, plan.fallbackReason)

	plan, err = planTranscodeEngine("ffmpeg", p, "amd64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindFFmpeg, plan.engine)

	plan, err = planTranscodeEngine("native", p, "amd64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindNative, plan.engine)
	require.Contains(t, plan.degraded, "cabac=off below 1280x720 (baseline)")

	plan, err = planTranscodeEngine("auto", p, "amd64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindNative, plan.engine)

	plan, err = planTranscodeEngine("auto", nativeRelayPreset(), "arm64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindFFmpeg, plan.engine)
	require.Contains(t, plan.fallbackReason, "unsupported_arch:arm64")

	high := nativeRelayPreset()
	high.Profile = "high"
	plan, err = planTranscodeEngine("auto", high, "amd64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindFFmpeg, plan.engine)
	require.Contains(t, plan.fallbackReason, "profile_high")

	_, err = planTranscodeEngine("native", high, "amd64")
	require.Error(t, err)
	require.Contains(t, err.Error(), "profile_high")
	require.True(t, errors.Is(err, errPermanent))

	bf := nativeRelayPreset()
	bf.Bframes = 2
	plan, err = planTranscodeEngine("native", bf, "amd64")
	require.NoError(t, err)
	require.Equal(t, livetranscode.EngineKindNative, plan.engine)
	require.Contains(t, plan.degraded, "bframes=0 (requested 2)")

	_, err = planTranscodeEngine("bogus", p, "amd64")
	require.Error(t, err)
}

func TestConnectWithTranscode_AutoFallsBackOnNativeError(t *testing.T) {
	target := NewPushTarget("cam1", PushTargetConfig{ID: "t1", TranscodeEngine: "auto"}, newHubForRelay(), nil)
	var calls []transcodePlan
	err := target.connectWithTranscode(context.Background(), nativeRelayPreset(), "auto", func(_ context.Context, plan transcodePlan) error {
		calls = append(calls, plan)
		if plan.engine == livetranscode.EngineKindNative {
			return fmt.Errorf("%w: native boom", errNativeEngine)
		}
		return nil
	})
	require.NoError(t, err)
	require.Len(t, calls, 2)
	require.Equal(t, livetranscode.EngineKindNative, calls[0].engine)
	require.Equal(t, livetranscode.EngineKindFFmpeg, calls[1].engine)
	require.Contains(t, target.Status().TranscodeFallbackReason, "native boom")
}

func TestConnectWithTranscode_AutoCapabilityFallback(t *testing.T) {
	high := nativeRelayPreset()
	high.Profile = "high"
	target := NewPushTarget("cam1", PushTargetConfig{ID: "t1", TranscodeEngine: "auto"}, newHubForRelay(), nil)
	var calls []transcodePlan
	// Force the planner to see arm64 so the capability fallback is
	// deterministic regardless of the machine running the test.
	target.transcodeArch = "arm64"
	err := target.connectWithTranscode(context.Background(), high, "auto", func(_ context.Context, plan transcodePlan) error {
		calls = append(calls, plan)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, calls, 1)
	require.Equal(t, livetranscode.EngineKindFFmpeg, calls[0].engine)
	require.Contains(t, target.Status().TranscodeFallbackReason, "unsupported_arch:arm64")
}

func TestConnectWithTranscode_StrictNativeFailureIsPermanent(t *testing.T) {
	target := NewPushTarget("cam1", PushTargetConfig{ID: "t1", TranscodeEngine: "native"}, newHubForRelay(), nil)
	count := 0
	err := target.connectWithTranscode(context.Background(), nativeRelayPreset(), "native", func(context.Context, transcodePlan) error {
		count++
		return fmt.Errorf("%w: strict failure", errNativeEngine)
	})
	require.Error(t, err)
	require.ErrorIs(t, err, errPermanent)
	require.Equal(t, 1, count)
}

func TestTargetConfigEqual_TranscodeEngine(t *testing.T) {
	a := PushTargetConfig{ID: "a", Protocol: "rtmp", URL: "rtmp://h/l/k", Enabled: true, TranscodeEngine: "ffmpeg"}
	b := a
	b.TranscodeEngine = "native"
	require.False(t, targetConfigEqual(a, b))
}

func TestPushTarget_Status_EngineAndFallbackFields(t *testing.T) {
	target := NewPushTarget("cam1", PushTargetConfig{ID: "t1"}, nil, nil)
	target.setFallbackReason("profile_high")
	require.Equal(t, "profile_high", target.Status().TranscodeFallbackReason)

	fake := &fakeRelayEngine{encoderName: "h264enc", engineType: "native", degraded: []string{"bframes=0 (requested 2)"}}
	target.activeTranscoder.Store(&activeTranscodeState{
		engine: fake, engineType: "native", degraded: []string{"bframes=0 (requested 2)"},
	})
	st := target.Status()
	require.Equal(t, "native", st.TranscodeEngine)
	require.Equal(t, "active_sw", st.TranscodeStatus)
	require.Equal(t, []string{"bframes=0 (requested 2)"}, st.TranscodeDegraded)
}

// fakeRelayEngine is a minimal Engine implementation for status/fallback unit
// tests; the full native path is exercised separately with the real engine.
type fakeRelayEngine struct {
	encoderName string
	engineType  string
	degraded    []string
	out         chan livetranscode.TimedAccessUnit
	done        chan struct{}
	startErr    error
	mu          sync.Mutex
	stopOnce    sync.Once
}

func newFakeRelayEngine(engineType string) *fakeRelayEngine {
	return &fakeRelayEngine{
		encoderName: "libx264", engineType: engineType,
		out: make(chan livetranscode.TimedAccessUnit, 4), done: make(chan struct{}),
	}
}

func (f *fakeRelayEngine) Start(context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	return nil
}
func (f *fakeRelayEngine) Stop() error {
	f.stopOnce.Do(func() { close(f.done) })
	return nil
}
func (f *fakeRelayEngine) WriteInput(int64, livetranscode.AccessUnit) error { return nil }
func (f *fakeRelayEngine) Output() <-chan livetranscode.TimedAccessUnit {
	return f.out
}
func (f *fakeRelayEngine) ParamSets() livetranscode.ParamSets {
	return livetranscode.ParamSets{SPS: rlSPS, PPS: rlPPS}
}
func (f *fakeRelayEngine) EncoderName() string {
	if f.encoderName != "" {
		return f.encoderName
	}
	return "libx264"
}
func (f *fakeRelayEngine) PresetResolution() string { return "160x96" }
func (f *fakeRelayEngine) EngineType() string       { return f.engineType }
func (f *fakeRelayEngine) Degraded() []string       { return f.degraded }
func (f *fakeRelayEngine) Done() <-chan struct{}    { return f.done }
func (f *fakeRelayEngine) Err() error               { return nil }

func makeRelayTestHEVC(t *testing.T, w, h int) func(tick int) [][]byte {
	t.Helper()
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: w, Height: h, QP: 26})
	require.NoError(t, err)
	return func(tick int) [][]byte {
		y := make([]byte, w*h)
		u := make([]byte, w/2*h/2)
		v := make([]byte, w/2*h/2)
		for i := range y {
			y[i] = byte((i*5 + tick*13) & 0xff)
		}
		for i := range u {
			u[i] = 120
			v[i] = 140
		}
		nals, err := enc.Encode(hevc.Frame{Y: y, Cb: u, Cr: v, StrideY: w, StrideC: w / 2})
		require.NoError(t, err)
		au := make([][]byte, 0, len(nals))
		for _, n := range nals {
			au = append(au, hevc.MarshalNAL(n))
		}
		return au
	}
}

func TestConnectRTMPWithTranscode_NativePath(t *testing.T) {
	srv := startFakeRTMPServer(t)
	hub := newHubForRelay()
	reg := &PresetRegistry{presets: map[string]Preset{
		"generic": {Name: "generic", GopSeconds: 1, VideoBitrateKbps: 800, AudioBitrateKbps: 128,
			Resolution: "160x96", Framerate: 30, Profile: "main", Bframes: 0},
	}}
	target := NewPushTarget("cam1", PushTargetConfig{
		ID: "native-rtmp", Protocol: "rtmp",
		URL:             "rtmp://" + srv.addr() + "/live/key",
		TranscodePolicy: "auto", TranscodeEngine: "native",
	}, hub, func() ([]byte, []byte, bool) { return nil, nil, false })
	target.SetPresetRegistry(reg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- target.connectRTMP(ctx) }()

	gen := makeRelayTestHEVC(t, 160, 96)
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for tick := 0; ; tick++ {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				hub.Broadcast(int64(tick)*3000, gen(tick), true)
			}
		}
	}()

	require.Eventually(t, func() bool {
		return srv.videoMsgs.Load() >= 1 && target.Status().Status == StatusStreaming
	}, 8*time.Second, 50*time.Millisecond, "native transcode path must publish video to the RTMP server")
	st := target.Status()
	require.Equal(t, "native", st.TranscodeEngine)
	require.Contains(t, st.TranscodeDegraded, "cabac=off below 1280x720 (baseline)")
	require.Empty(t, st.TranscodeFallbackReason)

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("connectRTMP did not return after cancel")
	}
}

func TestConnectRTMPWithTranscode_AutoFallbackToFFmpegEngine(t *testing.T) {
	srv := startFakeRTMPServer(t)
	hub := newHubForRelay()
	reg := &PresetRegistry{presets: map[string]Preset{
		"generic": {Name: "generic", GopSeconds: 1, VideoBitrateKbps: 800, AudioBitrateKbps: 128,
			Resolution: "160x96", Framerate: 30, Profile: "main", Bframes: 0},
	}}
	target := NewPushTarget("cam1", PushTargetConfig{
		ID: "auto-rtmp", Protocol: "rtmp",
		URL:             "rtmp://" + srv.addr() + "/live/key",
		TranscodePolicy: "auto", TranscodeEngine: "auto",
	}, hub, func() ([]byte, []byte, bool) { return nil, nil, false })
	target.SetPresetRegistry(reg)

	failNative := true
	target.engineFactory = func(kind string, _ livetranscode.TranscoderConfig) (livetranscode.Engine, error) {
		if kind == livetranscode.EngineKindNative {
			if failNative {
				return nil, errors.New("simulated native init failure")
			}
			return nil, errors.New("unexpected second native attempt")
		}
		fe := newFakeRelayEngine(livetranscode.EngineKindFFmpeg)
		fe.out <- livetranscode.TimedAccessUnit{PTS: 0, AU: [][]byte{rlSPS, rlPPS, rlIDR}, Keyframe: true}
		return fe, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- target.connectRTMP(ctx) }()

	require.Eventually(t, func() bool {
		return srv.videoMsgs.Load() >= 1 && target.Status().Status == StatusStreaming
	}, 5*time.Second, 50*time.Millisecond, "auto mode must fall back to FFmpeg after native failure")
	st := target.Status()
	require.Equal(t, "ffmpeg", st.TranscodeEngine)
	require.Contains(t, st.TranscodeFallbackReason, "simulated native init failure")

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("connectRTMP did not return after cancel")
	}
}

var _ = config.PushTargetConfig{}
