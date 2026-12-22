package timelapse

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/muxer"
	"github.com/stretchr/testify/require"
)

func buildProbeTestMP4(t *testing.T, path string) {
	t.Helper()
	sps := []byte{0x67, 0x42, 0x00, 0x0a, 0xe2, 0x40, 0x40, 0x04, 0x00, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0xc8, 0x40}
	pps := []byte{0x68, 0xce, 0x38, 0x80}
	m := muxer.NewMP4Muxer(path)
	trackID, err := m.AddH264Track(sps, pps)
	require.NoError(t, err)
	for i := range 30 {
		nalu := []byte{0x41, 0x10, 0x00, byte(i)}
		require.NoError(t, m.WriteSample(trackID, nalu, time.Duration(i)*33*time.Millisecond, 33*time.Millisecond))
	}
	require.NoError(t, m.Close())
}

func installFakeFFprobe(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "called")
	script := "#!/bin/sh\ntouch " + marker + "\n" + body + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}

func TestProbeSegmentMetadata_PureGoOnly(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "seg.mp4")
	buildProbeTestMP4(t, valid)

	// Pure-Go probe reads the MP4 without touching any external binary.
	marker := installFakeFFprobe(t, `printf '{"streams":[{"codec_name":"h264","width":999,"height":999}]}'`)
	w, h, codec, err := probeSegmentMetadata(valid)
	require.NoError(t, err)
	require.Equal(t, "h264", codec)
	require.GreaterOrEqual(t, w, 0)
	require.GreaterOrEqual(t, h, 0)
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist, "valid MP4 must not invoke ffprobe")

	// Non-MP4 input errors instead of falling back to ffprobe.
	garbage := filepath.Join(dir, "garbage.bin")
	require.NoError(t, os.WriteFile(garbage, []byte("not a video"), 0o644))
	_, _, _, err = probeSegmentMetadata(garbage)
	require.Error(t, err)
	_, statErr = os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist, "non-MP4 input must not fall back to ffprobe")

	// Frame count uses mediaprobe stsz SampleCount (no ffprobe -count_frames).
	n, err := probeVideoFrameCount(valid)
	require.NoError(t, err)
	require.Equal(t, 30, n)
	_, err = probeVideoFrameCount(garbage)
	require.Error(t, err)
	_, statErr = os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist, "frame count must not invoke ffprobe")
}

func TestCheckSegmentCompatibility_PureGo(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.mp4")
	b := filepath.Join(dir, "b.mp4")
	buildProbeTestMP4(t, a)
	buildProbeTestMP4(t, b)
	segs := []model.Recording{{ID: "a", FilePath: a}, {ID: "b", FilePath: b}}
	ok, err := checkSegmentCompatibility(context.Background(), segs)
	require.NoError(t, err)
	require.True(t, ok)
}
