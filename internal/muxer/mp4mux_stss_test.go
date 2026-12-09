package muxer

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mediaprobe"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsSyncSample(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		data   []byte
		isH265 bool
		want   bool
	}{
		{"h264 idr", []byte{0x65, 0x88, 0x80}, false, true},
		{"h264 non-idr", []byte{0x41, 0x9a, 0x24}, false, false},
		{"h264 idr annex-b", []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88}, false, true},
		{"h264 idr annex-b 3byte", []byte{0x00, 0x00, 0x01, 0x65, 0x88}, false, true},
		{"h265 idr", []byte{0x26, 0x01, 0xaf}, true, true},
		{"h265 cra", []byte{0x2a, 0x01, 0xaf}, true, true},
		{"h265 non-irap", []byte{0x02, 0x01, 0xd0}, true, false},
		{"empty", nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isSyncSample(tc.data, tc.isH265))
		})
	}
}

// TestSyncSampleTable verifies that IDR/IRAP pictures land in the file's stss
// box, so parsers (mediaprobe, VOD fragmenter, merge) can find keyframes
// without reading media bytes.
func TestSyncSampleTable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "stss.mp4")

	m := NewMP4Muxer(path)
	trackID, err := m.AddH264Track(testSPS, testPPS)
	require.NoError(t, err)

	idr := []byte{0x65, 0x88, 0x80, 0x40}
	p := []byte{0x41, 0x9a, 0x24}
	for i, nalu := range [][]byte{idr, p, p, idr, p} {
		require.NoError(t, m.WriteSample(trackID, nalu, time.Duration(i)*33*time.Millisecond, 33*time.Millisecond))
	}
	require.NoError(t, m.Close())

	info, err := mediaprobe.ParseSegment(path)
	require.NoError(t, err, "muxer output must parse as a segment")
	assert.True(t, info.KeyframesFromStss, "stss must be present and used")
	require.Len(t, info.Samples, 5)
	want := []bool{true, false, false, true, false}
	for i, w := range want {
		assert.Equal(t, w, info.Samples[i].IsKeyFrame, fmt.Sprintf("sample %d", i))
	}
}

// TestNoStssWhenAllSync: an all-IDR track omits stss (the spec already means
// "every sample is a sync sample" when the box is absent), keeping the moov
// small.
func TestNoStssWhenAllSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "all-idr.mp4")

	m := NewMP4Muxer(path)
	trackID, err := m.AddH264Track(testSPS, testPPS)
	require.NoError(t, err)
	idr := []byte{0x65, 0x88, 0x80, 0x40}
	for i := range 3 {
		require.NoError(t, m.WriteSample(trackID, idr, time.Duration(i)*33*time.Millisecond, 33*time.Millisecond))
	}
	require.NoError(t, m.Close())

	info, err := mediaprobe.ParseSegment(path)
	require.NoError(t, err)
	assert.False(t, info.KeyframesFromStss, "all-sync track should omit stss")
}
