package camera

// stream_identity.go — the per-protocol identity AddCamera dedupes on beyond
// ID, ONVIF endpoint and hardware serial. ONVIF cameras are identified by
// their device endpoint; every other protocol identifies a camera by the
// stream it pulls or the channel it is bound to:
//
//   - rtsp / http: the stream (snapshot) URL
//   - xiaomi: the cloud device DID plus the lens channel
//   - gb28181: the SIP device/channel pair
//   - rtmp / whip (push): the stream key the publisher authenticates with
//
// SRT pushes are matched by passphrase/streamid rather than by an exact key,
// and timelapse cameras have no stream — neither has an identity two entries
// can be compared on, so they dedupe by ID only. Audio-only devices are
// exempt too: one may pull the stream of the camera it is linked to, for its
// audio track.

import (
	"net"
	"net/url"
	"strings"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// sameStreamIdentity reports whether cam and existing are the same stream
// under different IDs. Both sides must carry the identity — an empty URL, DID
// or channel never matches, since a camera seeded from YAML may legitimately
// be incomplete.
func sameStreamIdentity(existing, cam *config.CameraConfig) bool {
	if existing.Protocol != cam.Protocol {
		return false
	}
	switch cam.Protocol {
	case string(model.ProtoRTSP), string(model.ProtoHTTP):
		if isAudioDevice(existing) || isAudioDevice(cam) {
			return false
		}
		want := canonicalStreamURL(cam.URL)
		return want != "" && canonicalStreamURL(existing.URL) == want
	case string(model.ProtoXiaomi):
		want := xiaomiStreamIdentity(cam)
		return want != "" && xiaomiStreamIdentity(existing) == want
	case string(model.ProtoGB28181):
		if cam.GB28181.DeviceID == "" || cam.GB28181.ChannelID == "" {
			return false
		}
		return existing.GB28181.DeviceID == cam.GB28181.DeviceID &&
			existing.GB28181.ChannelID == cam.GB28181.ChannelID
	case string(model.ProtoRTMP), string(model.ProtoWHIP):
		return cam.StreamKey != "" && existing.StreamKey == cam.StreamKey
	}
	return false
}

// isAudioDevice reports whether the camera is an audio-only source device
// (encoding "audio"): a standalone microphone, or the audio track of a stream
// another camera records — recorded and retained on its own, so never a
// duplicate of that camera.
func isAudioDevice(cam *config.CameraConfig) bool {
	return cam.Encoding == string(model.FormatAudio)
}

// canonicalStreamURL normalizes a stream URL for identity comparison: scheme
// and host lowercased, the scheme's default port elided, embedded credentials
// dropped (they never select the stream), surrounding whitespace trimmed. The
// path and query are kept verbatim — they select the stream. Returns "" when
// raw is empty or not an absolute URL, which never compares equal.
func canonicalStreamURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == defaultPort(u.Scheme) {
		port = ""
	}
	switch {
	case port != "":
		host = net.JoinHostPort(host, port) // brackets an IPv6 literal
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	u.Scheme, u.Host, u.User = strings.ToLower(u.Scheme), host, nil
	return u.String()
}

// defaultPort is the port a URL scheme implies when none is written.
func defaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "rtsp":
		return "554"
	case "rtsps":
		return "322"
	case "http":
		return "80"
	case "https":
		return "443"
	}
	return ""
}

// xiaomiStreamIdentity is the cloud device DID plus the lens channel. The DID
// comes from the dedicated field or, as the add form sends it, from the
// xiaomi://did URL; "" and "0" both name the main lens (CameraConfig.Channel).
// Returns "" when the device is unknown.
func xiaomiStreamIdentity(cam *config.CameraConfig) string {
	did := strings.TrimSpace(cam.DID)
	if did == "" {
		did = strings.TrimPrefix(strings.TrimSpace(cam.URL), "xiaomi://")
	}
	if did == "" {
		return ""
	}
	channel := cam.Channel
	if channel == "0" {
		channel = ""
	}
	return did + "/" + channel
}
