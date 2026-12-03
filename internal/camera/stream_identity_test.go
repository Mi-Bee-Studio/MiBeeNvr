package camera

import (
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

func TestCanonicalStreamURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", "  ", ""},
		{"relative path", "/stream", ""},
		{"no host", "rtsp://", ""},
		{"verbatim", "rtsp://cam.local:8554/live/main?transport=tcp", "rtsp://cam.local:8554/live/main?transport=tcp"},
		{"default rtsp port elided", "rtsp://192.0.2.5:554/stream", "rtsp://192.0.2.5/stream"},
		{"default http port elided", "http://192.0.2.5:80/snapshot.jpg", "http://192.0.2.5/snapshot.jpg"},
		{"other port kept", "http://192.0.2.5:8080/snapshot.jpg", "http://192.0.2.5:8080/snapshot.jpg"},
		{"host lowercased", "rtsp://CAM.Local/stream", "rtsp://cam.local/stream"},
		{"credentials dropped", "rtsp://admin:secret@192.0.2.5/stream", "rtsp://192.0.2.5/stream"},
		{"surrounding whitespace trimmed", "  rtsp://192.0.2.5/stream\n", "rtsp://192.0.2.5/stream"},
		{"ipv6 literal bracketed", "rtsp://[2001:db8::5]:554/stream", "rtsp://[2001:db8::5]/stream"},
		{"ipv6 literal with port", "rtsp://[2001:db8::5]:8554/stream", "rtsp://[2001:db8::5]:8554/stream"},
		{"no path", "rtsp://192.0.2.5", "rtsp://192.0.2.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, canonicalStreamURL(tc.raw))
		})
	}

	// The path and query select the stream: differing ones never compare equal.
	require.NotEqual(t, canonicalStreamURL("rtsp://192.0.2.5/main"), canonicalStreamURL("rtsp://192.0.2.5/sub"))
	require.NotEqual(t, canonicalStreamURL("rtsp://192.0.2.5/a?ch=1"), canonicalStreamURL("rtsp://192.0.2.5/a?ch=2"))
}

func TestSameStreamIdentity(t *testing.T) {
	t.Parallel()
	rtsp := func(url string) *config.CameraConfig {
		return &config.CameraConfig{Protocol: string(model.ProtoRTSP), URL: url}
	}
	camera := func(mutate func(*config.CameraConfig)) *config.CameraConfig {
		c := &config.CameraConfig{Protocol: string(model.ProtoRTSP), URL: "rtsp://192.0.2.5/stream"}
		mutate(c)
		return c
	}
	const gbDev, gbCh1, gbCh2 = "34020000001310000001", "34020000001320000001", "34020000001320000002"
	gb := func(id, deviceID, channelID string) *config.CameraConfig {
		return &config.CameraConfig{
			Protocol: string(model.ProtoGB28181), ID: id,
			GB28181: config.GB28181ChannelConfig{DeviceID: deviceID, ChannelID: channelID},
		}
	}

	cases := []struct {
		name     string
		existing *config.CameraConfig
		cam      *config.CameraConfig
		same     bool
	}{
		{
			name:     "rtsp: same stream under another ID",
			existing: rtsp("rtsp://192.0.2.5/stream"),
			cam:      camera(func(c *config.CameraConfig) { c.ID = "cam-fresh" }),
			same:     true,
		},
		{
			name:     "rtsp: default port and credentials do not tell streams apart",
			existing: rtsp("rtsp://admin:pw@192.0.2.5:554/stream"),
			cam:      rtsp("rtsp://192.0.2.5/stream"),
			same:     true,
		},
		{
			name:     "rtsp: another channel of the same device",
			existing: rtsp("rtsp://192.0.2.5/stream"),
			cam:      rtsp("rtsp://192.0.2.5/sub"),
		},
		{
			name:     "rtsp: an empty URL is no identity",
			existing: rtsp(""),
			cam:      rtsp(""),
		},
		{
			name:     "rtsp: an audio device over a video camera's stream is its own camera",
			existing: rtsp("rtsp://192.0.2.5/stream"),
			cam: camera(func(c *config.CameraConfig) {
				c.Encoding = string(model.FormatAudio)
			}),
		},
		{
			name: "rtsp: a video camera beside the audio device of its stream",
			existing: camera(func(c *config.CameraConfig) {
				c.Encoding = string(model.FormatAudio)
			}),
			cam: rtsp("rtsp://192.0.2.5/stream"),
		},
		{
			name:     "http: same snapshot URL",
			existing: &config.CameraConfig{Protocol: string(model.ProtoHTTP), URL: "http://192.0.2.5:80/frame.jpg"},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoHTTP), URL: "http://192.0.2.5/frame.jpg"},
			same:     true,
		},
		{
			name:     "protocols never mix",
			existing: rtsp("rtsp://192.0.2.5/stream"),
			cam:      &config.CameraConfig{Protocol: string(model.ProtoHTTP), URL: "rtsp://192.0.2.5/stream"},
		},
		{
			name:     "xiaomi: same device and lens",
			existing: &config.CameraConfig{Protocol: string(model.ProtoXiaomi), URL: "xiaomi://655448418"},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoXiaomi), DID: "655448418"},
			same:     true,
		},
		{
			name:     "xiaomi: \"0\" names the main lens too",
			existing: &config.CameraConfig{Protocol: string(model.ProtoXiaomi), URL: "xiaomi://655448418", Channel: "0"},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoXiaomi), URL: "xiaomi://655448418"},
			same:     true,
		},
		{
			name:     "xiaomi: the second lens is another camera",
			existing: &config.CameraConfig{Protocol: string(model.ProtoXiaomi), URL: "xiaomi://655448418"},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoXiaomi), URL: "xiaomi://655448418", Channel: "1"},
		},
		{
			name:     "xiaomi: unknown device is no identity",
			existing: &config.CameraConfig{Protocol: string(model.ProtoXiaomi)},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoXiaomi)},
		},
		{
			name:     "gb28181: same device and channel under another ID",
			existing: gb("gb-34020000001320000001", gbDev, gbCh1),
			cam:      gb("cam-manual", gbDev, gbCh1),
			same:     true,
		},
		{
			name:     "gb28181: another channel of the device",
			existing: gb("", gbDev, gbCh1),
			cam:      gb("", gbDev, gbCh2),
		},
		{
			name:     "gb28181: an unbound camera is no identity",
			existing: gb("gb-loose", "", gbCh1),
			cam:      gb("", "", gbCh1),
		},
		{
			name:     "rtmp: same stream key",
			existing: &config.CameraConfig{Protocol: string(model.ProtoRTMP), StreamKey: "porch"},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoRTMP), StreamKey: "porch"},
			same:     true,
		},
		{
			name:     "rtmp: another stream key",
			existing: &config.CameraConfig{Protocol: string(model.ProtoRTMP), StreamKey: "porch"},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoRTMP), StreamKey: "gate"},
		},
		{
			name:     "push: a missing stream key is no identity",
			existing: &config.CameraConfig{Protocol: string(model.ProtoWHIP)},
			cam:      &config.CameraConfig{Protocol: string(model.ProtoWHIP)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.same, sameStreamIdentity(tc.existing, tc.cam))
		})
	}
}

func TestURLCameraIDByHostIP(t *testing.T) {
	t.Parallel()
	cfg := testConfig()
	cfg.Cameras = []config.CameraConfig{
		{ID: "cam-rtsp", Protocol: string(model.ProtoRTSP), URL: "rtsp://192.0.2.240:554/stream"},
		{ID: "cam-http", Protocol: string(model.ProtoHTTP), URL: "http://192.0.2.241/frame.jpg"},
		{ID: "cam-onvif", Protocol: string(model.ProtoONVIF), ONVIFEndpoint: "http://192.0.2.242/onvif/device_service"},
		{ID: "gb-34020000001320000001", Protocol: string(model.ProtoGB28181), GB28181: config.GB28181ChannelConfig{DeviceID: "d", ChannelID: "34020000001320000001"}},
	}
	mgr, _, _, _ := newTestManagerWithCfg(t, cfg)

	// The stream-URL cameras resolve …
	id, ok := mgr.URLCameraIDByHostIP("192.0.2.240")
	require.True(t, ok)
	require.Equal(t, "cam-rtsp", id)
	id, ok = mgr.URLCameraIDByHostIP("192.0.2.241")
	require.True(t, ok)
	require.Equal(t, "cam-http", id)

	// … while ONVIF cameras stay out of it: they are identified by their
	// endpoint and serial, which the ONVIF dedup already keys on.
	_, ok = mgr.URLCameraIDByHostIP("192.0.2.242")
	require.False(t, ok, "an ONVIF camera must only match the host-agnostic lookup")

	// The host-agnostic lookup still sees every non-GB camera.
	_, ok = mgr.CameraIDByHostIP("192.0.2.242")
	require.True(t, ok)

	_, ok = mgr.URLCameraIDByHostIP("")
	require.False(t, ok, "empty IP must never match")
}
