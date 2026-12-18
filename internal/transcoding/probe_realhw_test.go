package transcoding

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Real-hardware probe verification, gated behind TC_REAL_HW_PROBE=1 so CI
// stays hermetic. Run on a machine with a real GPU + ffmpeg to validate the
// probe matrix against actual hardware, e.g. on the .41 test box:
//
//	TC_REAL_HW_PROBE=1 go test ./internal/transcoding/ -run TestRealHW -v
//
// Covers the regular-entrypoint path (any Intel iGPU); low-power-only
// devices (Jasper/Elkhart Lake N5105 class) additionally exercise the
// -low_power selection — see #1399.
func TestRealHWProbeMatrix(t *testing.T) {
	if os.Getenv("TC_REAL_HW_PROBE") == "" {
		t.Skip("real-hardware probe: set TC_REAL_HW_PROBE=1 to run against actual GPU/ffmpeg")
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}

	ResetProbe()
	caps := ProbeHardwareCapabilities(ffmpegPath)
	t.Logf("probe: h264=%s/%s pipe=%s lp=%v h265=%s/%s pipe=%s lp=%v node=%s",
		caps.H264Encoder, caps.H264EncoderType, caps.H264Pipeline, caps.H264LowPower,
		caps.H265Encoder, caps.H265EncoderType, caps.H265Pipeline, caps.H265LowPower,
		caps.RenderNode)
	for _, n := range caps.Notes {
		t.Logf("note: %s", n)
	}

	if caps.H264EncoderType == EncoderVAAPI {
		// Probe selected VAAPI on real hardware — the selection must be
		// internally consistent and the pipeline must actually work.
		if caps.H264Pipeline == "" {
			t.Fatal("vaapi selected without a pipeline")
		}
		if caps.RenderNode == "" {
			t.Fatal("vaapi selected without a render node")
		}

		// End-to-end: build a real task command (H.265→H.264 — the exact
		// #1399 scenario) and run it against a generated sample. The sample
		// is H.264 elementary (H.265 source generation needs libx265; the
		// demuxed stream still exercises the full pipeline).
		sample := filepath.Join(t.TempDir(), "sample.h264")
		gen := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "testsrc=size=640x360:rate=10",
			"-frames:v", "60", "-c:v", "libx264", "-pix_fmt", "yuv420p",
			"-f", "h264", sample)
		if out, err := gen.CombinedOutput(); err != nil {
			t.Skipf("sample generation failed (no libx264?): %v %s", err, out)
		}
		out := filepath.Join(t.TempDir(), "out.mp4")
		args, err := BuildFFmpegCommand(TranscodeOptions{
			InputPath: sample, OutputPath: out,
			InputCodec: "h265", OutputCodec: "h264", Framerate: 10,
		}, *caps)
		if err != nil {
			t.Fatalf("BuildFFmpegCommand: %v", err)
		}
		t.Logf("command: ffmpeg %s", strings.Join(args, " "))
		run := exec.CommandContext(context.Background(), ffmpegPath, args...)
		if outBytes, runErr := run.CombinedOutput(); runErr != nil {
			t.Fatalf("probe-validated command failed on real hw: %v\n%s", runErr, stderrTail(string(outBytes), 20))
		}
		if _, err := os.Stat(out); err != nil {
			t.Fatalf("transcoded output missing: %v", err)
		}
	} else {
		t.Logf("no VAAPI selected on this machine (h264=%s) — fallback path exercised", caps.H264Encoder)
	}
}
