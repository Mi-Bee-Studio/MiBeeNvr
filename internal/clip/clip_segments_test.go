package clip

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/muxer"
)

func TestCutSegmentsAcrossRecordings(t *testing.T) {
	dir := t.TempDir()
	first := buildH265(t, dir, 30, 10) // 0..990ms
	second := filepath.Join(dir, "src2.mp4")
	m := muxer.NewMP4Muxer(second)
	track, err := m.AddH265Track(tVPS, tSPS, tPPS)
	require.NoError(t, err)
	for i := range 30 {
		hdr := byte(0x03)
		if i%10 == 0 {
			hdr = 0x27
		}
		nalu := append([]byte{hdr, 0x9A, 0x02, 0x05}, bytes.Repeat([]byte{byte(i + 100)}, 64)...)
		require.NoError(t, m.WriteSample(track, nalu, time.Duration(i)*33*time.Millisecond, 33*time.Millisecond))
	}
	require.NoError(t, m.Close())

	out := filepath.Join(dir, "cross.mp4")
	res, err := CutSegments(context.Background(), out, []Part{
		{Path: first, Start: 100 * time.Millisecond, End: 600 * time.Millisecond},
		{Path: second, Start: 0, End: 400 * time.Millisecond},
	})
	require.NoError(t, err)
	assert.Greater(t, res.Duration, 900*time.Millisecond)
	assert.Less(t, res.Duration, 1200*time.Millisecond)
	info, err := merge.ParseSegment(out)
	require.NoError(t, err)
	require.NotEmpty(t, info.Samples)
	assert.True(t, info.Samples[0].IsKeyFrame)
}

func TestCutSegmentsRejectsMidFileLaterParts(t *testing.T) {
	dir := t.TempDir()
	a := buildH265(t, dir, 30, 10)
	_, err := CutSegments(context.Background(), filepath.Join(dir, "x.mp4"), []Part{
		{Path: a, Start: 0, End: 300 * time.Millisecond},
		{Path: a, Start: 100 * time.Millisecond, End: 500 * time.Millisecond},
	})
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(dir, "x.mp4"))
}

func TestCutSegmentsClampsEndToFileDuration(t *testing.T) {
	dir := t.TempDir()
	a := buildH265(t, dir, 30, 10) // ~990ms on disk
	out := filepath.Join(dir, "clamped.mp4")
	res, err := CutSegments(context.Background(), out, []Part{{Path: a, Start: 0, End: time.Hour}})
	require.NoError(t, err)
	assert.Less(t, res.Duration, 1100*time.Millisecond)
}

func TestFileDurationPrefersSampleSum(t *testing.T) {
	dir := t.TempDir()
	src := buildH265(t, dir, 30, 10)
	info, err := merge.ParseSegment(src)
	require.NoError(t, err)
	info.TotalDuration = 20 * time.Millisecond // stub mdhd seen on M5
	assert.Greater(t, fileDuration(info), 900*time.Millisecond)
}
