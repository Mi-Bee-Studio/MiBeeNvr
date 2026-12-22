package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNewMetrics_RegistersRecentCollectors guards the registration wiring of
// the recent metric families: a collector that is assigned to its Metrics
// field but missing from reg.MustRegister still COUNTS silently (Inc/Observe
// work; unit tests via testutil.ToFloat64 read the collector directly, never
// the registry) yet never appears in the /metrics exposition — exactly how
// the #783 bucket-finalize counters and the #786 pixgate telemetry shipped
// invisible on production while every test stayed green. Pre-touching each
// collector forces a child series, so a Gather over the served registry
// proves registration end to end.
func TestNewMetrics_RegistersRecentCollectors(t *testing.T) {
	m := NewMetrics()

	m.RollingBucketFinalizedTotal.WithLabelValues("idle_ttl").Inc()
	m.RollingBucketLifetimeSeconds.WithLabelValues("idle_ttl").Observe(1)
	m.PixgateSamplesTotal.WithLabelValues("cam", "hub").Inc()
	m.PixgateTriggersTotal.WithLabelValues("cam").Inc()
	m.PixgateLastAreaPct.WithLabelValues("cam").Set(0)
	m.PixgateLastSampleTimestamp.WithLabelValues("cam").Set(1)
	m.HLSRetiredMuxerServes.WithLabelValues("cam").Inc()
	m.P2PICESessions.WithLabelValues("host").Set(1)
	m.P2PICERTTMillis.WithLabelValues("host").Observe(20)
	m.CodecDecodeTotal.WithLabelValues("h264", "purego_ok").Inc()
	m.CodecDecodeSeconds.WithLabelValues("h264").Observe(0.1)
	m.SnapshotCaptureTotal.WithLabelValues("frame").Inc()
	m.PixgateDecodePathTotal.WithLabelValues("purego").Inc()
	m.PixgateProbeBudgetExceeded.Inc()
	m.PixgateFallbackCameras.WithLabelValues("cam").Inc()
	m.RelayTranscodeEngineTotal.WithLabelValues("native", "started").Inc()
	m.RelayTranscodeFallbacksTotal.WithLabelValues("profile_high").Inc()

	fams, err := m.Registry.Gather()
	require.NoError(t, err)
	registered := map[string]bool{}
	for _, f := range fams {
		registered[f.GetName()] = true
	}

	for _, name := range []string{
		"nvr_rolling_merge_bucket_finalized_total",
		"nvr_rolling_merge_bucket_lifetime_seconds",
		"nvr_pixgate_samples_total",
		"nvr_pixgate_triggers_total",
		"nvr_pixgate_last_area_pct",
		"nvr_pixgate_last_sample_timestamp_seconds",
		"nvr_hls_retired_muxer_serves_total",
		"nvr_p2p_ice_sessions",
		"nvr_p2p_ice_rtt_milliseconds",
		"nvr_codec_decode_total",
		"nvr_codec_decode_seconds",
		"nvr_snapshot_capture_total",
		"nvr_pixgate_decode_path_total",
		"nvr_pixgate_probe_budget_exceeded_total",
		"nvr_pixgate_fallback_cameras_total",
		"nvr_relay_transcode_engine_total",
		"nvr_relay_transcode_fallbacks_total",
	} {
		require.True(t, registered[name],
			"%s carries data but is absent from the served registry — registration missing", name)
	}
}
