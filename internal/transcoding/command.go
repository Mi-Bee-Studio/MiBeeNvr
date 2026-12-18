package transcoding

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// BuildFFmpegCommand constructs the FFmpeg argument array for a transcode job.
// Returns the complete argument list ready for exec.Command.
func BuildFFmpegCommand(opts TranscodeOptions, caps HardwareCapabilities) ([]string, error) {
	if err := validateCodecCombination(opts.InputCodec, opts.OutputCodec); err != nil {
		return nil, err
	}

	// Normalize jpeg → mjpeg for FFmpeg command building
	inputCodec := opts.InputCodec
	if inputCodec == "jpeg" {
		inputCodec = "mjpeg"
	}

	encoder := resolveEncoder(opts, caps)

	var args []string

	// Input-side flags must PRECEDE -i: FFmpeg applies options to the next
	// file that follows them, so anything placed after the input is silently
	// dropped from the decode path (#1399 — the exact bug that made every
	// VAAPI task fail: hwaccel flags rode after the input, decode fell back
	// to software, and the hardware encoder then rejected the system-memory
	// frames at init).
	if strings.Contains(encoder, "vaapi") {
		if vaapiPipelineFor(opts.OutputCodec, caps) == PipelineHWAccel {
			// Full-hardware pipeline: vaapi hwaccel decode, frames stay in VRAM.
			args = append(args, "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi")
		}
		if caps.RenderNode != "" {
			// Pin the VAAPI device for the encoder/hwupload filter. Global
			// option — safe before the input.
			args = append(args, "-init_hw_device", "vaapi=va:"+caps.RenderNode)
			if vaapiPipelineFor(opts.OutputCodec, caps) == PipelineHWUpload {
				args = append(args, "-filter_hw_device", "va")
			}
		}
	}

	// Input flags — MJPEG uses directory glob pattern with framerate
	if inputCodec == "mjpeg" {
		args = append(args, "-framerate", strconv.Itoa(opts.Framerate))
		args = append(args, "-i", filepath.Join(opts.InputPath, "%*.jpg"))
	} else {
		args = append(args, "-i", opts.InputPath)
	}

	// Video encoder selection
	videoArgs, err := buildVideoEncoderArgs(opts, caps, encoder)
	if err != nil {
		return nil, err
	}
	args = append(args, videoArgs...)

	// Audio: transcode to AAC (MP4-standard, universally compatible).
	// We cannot use -c:a copy because some source audio codecs are not
	// writable into MP4 by FFmpeg — notably G.711 (pcm_mulaw/alaw), which
	// NVR's own muxer writes as a non-standard "ulaw"/"alaw" sample entry
	// that FFmpeg rejects with "Could not find tag for codec pcm_mulaw in
	// stream #1, codec not currently supported in container". AAC transcoding
	// is cheap (8-48kHz mono) and avoids all container/codec-tag mismatches.
	// MJPEG input has no audio stream, so skip it.
	if inputCodec != "mjpeg" {
		args = append(args, "-c:a", "aac", "-b:a", "64k")
	}

	// Advanced escape hatch (#85 Phase 2): user args go LAST so FFmpeg's
	// last-wins parsing lets them override anything built above (e.g. swap
	// the encoder with `-c:v h264_qsv`). Exec array, never a shell.
	if len(opts.ExtraArgs) > 0 {
		args = append(args, opts.ExtraArgs...)
	}

	// Overwrite output without asking
	args = append(args, "-y", opts.OutputPath)

	return args, nil
}

// validateCodecCombination checks that the input→output codec pair is supported.
func validateCodecCombination(input, output string) error {
	validInput := map[string]bool{"h264": true, "h265": true, "mjpeg": true, "jpeg": true}
	validOutput := map[string]bool{"h264": true, "h265": true}

	if !validInput[input] {
		return fmt.Errorf("unsupported input codec: %s", input)
	}
	if !validOutput[output] {
		return fmt.Errorf("unsupported output codec: %s", output)
	}
	// All four combinations are supported:
	//   H264→H264, H264→H265, H265→H264, H265→H265, MJPEG→H264, MJPEG→H265.
	// MJPEG input forces software encoding (resolveEncoder) because v4l2m2m
	// hangs on MJPEG input — but libx264/libx265 software encoders handle
	// MJPEG→any-output fine (FFmpeg decodes JPEG internally, then encodes).
	return nil
}

// resolveEncoder returns the FFmpeg encoder name that will be used for the given options.
// Used for both command building and metric labeling.
func resolveEncoder(opts TranscodeOptions, caps HardwareCapabilities) string {
	useSoftware := opts.ForceSoftware || isMJPEGInput(opts.InputCodec)
	switch opts.OutputCodec {
	case "h264":
		if !useSoftware && caps.H264EncoderType != EncoderSoftware && caps.H264Encoder != "" {
			return caps.H264Encoder
		}
		return "libx264"
	case "h265":
		if !useSoftware && caps.H265EncoderType != EncoderSoftware && caps.H265Encoder != "" {
			return caps.H265Encoder
		}
		return "libx265"
	default:
		return "unknown"
	}
}

// resolveEffectiveCRF returns the effective CRF value (after defaults) or -1 for hardware encoders.
func resolveEffectiveCRF(opts TranscodeOptions, caps HardwareCapabilities) int {
	encoder := resolveEncoder(opts, caps)
	if !isSoftwareEncoder(encoder) {
		return -1 // hardware encoders don't use CRF
	}
	switch opts.OutputCodec {
	case "h264":
		if opts.CRF > 0 && opts.CRF <= 51 {
			return opts.CRF
		}
		return 23
	case "h265":
		if opts.CRF > 0 && opts.CRF <= 51 {
			return opts.CRF
		}
		return 28
	default:
		return 23
	}
}

// buildVideoEncoderArgs returns the FFmpeg flags for the pre-resolved encoder.
func buildVideoEncoderArgs(opts TranscodeOptions, caps HardwareCapabilities, encoder string) ([]string, error) {
	var args []string

	forceSoftware := opts.ForceSoftware

	// MJPEG input forces software encoder — v4l2m2m hangs on MJPEG input.
	useSoftware := forceSoftware || isMJPEGInput(opts.InputCodec)
	_ = useSoftware // already used in resolveEncoder

	// Log a warning when using software encoding on ARM — it's slow but may be
	// the only option when v4l2m2m is listed but the device lacks encoding capability
	// (e.g. Amlogic S905X3 meson-video-decoder only does decode, not encode).
	if !forceSoftware && isARMArch(caps.Arch) && isSoftwareEncoder(encoder) && !isMJPEGInput(opts.InputCodec) {
		// Once per process (per encoder+arch): the fact is static for the
		// process lifetime and per-task repetition flooded journals.
		warnSoftwareEncoderOnce(encoder+":"+caps.Arch,
			"using software encoder on ARM — transcoding will be slow; no working hardware encoder found",
			"encoder", encoder, "arch", caps.Arch)
	}

	args = append(args, "-c:v", encoder)

	// Encoder-specific flags
	switch {
	case strings.Contains(encoder, "v4l2m2m"):
		// V4L2 M2M requires explicit GOP and no B-frames
		args = append(args, "-g", "50", "-bf", "0")

		// V4L2 M2M requires yuv420p pixel format (MJPEG produces yuvj422p)
		if opts.InputCodec == "mjpeg" || opts.InputCodec == "jpeg" {
			args = append(args, "-vf", "format=yuv420p")
		}
	case strings.Contains(encoder, "vaapi"):
		args = append(args, vaapiEncoderArgs(opts, caps, encoder)...)
	case encoder == "libx264":
		preset := opts.Preset
		if preset == "" {
			preset = "faster"
		}
		// CRF 0 = use encoder default (23); otherwise honor the configured value (0-51).
		crf := 23
		if opts.CRF > 0 && opts.CRF <= 51 {
			crf = opts.CRF
		}
		args = append(args, "-preset", preset, "-crf", strconv.Itoa(crf))
	case encoder == "libx265":
		preset := opts.Preset
		if preset == "" {
			preset = "faster"
		}
		// CRF 0 = use encoder default (28); otherwise honor the configured value (0-51).
		crf := 28
		if opts.CRF > 0 && opts.CRF <= 51 {
			crf = opts.CRF
		}
		args = append(args, "-preset", preset, "-crf", strconv.Itoa(crf))
	}

	// Bitrate override
	if opts.Bitrate != "" {
		args = append(args, "-b:v", opts.Bitrate)
	}

	// Resolution override — VAAPI pipelines merge it into their single -vf
	// filter chain (see vaapiEncoderArgs); other encoders keep the plain scale.
	if opts.Width > 0 && opts.Height > 0 && !strings.Contains(encoder, "vaapi") {
		args = append(args, "-vf", fmt.Sprintf("scale=%d:%d", opts.Width, opts.Height))
	}

	return args, nil
}

// vaapiPipelineFor returns the probe-validated frame pipeline for the output
// codec's VAAPI encoder. Zero-value caps (hand-built in tests) default to the
// hwupload pipeline — the tolerant one (software decode + explicit upload).
func vaapiPipelineFor(outputCodec string, caps HardwareCapabilities) PipelineType {
	if outputCodec == "h265" {
		if caps.H265Pipeline != "" {
			return caps.H265Pipeline
		}
		return PipelineHWUpload
	}
	if caps.H264Pipeline != "" {
		return caps.H264Pipeline
	}
	return PipelineHWUpload
}

// vaapiEncoderArgs returns the VAAPI encoder flags plus the output-side filter
// chain. FFmpeg accepts only ONE -vf per output stream, so the resolution
// override and the frame-plumbing filters are composed into a single chain.
//
// Entrypoint: the probe records which entrypoint (regular vs low-power/VDENC)
// actually encoded on this machine — passing -low_power 1 on hardware that
// only has the regular entrypoint fails, and vice versa (Jasper/Elkhart Lake
// boxes have ONLY the low-power entrypoint).
//
// Bit depth: H.264 VAAPI encoders accept 8-bit (NV12) only, and cameras
// frequently emit H.265 Main10. The hwupload pipeline converts in software
// before upload (format=nv12 covers it). The full-hardware pipeline must
// convert on the GPU for H.264 output (scale_vaapi=format=nv12); H.265 output
// needs no conversion — hevc_vaapi encodes Main and Main10 as-is.
func vaapiEncoderArgs(opts TranscodeOptions, caps HardwareCapabilities, encoder string) []string {
	args := []string{}

	lowPower := caps.H264LowPower
	if opts.OutputCodec == "h265" {
		lowPower = caps.H265LowPower
	}
	if lowPower {
		args = append(args, "-low_power", "1")
	}

	pipeline := vaapiPipelineFor(opts.OutputCodec, caps)
	var filters []string
	scale := ""
	if opts.Width > 0 && opts.Height > 0 {
		scale = fmt.Sprintf("%d:%d", opts.Width, opts.Height)
	}
	if pipeline == PipelineHWAccel {
		if opts.OutputCodec == "h264" {
			if scale != "" {
				filters = append(filters, fmt.Sprintf("scale_vaapi=w=%d:h=%d:format=nv12", opts.Width, opts.Height))
			} else {
				filters = append(filters, "scale_vaapi=format=nv12")
			}
		} else if scale != "" {
			filters = append(filters, fmt.Sprintf("scale_vaapi=w=%d:h=%d", opts.Width, opts.Height))
		}
	} else {
		if scale != "" {
			filters = append(filters, "scale="+scale)
		}
		filters = append(filters, "format=nv12,hwupload")
	}
	if len(filters) > 0 {
		args = append(args, "-vf", strings.Join(filters, ","))
	}

	return args
}

// isARMArch returns true if the architecture is ARM (32-bit or 64-bit).
func isARMArch(arch string) bool {
	return arch == "arm64" || arch == "arm"
}

// isSoftwareEncoder returns true if the encoder name is a software encoder.
func isSoftwareEncoder(encoder string) bool {
	return encoder == "libx264" || encoder == "libx265"
}

// isMJPEGInput returns true if the input codec is MJPEG or JPEG.
// These formats are always low-resolution and software encode is fast enough;
// v4l2m2m may hang on MJPEG input, so software encoding is the safe fallback.
func isMJPEGInput(codec string) bool {
	return codec == "mjpeg" || codec == "jpeg"
}
