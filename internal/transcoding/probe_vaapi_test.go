package transcoding

import (
	"strings"
	"testing"
)

func TestVaapiEncodeSmokeArgs(t *testing.T) {
	args := vaapiEncodeSmokeArgs("h264_vaapi", true, "/dev/dri/renderD128")
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-init_hw_device vaapi=va:/dev/dri/renderD128",
		"-filter_hw_device va",
		"-vf format=nv12,hwupload",
		"-c:v h264_vaapi",
		"-low_power 1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("encode smoke args %q missing %q", joined, want)
		}
	}

	noLP := strings.Join(vaapiEncodeSmokeArgs("h264_vaapi", false, ""), " ")
	if strings.Contains(noLP, "-low_power") {
		t.Errorf("regular-entrypoint smoke must not pass -low_power: %q", noLP)
	}
	if strings.Contains(noLP, "-init_hw_device") {
		t.Errorf("no render node → no explicit device: %q", noLP)
	}
}

func TestVaapiDecodeSmokeArgs(t *testing.T) {
	args := vaapiDecodeSmokeArgs("hevc_vaapi", false, "/tmp/s.h264")
	joined := strings.Join(args, " ")
	// #1399 regression: hwaccel flags must come BEFORE the -i sample.
	iIdx := argsIndexOf(args, "-i")
	for _, flag := range []string{"-hwaccel", "-hwaccel_output_format"} {
		idx := argsIndexOf(args, flag)
		if idx == -1 || idx > iIdx {
			t.Errorf("%s (idx %d) must precede -i (idx %d) in %q", flag, idx, iIdx, joined)
		}
	}
	if !strings.Contains(joined, "-hwaccel vaapi -hwaccel_output_format vaapi") {
		t.Errorf("decode smoke missing hwaccel pair: %q", joined)
	}
}

func TestVaapiCodecOf(t *testing.T) {
	if got := vaapiCodecOf("h264_vaapi"); got != "h264" {
		t.Errorf("vaapiCodecOf(h264_vaapi) = %q", got)
	}
	if got := vaapiCodecOf("hevc_vaapi"); got != "h265" {
		t.Errorf("vaapiCodecOf(hevc_vaapi) = %q", got)
	}
}

func TestStderrTail(t *testing.T) {
	if got := stderrTail("", 3); got != "" {
		t.Errorf("empty stderr → %q, want empty", got)
	}
	in := "line1\n\r\nline2\r\nline3\nline4"
	got := stderrTail(in, 2)
	if got != "line3\nline4" {
		t.Errorf("stderrTail last-2 = %q, want %q", got, "line3\nline4")
	}
}

// TestProbeVaapiEncoder_Order verifies the entrypoint/pipeline selection:
// regular preferred over low-power, hwupload as capability gate, hwaccel only
// when the decode smoke also passes on a real sample.
func TestProbeVaapiEncoder_Order(t *testing.T) {
	origNode := vaapiRenderNodePath
	origEnc := vaapiEncodeSmoke
	origDec := vaapiDecodeSmoke
	origSample := generateVaapiSample
	defer func() {
		vaapiRenderNodePath = origNode
		vaapiEncodeSmoke = origEnc
		vaapiDecodeSmoke = origDec
		generateVaapiSample = origSample
	}()

	vaapiRenderNodePath = func() string { return "/dev/dri/renderD128" }
	generateVaapiSample = func(string, string) string { return "/tmp/sample.h264" }

	t.Run("regular + hwaccel decode ok", func(t *testing.T) {
		vaapiEncodeSmoke = func(string, string, bool, string) bool { return true }
		vaapiDecodeSmoke = func(string, string, bool, string) bool { return true }
		sel, ok := probeVaapiEncoder("/usr/bin/ffmpeg", "h264_vaapi")
		if !ok || sel.lowPower || sel.pipeline != PipelineHWAccel {
			t.Fatalf("sel = %+v ok = %v; want regular/hwaccel", sel, ok)
		}
	})
	t.Run("only low-power encodes → LP + hwupload when decode fails", func(t *testing.T) {
		vaapiEncodeSmoke = func(_ string, _ string, lowPower bool, _ string) bool { return lowPower }
		vaapiDecodeSmoke = func(string, string, bool, string) bool { return false }
		sel, ok := probeVaapiEncoder("/usr/bin/ffmpeg", "h264_vaapi")
		if !ok || !sel.lowPower || sel.pipeline != PipelineHWUpload {
			t.Fatalf("sel = %+v ok = %v; want lowPower/hwupload", sel, ok)
		}
	})
	t.Run("both entrypoints fail → not selected", func(t *testing.T) {
		vaapiEncodeSmoke = func(string, string, bool, string) bool { return false }
		if _, ok := probeVaapiEncoder("/usr/bin/ffmpeg", "h264_vaapi"); ok {
			t.Fatal("probeVaapiEncoder should not select a broken encoder")
		}
	})
	t.Run("no render node → not selected", func(t *testing.T) {
		vaapiEncodeSmoke = func(string, string, bool, string) bool { return true }
		vaapiRenderNodePath = func() string { return "" }
		if _, ok := probeVaapiEncoder("/usr/bin/ffmpeg", "h264_vaapi"); ok {
			t.Fatal("no DRI node must not select VAAPI")
		}
	})
}

// TestProbeEncoders_VaapiFallback verifies the amd64 selection loop end to
// end: a listed VAAPI encoder whose real encode smoke fails must fall through
// to the next candidate and leave an explanatory note (the #1399 false-green).
func TestProbeEncoders_VaapiFallback(t *testing.T) {
	origNode := vaapiRenderNodePath
	origEnc := vaapiEncodeSmoke
	origDec := vaapiDecodeSmoke
	origSample := generateVaapiSample
	origVaapiDev := vaapiDeviceExists
	defer func() {
		vaapiRenderNodePath = origNode
		vaapiEncodeSmoke = origEnc
		vaapiDecodeSmoke = origDec
		generateVaapiSample = origSample
		vaapiDeviceExists = origVaapiDev
	}()

	vaapiRenderNodePath = func() string { return "/dev/dri/renderD128" }
	vaapiDeviceExists = func() bool { return true }
	vaapiDecodeSmoke = func(string, string, bool, string) bool { return false }
	generateVaapiSample = func(string, string) string { return "" }

	savedEncoderList := cachedEncoderList
	defer func() { cachedEncoderList = savedEncoderList }()

	fake := testEncoderOutput + " V..... hevc_vaapi          VAAPI HEVC encoder\n"
	setFakeEncoderList := func() {
		cachedEncoderList = parseEncoderListFromOutput(fake)
	}

	t.Run("broken vaapi falls back to next candidate with a note", func(t *testing.T) {
		setFakeEncoderList()
		vaapiEncodeSmoke = func(string, string, bool, string) bool { return false }
		caps := &HardwareCapabilities{Arch: "amd64"}
		caps = probeEncoders("/usr/bin/ffmpeg", caps)
		// The fake list also carries nvenc — the point is that broken VAAPI is
		// NOT selected and the fallback leaves an explanatory note.
		if caps.H264EncoderType == EncoderVAAPI {
			t.Fatalf("H264 = %s/%s; broken vaapi must not be selected", caps.H264Encoder, caps.H264EncoderType)
		}
		if len(caps.Notes) == 0 {
			t.Fatal("fallback must leave an explanatory note")
		}
	})

	t.Run("low-power-only vaapi selected with note", func(t *testing.T) {
		setFakeEncoderList()
		vaapiEncodeSmoke = func(_ string, _ string, lowPower bool, _ string) bool { return lowPower }
		caps := &HardwareCapabilities{Arch: "amd64"}
		caps = probeEncoders("/usr/bin/ffmpeg", caps)
		if caps.H264Encoder != "h264_vaapi" || !caps.H264LowPower || caps.H264Pipeline != PipelineHWUpload {
			t.Fatalf("H264 = %s lp=%v pipe=%s; want vaapi/low-power/hwupload",
				caps.H264Encoder, caps.H264LowPower, caps.H264Pipeline)
		}
		if caps.RenderNode != "/dev/dri/renderD128" {
			t.Fatalf("RenderNode = %q; want pinned node", caps.RenderNode)
		}
	})
}
