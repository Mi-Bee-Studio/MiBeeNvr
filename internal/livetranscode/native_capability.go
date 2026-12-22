package livetranscode

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

const (
	nativeCABACMinPixels = 1280 * 720
	nativeMaxPixels      = 4096 * 2160
)

// NativeCapability is the result of checking whether a preset can run on the
// in-process native engine. Degraded is non-empty when the native engine can
// serve the request only with an explicit capability downgrade.
type NativeCapability struct {
	Supported bool
	Reasons   []string
	Degraded  []string
}

// CheckNativeCapability checks the current platform architecture.
func CheckNativeCapability(preset ResolvedPreset) NativeCapability {
	return CheckNativeCapabilityForArch(preset, runtime.GOARCH)
}

// CheckNativeCapabilityForArch is CheckNativeCapability with an explicit goarch
// for deterministic tests.
func CheckNativeCapabilityForArch(preset ResolvedPreset, arch string) NativeCapability {
	var cap NativeCapability
	if arch != "amd64" {
		cap.Reasons = append(cap.Reasons, "unsupported_arch:"+arch)
	}

	profile := strings.ToLower(strings.TrimSpace(preset.Profile))
	switch profile {
	case "", "main", "baseline":
	case "high":
		cap.Reasons = append(cap.Reasons, "profile_high")
	default:
		cap.Reasons = append(cap.Reasons, "unsupported_profile")
	}

	w, h, resErr := parseNativeResolution(preset.Resolution)
	switch resErr {
	case "":
		if w%2 != 0 || h%2 != 0 {
			cap.Reasons = append(cap.Reasons, "resolution_not_even")
		}
		if int64(w)*int64(h) > nativeMaxPixels {
			cap.Reasons = append(cap.Reasons, "resolution_too_large")
		}
	default:
		cap.Reasons = append(cap.Reasons, resErr)
	}

	if preset.Framerate < 1 || preset.Framerate > 120 {
		cap.Reasons = append(cap.Reasons, "invalid_framerate")
	}
	if preset.VideoBitrateKbps < 100 || preset.VideoBitrateKbps > 100000 {
		cap.Reasons = append(cap.Reasons, "invalid_bitrate")
	}
	if preset.GopSeconds < 1 || preset.GopSeconds > 10 {
		cap.Reasons = append(cap.Reasons, "invalid_gop")
	}

	if preset.Bframes > 0 {
		cap.Degraded = append(cap.Degraded,
			fmt.Sprintf("bframes=0 (requested %d)", preset.Bframes))
	}
	if cap.Reasons == nil && resErr == "" {
		cabac := profile != "baseline" && int64(w)*int64(h) >= nativeCABACMinPixels
		if !cabac && profile != "baseline" {
			cap.Degraded = append(cap.Degraded, "cabac=off below 1280x720 (baseline)")
		}
	}

	cap.Supported = len(cap.Reasons) == 0
	return cap
}

// parseNativeResolution parses "WxH" and returns a reason string on failure.
func parseNativeResolution(s string) (w, h int, reason string) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return 0, 0, "invalid_resolution"
	}
	w, err := strconv.Atoi(parts[0])
	if err != nil || w <= 0 {
		return 0, 0, "invalid_resolution"
	}
	h, err = strconv.Atoi(parts[1])
	if err != nil || h <= 0 {
		return 0, 0, "invalid_resolution"
	}
	return w, h, ""
}
