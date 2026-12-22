package livetranscode

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func validNativePreset() ResolvedPreset {
	return ResolvedPreset{
		Name:             "generic",
		GopSeconds:       2,
		VideoBitrateKbps: 4000,
		AudioBitrateKbps: 128,
		Resolution:       "1920x1080",
		Framerate:        30,
		Profile:          "main",
		Bframes:          0,
	}
}

func TestCheckNativeCapabilityForArch_Supported(t *testing.T) {
	nc := CheckNativeCapabilityForArch(validNativePreset(), "amd64")
	require.True(t, nc.Supported, "reasons: %v", nc.Reasons)
	require.Empty(t, nc.Reasons)
	require.Empty(t, nc.Degraded)
}

func TestCheckNativeCapabilityForArch_PortraitAnd720p(t *testing.T) {
	for _, res := range []string{"1080x1920", "1280x720"} {
		p := validNativePreset()
		p.Resolution = res
		nc := CheckNativeCapabilityForArch(p, "amd64")
		require.True(t, nc.Supported, "resolution %s: %v", res, nc.Reasons)
	}
}

func TestCheckNativeCapabilityForArch_RejectsNonAMD64(t *testing.T) {
	for _, arch := range []string{"arm64", "arm", "386", "riscv64"} {
		nc := CheckNativeCapabilityForArch(validNativePreset(), arch)
		require.False(t, nc.Supported, "arch %s must not be supported", arch)
		require.NotEmpty(t, nc.Reasons)
	}
}

func TestCheckNativeCapabilityForArch_ProfileAndResolutionRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ResolvedPreset)
		reason string
	}{
		{"profile high falls back", func(p *ResolvedPreset) { p.Profile = "high" }, "profile_high"},
		{"odd width", func(p *ResolvedPreset) { p.Resolution = "1921x1080" }, "resolution_not_even"},
		{"odd height", func(p *ResolvedPreset) { p.Resolution = "1920x1081" }, "resolution_not_even"},
		{"bad resolution", func(p *ResolvedPreset) { p.Resolution = "1080p" }, "invalid_resolution"},
		{"zero width", func(p *ResolvedPreset) { p.Resolution = "0x1080" }, "invalid_resolution"},
		{"bad framerate", func(p *ResolvedPreset) { p.Framerate = 0 }, "invalid_framerate"},
		{"bad bitrate", func(p *ResolvedPreset) { p.VideoBitrateKbps = 0 }, "invalid_bitrate"},
		{"bad gop", func(p *ResolvedPreset) { p.GopSeconds = 0 }, "invalid_gop"},
		{"unknown profile", func(p *ResolvedPreset) { p.Profile = "high444" }, "unsupported_profile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validNativePreset()
			tc.mutate(&p)
			nc := CheckNativeCapabilityForArch(p, "amd64")
			require.False(t, nc.Supported)
			require.Contains(t, nc.Reasons, tc.reason)
		})
	}
}

func TestCheckNativeCapabilityForArch_BaselineAndDegradations(t *testing.T) {
	p := validNativePreset()
	p.Profile = "baseline"
	require.True(t, CheckNativeCapabilityForArch(p, "amd64").Supported)

	p = validNativePreset()
	p.Bframes = 2
	nc := CheckNativeCapabilityForArch(p, "amd64")
	require.True(t, nc.Supported)
	require.Contains(t, nc.Degraded, "bframes=0 (requested 2)")

	p = validNativePreset()
	p.Resolution = "1280x720"
	p.Framerate = 30
	p.Profile = "main"
	// 1280x720 is exactly the CABAC threshold: Main must be preserved.
	nc = CheckNativeCapabilityForArch(p, "amd64")
	require.True(t, nc.Supported)
	for _, d := range nc.Degraded {
		require.NotContains(t, d, "cabac=off")
	}

	p.Resolution = "640x480"
	nc = CheckNativeCapabilityForArch(p, "amd64")
	require.True(t, nc.Supported)
	require.Contains(t, nc.Degraded, "cabac=off below 1280x720 (baseline)")
}
