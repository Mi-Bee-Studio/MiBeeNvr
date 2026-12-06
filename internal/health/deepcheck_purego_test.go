package health

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	hi264enc "github.com/Eyevinn/hi264/pkg/encode"
	hi264yuv "github.com/Eyevinn/hi264/pkg/yuv"
	"github.com/gen2brain/h265/hevc"

	"github.com/stretchr/testify/require"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mediaprobe"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/muxer"
)

// ─── Segment builders (real decodable streams, our muxer) ──────────────────

// stripStartCodesH converts an Annex-B stream into raw NALUs.
func stripStartCodesH(t *testing.T, stream []byte) [][]byte {
	t.Helper()
	var nals [][]byte
	for _, nalu := range bytes.Split(stream, []byte{0, 0, 0, 1}) {
		if len(nalu) > 0 {
			nals = append(nals, nalu)
		}
	}
	if len(nals) == 0 {
		t.Fatal("no NALUs after stripping start codes")
	}
	return nals
}

// buildH265SegmentReal encodes 3 real intra frames (gen2brain encoder) and
// muxes them into an MP4 the same way the recorder does: parameter sets in
// hvcC, one slice NAL per sample.
func buildH265SegmentReal(t *testing.T, dir string) string {
	t.Helper()
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: 64, Height: 64, QP: 30})
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	const w, h = 64, 64
	var vps, sps, pps []byte
	var slices [][]byte
	for i := range 3 {
		frame := hevc.Frame{
			Y:       make([]byte, w*h),
			Cb:      make([]byte, (w/2)*(h/2)),
			Cr:      make([]byte, (w/2)*(h/2)),
			StrideY: w,
			StrideC: w / 2,
		}
		for j := range frame.Y {
			frame.Y[j] = byte((j*255/w + i*40) % 256)
		}
		nals, err := enc.Encode(frame)
		if err != nil {
			t.Fatalf("encode frame %d: %v", i, err)
		}
		for _, nal := range nals {
			b := hevc.MarshalNAL(nal)
			nalType := (uint16(b[0]) >> 1) & 0x3F
			switch {
			case nalType == 32 && vps == nil:
				vps = b
			case nalType == 33 && sps == nil:
				sps = b
			case nalType == 34 && pps == nil:
				pps = b
			default:
				slices = append(slices, b)
			}
		}
	}
	if vps == nil || sps == nil || pps == nil || len(slices) < 3 {
		t.Fatalf("encoder output incomplete: vps=%v sps=%v pps=%v slices=%d", vps != nil, sps != nil, pps != nil, len(slices))
	}

	path := filepath.Join(dir, "real_h265.mp4")
	m := muxer.NewMP4Muxer(path)
	trackID, err := m.AddH265Track(vps, sps, pps)
	if err != nil {
		t.Fatalf("add track: %v", err)
	}
	for i, s := range slices {
		if err := m.WriteSample(trackID, s, time.Duration(i)*33*time.Millisecond, 33*time.Millisecond); err != nil {
			t.Fatalf("write sample %d: %v", i, err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

// buildH264SegmentReal muxes one real hi264-encoded IDR (SPS/PPS in avcC).
func buildH264SegmentReal(t *testing.T, dir string) string {
	t.Helper()
	params := hi264enc.EncodeParams{Width: 64, Height: 64, QP: 30}
	grid, err := hi264yuv.ParseGrid("KWKW\nWKWK\nKWKW\nKWKW")
	if err != nil {
		t.Fatalf("parse grid: %v", err)
	}
	colors := hi264yuv.ColorMap{
		'K': {Y: 16, Cb: 128, Cr: 128},
		'W': {Y: 235, Cb: 128, Cr: 128},
	}
	sps, err := hi264enc.GenerateSPS(params)
	if err != nil {
		t.Fatalf("generate SPS: %v", err)
	}
	pps, err := hi264enc.GeneratePPS(params)
	if err != nil {
		t.Fatalf("generate PPS: %v", err)
	}
	idr, err := hi264enc.GenerateIDR(params, grid, colors, 0)
	if err != nil {
		t.Fatalf("generate IDR: %v", err)
	}
	spsNAL := stripStartCodesH(t, sps)[0]
	ppsNAL := stripStartCodesH(t, pps)[0]
	idrNAL := stripStartCodesH(t, idr)[0]

	path := filepath.Join(dir, "real_h264.mp4")
	m := muxer.NewMP4Muxer(path)
	trackID, err := m.AddH264Track(spsNAL, ppsNAL)
	if err != nil {
		t.Fatalf("add track: %v", err)
	}
	if err := m.WriteSample(trackID, idrNAL, 0, 33*time.Millisecond); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

// buildH265SegmentNoKeyframe muxes only non-IRAP slice NALs (TRAIL_R, type 1)
// — no sync anchor, so the pure-Go engine cannot start and must report
// unsupported rather than score garbage.
func buildH265SegmentNoKeyframe(t *testing.T, dir string) string {
	t.Helper()
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: 64, Height: 64, QP: 30})
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	frame := hevc.Frame{
		Y: make([]byte, 64*64), Cb: make([]byte, 32*32), Cr: make([]byte, 32*32),
		StrideY: 64, StrideC: 32,
	}
	nals, err := enc.Encode(frame)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var vps, sps, pps []byte
	var anySlice []byte
	for _, nal := range nals {
		b := hevc.MarshalNAL(nal)
		switch (uint16(b[0]) >> 1) & 0x3F {
		case 32:
			vps = b
		case 33:
			sps = b
		case 34:
			pps = b
		default:
			if anySlice == nil {
				anySlice = b
			}
		}
	}
	// Force the slice NAL header to TRAIL_R (type 1): 0x03.
	forced := append([]byte{0x03}, anySlice[1:]...)

	path := filepath.Join(dir, "nokey_h265.mp4")
	m := muxer.NewMP4Muxer(path)
	trackID, err := m.AddH265Track(vps, sps, pps)
	if err != nil {
		t.Fatalf("add track: %v", err)
	}
	if err := m.WriteSample(trackID, forced, 0, 33*time.Millisecond); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return path
}

// ─── Engine verdicts ────────────────────────────────────────────────────────

func TestDeepCheckPureGo_H265RealStreamOK(t *testing.T) {
	path := buildH265SegmentReal(t, t.TempDir())
	res, detail := deepCheckPureGo(context.Background(), path)
	if res != "ok" {
		t.Fatalf("result = %q detail=%q, want ok", res, detail)
	}
}

func TestDeepCheckPureGo_H264KeyframeOK(t *testing.T) {
	path := buildH264SegmentReal(t, t.TempDir())
	res, detail := deepCheckPureGo(context.Background(), path)
	if res != "ok" {
		t.Fatalf("result = %q detail=%q, want ok", res, detail)
	}
}

func TestDeepCheckPureGo_CorruptSliceIsDecodeError(t *testing.T) {
	path := buildH265SegmentReal(t, t.TempDir())

	// Corrupt the second sample's slice payload via the parsed sample table.
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	seg, err := mediaprobe.ParseSegment(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(seg.Samples) < 2 {
		t.Fatalf("samples = %d, want >= 2", len(seg.Samples))
	}
	off := seg.Samples[1].Offset + 4 + 3 // skip length prefix + NAL header
	if _, err := f.WriteAt([]byte{0xFF, 0xFF}, off); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	res, detail := deepCheckPureGo(context.Background(), path)
	if res != "decode_error" {
		t.Fatalf("result = %q detail=%q, want decode_error", res, detail)
	}
}

func TestDeepCheckPureGo_MalformedPrefixIsDecodeError(t *testing.T) {
	path := buildH265SegmentReal(t, t.TempDir())
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	seg, err := mediaprobe.ParseSegment(path)
	if err != nil {
		t.Fatal(err)
	}
	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], 0xFFFFFFF0)
	if _, err := f.WriteAt(prefix[:], seg.Samples[1].Offset); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	res, detail := deepCheckPureGo(context.Background(), path)
	if res != "decode_error" {
		t.Fatalf("result = %q detail=%q, want decode_error", res, detail)
	}
}

func TestDeepCheckPureGo_NoKeyframeIsUnsupported(t *testing.T) {
	path := buildH265SegmentNoKeyframe(t, t.TempDir())
	res, detail := deepCheckPureGo(context.Background(), path)
	if res != "unsupported" {
		t.Fatalf("result = %q detail=%q, want unsupported", res, detail)
	}
}

func TestDeepCheckPureGo_Vanished(t *testing.T) {
	res, detail := deepCheckPureGo(context.Background(), filepath.Join(t.TempDir(), "gone.mp4"))
	if res != "vanished" || detail != "" {
		t.Fatalf("result = %q detail=%q, want vanished", res, detail)
	}
}

// ─── Auditor integration: deep check runs with NO ffmpeg configured ────────

func TestRecordingAuditor_DeepCheckPureGoWithoutFFmpeg(t *testing.T) {
	bus := event.NewEventBus(16)
	m := metrics.NewMetrics()
	a := NewRecordingAuditor(bus, m) // no ffmpeg, pure-Go engine on (default)
	require.NotNil(t, a)
	require.NoError(t, a.Start(context.Background()))
	t.Cleanup(func() { _ = a.Stop() })

	path := buildH264SegmentReal(t, t.TempDir())
	bus.Publish(context.Background(), event.TopicSegmentCompleted, event.SegmentCompleted{
		CameraID: "cam-dc",
		FilePath: path,
	})
	require.Eventually(t, func() bool { return deepCheckResult(t, m, "ok") }, 3*time.Second, 20*time.Millisecond,
		"pure-Go engine must deep-check without any external binary")
}

// TestDeepCheckPureGo_AudioOnlyIsUnsupported: audio-only GB channels (pickup
// over GB28181) produce segments with no video track — the deep check must
// score them unsupported (nothing to decode), not decode_error (2026-12-06
// field case).
func TestDeepCheckPureGo_AudioOnlyIsUnsupported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio_only.mp4")
	m := muxer.NewMP4Muxer(path)
	trackID, err := m.AddAudioTrack("g711", []byte{1, 0x00, 0x00, 0x1F, 0x40})
	if err != nil {
		t.Fatalf("add audio track: %v", err)
	}
	for i := range 3 {
		if err := m.WriteSample(trackID, []byte{0xD5, 0x2C, 0x45, 0x7F}, time.Duration(i)*20*time.Millisecond, 20*time.Millisecond); err != nil {
			t.Fatalf("write sample %d: %v", i, err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	res, detail := deepCheckPureGo(context.Background(), path)
	if res != "unsupported" {
		t.Fatalf("result = %q detail=%q, want unsupported", res, detail)
	}
}
