package transcoding

// lookup.go — one FFmpeg path resolver for the whole app (#73 cleanup).
//
// Three call sites used to resolve FFmpeg with a bare exec.LookPath,
// ignoring a user-configured `transcoding.ffmpeg_path` (and forcing every
// consumer to re-implement the fallback ladder). The resolver is seeded
// once at startup from the config and consulted everywhere; PATH remains
// the fallback so stock installs behave exactly as before.

import (
	"os"
	"os/exec"
	"sync/atomic"
)

// configuredFFmpegPath holds the `transcoding.ffmpeg_path` value ("" when
// unset). Written once during app wiring, read from RTSP/recorder
// goroutines afterwards — atomic for the race detector and honesty.
var configuredFFmpegPath atomic.Value // string

// SetConfiguredFFmpegPath records the user-configured FFmpeg location.
// Called once from app wiring before any consumer can resolve.
func SetConfiguredFFmpegPath(path string) {
	configuredFFmpegPath.Store(path)
}

// LookupFFmpeg returns the configured FFmpeg binary when set and present,
// otherwise the first `ffmpeg` on PATH; "" when unavailable. Callers treat
// "" as "FFmpeg not installed" and keep their no-FFmpeg behavior.
func LookupFFmpeg() string {
	if p, _ := configuredFFmpegPath.Load().(string); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}
