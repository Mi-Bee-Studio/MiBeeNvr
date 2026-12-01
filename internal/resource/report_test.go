package resource

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForcedTierPrecedence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, env, cfg string
		wantTier       Tier
		wantSource     string
	}{
		{"env wins over config", "tiny", "large", TierTiny, SourceEnv},
		{"config used without env", "", "large", TierLarge, SourceConfig},
		{"case insensitive", "TINY", "", TierTiny, SourceEnv},
		{"invalid env falls back to config", "huge", "small", TierSmall, SourceConfig},
		{"nothing set means auto", "", "", "", SourceAuto},
		{"both invalid means auto", "huge", "gigantic", "", SourceAuto},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tier, source := ForcedTier(tc.env, tc.cfg)
			assert.Equal(t, tc.wantTier, tier)
			assert.Equal(t, tc.wantSource, source)
		})
	}
}

func TestBuildReportForcedTierKeepsHostHeap(t *testing.T) {
	t.Parallel()
	// A 4 GiB host forced to tiny: the tier row shrinks caches and concurrency,
	// but the heap stays computed from the real machine, never invented.
	p := Probe{MemTotal: 4 * GiB, MemAvailable: 3 * GiB, CPUCores: 4}
	r := BuildReport(p, "tiny", "")
	require.Equal(t, "tiny", r.Tier)
	require.Equal(t, SourceEnv, r.Source)
	assert.Equal(t, 8, r.Budget.SQLiteCacheMB)
	assert.Equal(t, 2, r.Budget.HLSMaxStreams)
	assert.Equal(t, ComputeHeapLimit(p.MemTotal, 0, 0, HeapParams{}), r.Budget.GOMEMLIMIT)
}

func TestReportJSONFieldNames(t *testing.T) {
	t.Parallel()
	p := Probe{MemTotal: 8 * GiB, MemAvailable: 7 * GiB, CPUCores: 8}
	raw, err := json.Marshal(BuildReport(p, "", "large"))
	require.NoError(t, err)
	for _, key := range []string{"\"tier\":\"large\"", "\"source\":\"config\"", "\"budget\":", "\"sqlite_cache_mb\":64", "\"mem_total\":", "\"cpus\""} {
		assert.Contains(t, string(raw), key)
	}
}
