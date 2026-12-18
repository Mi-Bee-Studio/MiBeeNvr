package transcoding

// VAAPI probe matrix (#1399).
//
// Existence checks (encoder listed in `ffmpeg -encoders`, /dev/dri/renderD128
// visible) are NOT proof that encoding works: Jasper/Elkhart Lake iGPUs (the
// N5105-class boxes) only expose the low-power VDENC entrypoint, which FFmpeg's
// vaapi encoders refuse to use unless `-low_power 1` is passed — a plain
// encode attempt exits 1 at init. This file probes encoding FOR REAL (lavfi
// sample → format=nv12,hwupload → encode) and selects the first working
// {entrypoint, pipeline} combination per codec, preferring the regular
// entrypoint (better quality) and the full-hardware pipeline (GPU decode too)
// when the hardware actually supports them.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// vaapiRenderNodePath returns the first DRI render node (e.g.
// /dev/dri/renderD128), or "" when none exists. Injectable for tests.
var vaapiRenderNodePath = func() string {
	matches, _ := filepath.Glob("/dev/dri/renderD*")
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

// vaapiSelection is the outcome of probing one VAAPI encoder: which encode
// entrypoint (regular vs low-power) and which frame pipeline (hwupload vs
// hwaccel) actually worked on this machine.
type vaapiSelection struct {
	lowPower bool
	pipeline PipelineType
}

var (
	// Overridable smoke seams (tests install fakes; hermetic per the
	// anti-flaky test rules).
	vaapiEncodeSmoke = func(ffmpegPath, encoder string, lowPower bool, renderNode string) bool {
		return runFFmpegProbe(ffmpegPath, vaapiEncodeSmokeArgs(encoder, lowPower, renderNode), 15*time.Second)
	}
	vaapiDecodeSmoke = func(ffmpegPath, encoder string, lowPower bool, sample string) bool {
		return runFFmpegProbe(ffmpegPath, vaapiDecodeSmokeArgs(encoder, lowPower, sample), 15*time.Second)
	}
	generateVaapiSample = func(ffmpegPath, codec string) string {
		return generateVaapiSampleFile(ffmpegPath, codec)
	}
)

// Cached per-probe sample bitstreams (elementary streams generated with the
// software encoders — universally available). Cleaned up by
// cleanupVaapiSamples when the probe finishes.
var (
	vaapiSampleH264 string
	vaapiSampleH265 string
)

func cleanupVaapiSamples() {
	for _, p := range []string{vaapiSampleH264, vaapiSampleH265} {
		if p != "" {
			os.Remove(p)
		}
	}
	vaapiSampleH264 = ""
	vaapiSampleH265 = ""
}

// vaapiSampleFor returns a generated elementary-stream sample for the given
// codec, falling back to the other codec's sample when generation fails
// (libx265 absent from some static builds). The decode-leg smoke validates the
// pipeline (hwaccel init → hw frames → encode), which is device-level rather
// than codec-level; an inherited sample is noted in caps by the caller.
func vaapiSampleFor(ffmpegPath, codec string) string {
	if p := cachedVaapiSample(codec); p != "" {
		return p
	}
	if p := generateVaapiSample(ffmpegPath, codec); p != "" {
		setCachedVaapiSample(codec, p)
		return p
	}
	other := "h264"
	if codec == "h264" {
		other = "h265"
	}
	if p := cachedVaapiSample(other); p != "" {
		return p
	}
	if p := generateVaapiSample(ffmpegPath, other); p != "" {
		setCachedVaapiSample(other, p)
		return p
	}
	return ""
}

func cachedVaapiSample(codec string) string {
	if codec == "h265" {
		return vaapiSampleH265
	}
	return vaapiSampleH264
}

func setCachedVaapiSample(codec, path string) {
	if codec == "h265" {
		vaapiSampleH265 = path
		return
	}
	vaapiSampleH264 = path
}

// probeVaapiEncoder finds a working {entrypoint, pipeline} combination for one
// VAAPI encoder. Order: regular entrypoint before low-power (quality
// preference on hardware that has both). The encode smoke gates capability;
// the decode smoke upgrades the pipeline to full-hardware when a real
// hwaccel-decode pass also succeeds.
func probeVaapiEncoder(ffmpegPath, encoder string) (vaapiSelection, bool) {
	node := vaapiRenderNodePath()
	if node == "" {
		return vaapiSelection{}, false
	}

	for _, lowPower := range []bool{false, true} {
		if !vaapiEncodeSmoke(ffmpegPath, encoder, lowPower, node) {
			continue
		}
		sel := vaapiSelection{lowPower: lowPower, pipeline: PipelineHWUpload}
		sample := vaapiSampleFor(ffmpegPath, vaapiCodecOf(encoder))
		if sample != "" && vaapiDecodeSmoke(ffmpegPath, encoder, lowPower, sample) {
			sel.pipeline = PipelineHWAccel
		}
		return sel, true
	}
	return vaapiSelection{}, false
}

// vaapiCodecOf maps a VAAPI encoder name to its input codec for sample
// selection ("h264_vaapi" → "h264", "hevc_vaapi" → "h265").
func vaapiCodecOf(encoder string) string {
	if strings.Contains(encoder, "hevc") {
		return "h265"
	}
	return "h264"
}

// vaapiEncodeSmokeArgs builds the encode-capability smoke command:
// lavfi color → format=nv12,hwupload → encoder → null. Explicit
// -init_hw_device pins the upload filter to the discovered render node.
func vaapiEncodeSmokeArgs(encoder string, lowPower bool, renderNode string) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=320x240:d=0.3:r=10",
	}
	if renderNode != "" {
		args = append(args, "-init_hw_device", "vaapi=va:"+renderNode, "-filter_hw_device", "va")
	}
	args = append(args, "-frames:v", "3", "-vf", "format=nv12,hwupload", "-c:v", encoder)
	if lowPower {
		args = append(args, "-low_power", "1")
	}
	return append(args, "-f", "null", "-")
}

// vaapiDecodeSmokeArgs builds the full-hardware smoke command: hwaccel decode
// of a real elementary-stream sample → hw frames → encoder → null. This is the
// exact flag placement real tasks use (input options BEFORE -i — the placement
// bug behind #1399).
func vaapiDecodeSmokeArgs(encoder string, lowPower bool, sample string) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi",
		"-i", sample,
		"-frames:v", "3", "-c:v", encoder,
	}
	if lowPower {
		args = append(args, "-low_power", "1")
	}
	return append(args, "-f", "null", "-")
}

// generateVaapiSampleFile renders a tiny elementary-stream test file with a
// software encoder. Returns "" when the software encoder is unavailable.
func generateVaapiSampleFile(ffmpegPath, codec string) string {
	swEnc, ext := "libx264", "h264"
	if codec == "h265" {
		swEnc, ext = "libx265", "hevc"
	}
	if cachedEncoderList != nil && !cachedEncoderList[swEnc] {
		return ""
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("mibee-nvr-vaapi-probe-%s-%d.%s", codec, os.Getpid(), ext))
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=10",
		"-frames:v", "24",
		"-c:v", swEnc, "-pix_fmt", "yuv420p",
		"-f", ext, tmp,
	}
	if !runFFmpegProbe(ffmpegPath, args, 20*time.Second) {
		os.Remove(tmp)
		return ""
	}
	return tmp
}

// runFFmpegProbe runs one probe ffmpeg invocation to completion. Failures are
// Debug-logged WITH the stderr tail — the whole point of the matrix is that a
// "listed but broken" encoder leaves a trail explaining why it was rejected.
func runFFmpegProbe(ffmpegPath string, args []string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		slog.Debug("transcode probe ffmpeg failed",
			"args", strings.Join(args, " "), "error", err, "stderr", stderrTail(stderr.String(), 6))
		return false
	}
	return true
}

// stderrTail returns the last n non-empty lines of an ffmpeg stderr,
// whitespace-trimmed, joined by newlines. Empty input yields "".
func stderrTail(s string, n int) string {
	if s == "" {
		return ""
	}
	raw := strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n")
	var lines []string
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
