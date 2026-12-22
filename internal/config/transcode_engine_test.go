package config

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func minimalPushTargetConfig(engine string) *Config {
	cfg := &Config{
		Cameras: []CameraConfig{{
			ID: "cam1", URL: "rtsp://example/stream", Protocol: "rtsp", Encoding: "h264",
			PushTargets: []PushTargetConfig{{
				ID: "t1", Protocol: "rtmp", URL: "rtmp://h/live/k", Enabled: true,
				Platform: "generic", TranscodePolicy: "auto", TranscodeEngine: engine,
			}},
		}},
	}
	cfg.ApplyDefaults()
	return cfg
}

func TestPushTarget_TranscodeEngineValidation(t *testing.T) {
	for _, engine := range []string{"", "ffmpeg", "auto", "native"} {
		require.NoError(t, Validate(minimalPushTargetConfig(engine)), "engine %q must be valid", engine)
	}
	err := Validate(minimalPushTargetConfig("gpu"))
	require.Error(t, err)
	require.ErrorContains(t, err, "transcode_engine")
}

func TestPushTarget_TranscodeEngineRoundTrip(t *testing.T) {
	pt := PushTargetConfig{
		ID: "t1", Name: "Native", Protocol: "rtmp", URL: "rtmp://h/live/k", Enabled: true,
		Platform: "generic", TranscodePolicy: "auto", TranscodeEngine: "native",
	}
	jb, err := json.Marshal(pt)
	require.NoError(t, err)
	require.Contains(t, string(jb), `"transcode_engine":"native"`)
	var fromJSON PushTargetConfig
	require.NoError(t, json.Unmarshal(jb, &fromJSON))
	require.Equal(t, "native", fromJSON.TranscodeEngine)

	yb, err := yaml.Marshal(pt)
	require.NoError(t, err)
	require.Contains(t, string(yb), "transcode_engine: native")
	var fromYAML PushTargetConfig
	require.NoError(t, yaml.Unmarshal(yb, &fromYAML))
	require.Equal(t, "native", fromYAML.TranscodeEngine)
}
