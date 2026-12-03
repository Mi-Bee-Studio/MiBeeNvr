// Package setupguide computes the smart defaults the first-run wizard shows
// (#1231): which live protocol a camera should prefer and whether recording
// should default on. Pure functions so the UI and the API agree and the rules
// are table-testable.
package setupguide

import (
	"fmt"
	"strings"
)

// CameraSample is the minimum a recommendation needs to know about one camera.
type CameraSample struct {
	Encoding string
}

// Recommendation is what the wizard suggests, with a human-readable reason so
// the user never has to guess why.
type Recommendation struct {
	Protocol  string `json:"protocol"`
	Recording bool   `json:"recording"`
	Reason    string `json:"reason"`
}

// RecommendProtocol picks the lowest-friction live path for a codec:
//   - jpeg/mjpeg → mjpeg (no decoder needed);
//   - h264 → webrtc when the page is a secure context, else flv (MSE);
//   - h265 → wasm (libde265) because browsers rarely decode HEVC in MSE;
//   - unknown → auto (the existing orchestrator decides).
func RecommendProtocol(encoding string, https bool) string {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "jpeg", "mjpeg":
		return "mjpeg"
	case "h264", "h.264", "avc":
		if https {
			return "webrtc"
		}
		return "flv"
	case "h265", "h.265", "hevc":
		return "wasm"
	default:
		return "auto"
	}
}

// RecommendRecording suggests the recording default from the fleet size and
// free space. Small fleets with room record by default; a nearly full volume
// or a large fleet starts live-only so the box stays usable.
func RecommendRecording(cameraCount int, freeBytes, totalBytes int64) (bool, string) {
	if totalBytes > 0 && freeBytes > 0 {
		pct := float64(freeBytes) / float64(totalBytes) * 100
		if pct < 10 {
			return false, fmt.Sprintf("disk %.0f%% free — start live-only and free space first", pct)
		}
	}
	if cameraCount > 16 {
		return false, fmt.Sprintf("%d cameras — start live-only, enable recording per camera", cameraCount)
	}
	return true, "enough space for this fleet — recording can stay on"
}

// Recommend bundles both decisions and picks the protocol from the first
// camera (the wizard shows one suggestion for the fleet).
func Recommend(cameras []CameraSample, https bool, freeBytes, totalBytes int64) Recommendation {
	rec, reason := RecommendRecording(len(cameras), freeBytes, totalBytes)
	proto := "auto"
	if len(cameras) > 0 {
		proto = RecommendProtocol(cameras[0].Encoding, https)
	}
	return Recommendation{Protocol: proto, Recording: rec, Reason: reason}
}
