package setupguide

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRecommendProtocol(t *testing.T) {
	t.Parallel()
	cases := []struct {
		enc   string
		https bool
		want  string
	}{
		{"h264", true, "webrtc"},
		{"H264", false, "flv"},
		{"h265", true, "wasm"},
		{"HEVC", false, "wasm"},
		{"jpeg", true, "mjpeg"},
		{"mjpeg", false, "mjpeg"},
		{"", false, "auto"},
		{"unknown-codec", true, "auto"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, RecommendProtocol(tc.enc, tc.https), "%q https=%v", tc.enc, tc.https)
	}
}

func TestRecommendRecording(t *testing.T) {
	t.Parallel()
	const gb = int64(1) << 30
	cases := []struct {
		name      string
		cameras   int
		free      int64
		total     int64
		wantRec   bool
		wantInMsg string
	}{
		{"small fleet, plenty of space", 4, 500 * gb, 1000 * gb, true, "recording can stay on"},
		{"nearly full disk", 4, 50 * gb, 1000 * gb, false, "free space first"},
		{"large fleet", 20, 500 * gb, 1000 * gb, false, "live-only"},
		{"unknown disk size", 4, 0, 0, true, "recording can stay on"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, reason := RecommendRecording(tc.cameras, tc.free, tc.total)
			assert.Equal(t, tc.wantRec, rec)
			assert.Contains(t, reason, tc.wantInMsg)
		})
	}
}

func TestRecommendUsesFirstCamera(t *testing.T) {
	t.Parallel()
	r := Recommend([]CameraSample{{Encoding: "h264"}, {Encoding: "h265"}}, true, 500<<30, 1000<<30)
	assert.Equal(t, "webrtc", r.Protocol)
	assert.True(t, r.Recording)
}
