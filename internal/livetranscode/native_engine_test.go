package livetranscode

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/gen2brain/h265/hevc"
	"github.com/stretchr/testify/require"
)

func testNativePreset(res string) ResolvedPreset {
	return ResolvedPreset{
		Name: "generic", GopSeconds: 1, VideoBitrateKbps: 800, AudioBitrateKbps: 128,
		Resolution: res, Framerate: 30, Profile: "main", Bframes: 0,
	}
}

func newTestHEVCEncoder(t *testing.T, w, h int) *hevc.Encoder {
	t.Helper()
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: w, Height: h, QP: 26})
	require.NoError(t, err)
	return enc
}

func encodeTestHEVCAU(t *testing.T, enc *hevc.Encoder, w, h, tick int) AccessUnit {
	t.Helper()
	y := make([]byte, w*h)
	u := make([]byte, w/2*h/2)
	v := make([]byte, w/2*h/2)
	for i := range y {
		y[i] = byte((i*3 + tick*17) & 0xff)
	}
	for i := range u {
		u[i] = byte(100 + tick*5)
		v[i] = byte(150 - tick*3)
	}
	nals, err := enc.Encode(hevc.Frame{Y: y, Cb: u, Cr: v, StrideY: w, StrideC: w / 2})
	require.NoError(t, err)
	au := make(AccessUnit, 0, len(nals))
	for _, n := range nals {
		au = append(au, hevc.MarshalNAL(n))
	}
	return au
}

// collectTimed drains an engine output channel into a slice until the channel
// closes or stop is requested.
func collectTimed(t *testing.T, ch <-chan TimedAccessUnit) (get func() []TimedAccessUnit, stop func()) {
	t.Helper()
	var mu sync.Mutex
	var out []TimedAccessUnit
	done := make(chan struct{})
	go func() {
		defer close(done)
		for au := range ch {
			mu.Lock()
			out = append(out, au)
			mu.Unlock()
		}
	}()
	return func() []TimedAccessUnit {
			mu.Lock()
			defer mu.Unlock()
			cp := make([]TimedAccessUnit, len(out))
			copy(cp, out)
			return cp
		}, func() {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("timed out waiting for output collector")
			}
		}
}

func TestNativeTranscoder_BasicEncodeAndPTS(t *testing.T) {
	const w, h = 160, 96
	preset := testNativePreset("160x96")
	lt, err := NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: preset})
	require.NoError(t, err)
	require.Equal(t, "native", lt.EngineType())
	require.Contains(t, lt.Degraded(), "cabac=off below 1280x720 (baseline)")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, lt.Start(ctx))
	getOut, waitCollector := collectTimed(t, lt.Output())

	enc := newTestHEVCEncoder(t, w, h)
	for i := range 5 {
		require.NoError(t, lt.WriteInput(int64(i)*3000, encodeTestHEVCAU(t, enc, w, h, i)))
	}
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer flushCancel()
	require.NoError(t, lt.Flush(flushCtx))
	require.NoError(t, lt.Stop())
	waitCollector()

	outs := getOut()
	require.Len(t, outs, 5)
	for i, out := range outs {
		require.Equal(t, int64(i)*3000, out.PTS, "output %d PTS", i)
		require.Equal(t, int64(i)*3000, out.SourcePTS, "output %d source PTS", i)
		require.False(t, out.Duplicated)
		require.NotEmpty(t, out.AU)
	}
	require.True(t, outs[0].Keyframe, "first AU must be IDR")
	require.False(t, outs[1].Keyframe, "second AU should be P (GOP=30)")
	hasType := func(au AccessUnit, typ int) bool {
		for _, n := range au {
			if len(n) > 0 && int(n[0]&0x1f) == typ {
				return true
			}
		}
		return false
	}
	require.True(t, hasType(outs[0].AU, 7), "first AU must carry SPS")
	require.True(t, hasType(outs[0].AU, 8), "first AU must carry PPS")
	require.True(t, hasType(outs[0].AU, 5), "first AU must carry IDR slice")

	ps := lt.ParamSets()
	require.NotEmpty(t, ps.SPS)
	require.NotEmpty(t, ps.PPS)
	var parsed h264.SPS
	require.NoError(t, parsed.Unmarshal(ps.SPS))
	require.Equal(t, w, parsed.Width())
	require.Equal(t, h, parsed.Height())
	require.Equal(t, uint8(66), parsed.ProfileIdc, "below 720p must fall back to Baseline/CAVLC")
	require.Equal(t, "h264enc", lt.EncoderName())
	require.Equal(t, "160x96", lt.PresetResolution())
	require.NoError(t, lt.Err())
}

func TestNativeTranscoder_LowFramerateDuplicatesAndHighFramerateDrops(t *testing.T) {
	const w, h = 160, 96
	preset := testNativePreset("160x96")

	t.Run("low fps duplicates", func(t *testing.T) {
		lt, err := NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: preset})
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		require.NoError(t, lt.Start(ctx))
		getOut, waitCollector := collectTimed(t, lt.Output())
		enc := newTestHEVCEncoder(t, w, h)
		require.NoError(t, lt.WriteInput(0, encodeTestHEVCAU(t, enc, w, h, 0)))
		require.NoError(t, lt.WriteInput(9000, encodeTestHEVCAU(t, enc, w, h, 1)))
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer flushCancel()
		require.NoError(t, lt.Flush(flushCtx))
		require.NoError(t, lt.Stop())
		waitCollector()
		outs := getOut()
		require.Len(t, outs, 4, "10fps source at 30fps output must fill duplicate frames")
		wantPTS := []int64{0, 3000, 6000, 9000}
		srcPTS := []int64{0, -1, -1, 9000}
		dup := []bool{false, true, true, false}
		for i := range outs {
			require.Equal(t, wantPTS[i], outs[i].PTS, "slot %d", i)
			require.Equal(t, srcPTS[i], outs[i].SourcePTS, "source pts %d", i)
			require.Equal(t, dup[i], outs[i].Duplicated, "duplicated %d", i)
		}
	})

	t.Run("high fps drops", func(t *testing.T) {
		lt, err := NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: preset})
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		require.NoError(t, lt.Start(ctx))
		getOut, waitCollector := collectTimed(t, lt.Output())
		enc := newTestHEVCEncoder(t, w, h)
		for i := range 5 {
			require.NoError(t, lt.WriteInput(int64(i)*1500, encodeTestHEVCAU(t, enc, w, h, i)))
		}
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer flushCancel()
		require.NoError(t, lt.Flush(flushCtx))
		require.NoError(t, lt.Stop())
		waitCollector()
		outs := getOut()
		require.Len(t, outs, 3, "60fps source at 30fps output must drop half the frames before encoding")
		require.Equal(t, []int64{0, 3000, 6000}, []int64{outs[0].PTS, outs[1].PTS, outs[2].PTS})
		require.Equal(t, []int64{0, 1500, 4500}, []int64{outs[0].SourcePTS, outs[1].SourcePTS, outs[2].SourcePTS})
	})
}

func TestNativeTranscoder_InputOverflowResyncsUntilIDR(t *testing.T) {
	const w, h = 160, 96
	lt, err := NewNativeTranscoder(TranscoderConfig{
		InputCodec: CodecH265, Preset: testNativePreset("160x96"),
		Native: NativeOptions{QueueSize: 1, OutputQueueSize: 1},
	})
	require.NoError(t, err)
	require.NoError(t, lt.Start(context.Background()))
	getOut, waitCollector := collectTimed(t, lt.Output())

	enc := newTestHEVCEncoder(t, w, h)
	// Frame 0 is the sync IDR; the rest are non-IRAP P slices.
	require.NoError(t, lt.WriteInput(0, encodeTestHEVCAU(t, enc, w, h, 0)))
	pFrames := make([]AccessUnit, 16)
	for i := range pFrames {
		pFrames[i] = encodeTestHEVCAU(t, enc, w, h, i+1)
	}
	// A tight burst overflows the 1-slot queue while the worker is still on
	// the first AU. Every write must succeed (nil error) with drops counted —
	// the old fatal path killed the engine and forced a mid-stream FFmpeg
	// fallback on every host scheduling pause longer than the queue horizon.
	for i, au := range pFrames {
		require.NoError(t, lt.WriteInput(int64(i+1)*3000, au), "frame %d", i+1)
	}
	require.True(t, lt.resync.Load(), "overflow must enter the resync window")
	require.NoError(t, lt.Err(), "overflow must not fail the engine")

	// A fresh encoder's first frame is a new IDR: it restarts the reference
	// chain and closes the resync window.
	idrEnc := newTestHEVCEncoder(t, w, h)
	idr := encodeTestHEVCAU(t, idrEnc, w, h, 100)
	require.NoError(t, lt.WriteInput(30*90000, idr))
	require.False(t, lt.resync.Load(), "IRAP must close the resync window")

	st := lt.Stats()
	require.GreaterOrEqual(t, st.Resyncs, int64(1), "expected one resync gap")
	require.GreaterOrEqual(t, st.InputDropped, int64(1), "expected dropped AUs")

	flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer flushCancel()
	require.NoError(t, lt.Flush(flushCtx))
	require.NoError(t, lt.Stop())
	waitCollector()

	// The engine survived the stall: no fatal error, and it produced output.
	require.NoError(t, lt.Err())
	require.NotEmpty(t, getOut(), "engine must keep producing after resync")
}

func TestNativeTranscoder_ValidationAndLifecycleErrors(t *testing.T) {
	_, err := NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: func() ResolvedPreset {
		p := testNativePreset("160x96")
		p.Profile = "high"
		return p
	}()})
	require.Error(t, err, "strict native constructor must reject profile=high")

	_, err = NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: testNativePreset("161x96")})
	require.Error(t, err)

	lt, err := NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: testNativePreset("160x96")})
	require.NoError(t, err)
	require.Error(t, lt.WriteInput(0, AccessUnit{{1, 2}}), "write before Start must fail")
	require.NoError(t, lt.Stop(), "Stop before Start must be safe")

	require.NoError(t, lt.Start(context.Background()))
	getOut, waitCollector := collectTimed(t, lt.Output())
	// A forbidden-bit NAL header is rejected asynchronously by the worker; the
	// failure surfaces through Done/Err so auto mode can fall back to FFmpeg.
	_ = lt.WriteInput(0, AccessUnit{{0x80, 0x01}})
	select {
	case <-lt.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("engine must stop after malformed input")
	}
	require.Error(t, lt.Err())
	require.NoError(t, lt.Stop())
	waitCollector()
	require.Empty(t, getOut())
	require.Error(t, lt.WriteInput(0, AccessUnit{{1, 2}}), "write after Stop must fail")
}

func TestNativeTranscoder_DropsMidGOPBeforeSync(t *testing.T) {
	const w, h = 160, 96
	lt, err := NewNativeTranscoder(TranscoderConfig{
		InputCodec: CodecH265, Preset: testNativePreset("160x96"),
		Native: NativeOptions{QueueSize: 16, OutputQueueSize: 8},
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, lt.Start(ctx))
	getOut, waitCollector := collectTimed(t, lt.Output())

	enc := newTestHEVCEncoder(t, w, h)
	valid := encodeTestHEVCAU(t, enc, w, h, 3)
	var paramsOnly, vclOnly AccessUnit
	for _, n := range valid {
		typ := int((n[0] >> 1) & 0x3f)
		if typ == 32 || typ == 33 || typ == 34 {
			paramsOnly = append(paramsOnly, append([]byte(nil), n...))
		} else if typ <= 31 {
			cp := append([]byte(nil), n...)
			// Rewrite the NAL header to TRAIL_R (type 1), simulating a
			// non-IRAP slice received when joining a stream mid-GOP.
			cp[0] = (cp[0] & 0x81) | (1 << 1)
			vclOnly = append(vclOnly, cp)
		}
	}
	require.NotEmpty(t, paramsOnly)
	require.NotEmpty(t, vclOnly)

	require.NoError(t, lt.WriteInput(0, paramsOnly))
	require.NoError(t, lt.WriteInput(3000, vclOnly))
	require.NoError(t, lt.WriteInput(6000, valid))
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer flushCancel()
	require.NoError(t, lt.Flush(flushCtx))
	require.NoError(t, lt.Stop())
	waitCollector()
	outs := getOut()
	require.Len(t, outs, 1, "pre-sync non-IRAP VCL must be dropped, not decoded")
	require.Equal(t, int64(6000), outs[0].SourcePTS)
	require.NoError(t, lt.Err())
	require.Equal(t, int64(1), lt.Stats().PreSyncDropped)
}

func TestNativeTranscoder_SeedParameterSets(t *testing.T) {
	const w, h = 160, 96
	lt, err := NewNativeTranscoder(TranscoderConfig{
		InputCodec: CodecH265, Preset: testNativePreset("160x96"),
		Native: NativeOptions{QueueSize: 16, OutputQueueSize: 8},
	})
	require.NoError(t, err)
	enc := newTestHEVCEncoder(t, w, h)
	frames := make([]AccessUnit, 3)
	var vps, sps, pps []byte
	for i := range frames {
		full := encodeTestHEVCAU(t, enc, w, h, i)
		for _, n := range full {
			typ := int((n[0] >> 1) & 0x3f)
			if typ >= 32 {
				switch typ {
				case 32:
					vps = append([]byte(nil), n...)
				case 33:
					sps = append([]byte(nil), n...)
				case 34:
					pps = append([]byte(nil), n...)
				}
				continue
			}
			frames[i] = append(frames[i], append([]byte(nil), n...))
		}
		require.NotEmpty(t, frames[i])
	}
	require.NotEmpty(t, vps)
	require.NotEmpty(t, sps)
	require.NotEmpty(t, pps)
	lt.SeedParameterSets(vps, sps, pps)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, lt.Start(ctx))
	getOut, waitCollector := collectTimed(t, lt.Output())
	for i, au := range frames {
		require.NoError(t, lt.WriteInput(int64(i)*3000, au))
	}
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer flushCancel()
	require.NoError(t, lt.Flush(flushCtx))
	require.NoError(t, lt.Stop())
	waitCollector()
	outs := getOut()
	require.Len(t, outs, 3, "seeded parameter sets must allow slice-only AUs to decode")
	require.Equal(t, int64(0), outs[0].PTS)
	require.Equal(t, int64(3000), outs[1].PTS)
	require.Equal(t, int64(6000), outs[2].PTS)
	require.NoError(t, lt.Err())
}
