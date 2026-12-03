package resource

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifyBoundaries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		mem  int64
		want Tier
	}{
		{"unknown memory is conservative", 0, TierTiny},
		{"exactly 1 GiB", 1 * GiB, TierTiny},
		{"just above 1 GiB", 1*GiB + 1, TierSmall},
		{"exactly 2 GiB", 2 * GiB, TierSmall},
		{"just above 2 GiB", 2*GiB + 1, TierNormal},
		{"exactly 8 GiB", 8 * GiB, TierNormal},
		{"just above 8 GiB", 8*GiB + 1, TierLarge},
		{"32 GiB", 32 * GiB, TierLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, Classify(Probe{MemTotal: tc.mem}))
		})
	}
}

func TestEffectiveMemory(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		p    Probe
		want int64
	}{
		{"physical only", Probe{MemTotal: 4 * GiB}, 4 * GiB},
		{"cgroup tighter", Probe{MemTotal: 4 * GiB, CgroupLimit: 1 * GiB}, 1 * GiB},
		{"cgroup looser than physical", Probe{MemTotal: 1 * GiB, CgroupLimit: 8 * GiB}, 1 * GiB},
		{"cgroup only", Probe{CgroupLimit: 2 * GiB}, 2 * GiB},
		{"nothing known", Probe{}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, EffectiveMemory(tc.p))
		})
	}
}

func TestClassifyUsesCgroup(t *testing.T) {
	t.Parallel()
	// A big host inside a 1 GiB container must be treated as tiny, otherwise
	// the heap budget is sized for RAM the process can never touch.
	assert.Equal(t, TierTiny, Classify(Probe{MemTotal: 32 * GiB, CgroupLimit: 1 * GiB}))
}

func TestTierFromString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want Tier
		ok   bool
	}{
		{"tiny", TierTiny, true},
		{"  LARGE ", TierLarge, true},
		{"", "", false},
		{"huge", "", false},
	} {
		got, ok := TierFromString(tc.in)
		assert.Equal(t, tc.want, got, "input %q", tc.in)
		assert.Equal(t, tc.ok, ok, "input %q", tc.in)
	}
}

func TestPlanPerTier(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		probe Probe
		want  Budget
	}{
		{
			name:  "tiny 1 GiB",
			probe: Probe{MemTotal: 1 * GiB},
			want: Budget{
				Tier:             TierTiny,
				GOMEMLIMIT:       1 * GiB * 45 / 100,
				SQLiteCacheMB:    8,
				ReadPool:         4,
				MergeBufferBytes: 1 * MiB,
				GOPBufferBytes:   16 * MiB,
				HLSMaxStreams:    2,
			},
		},
		{
			name:  "small 2 GiB",
			probe: Probe{MemTotal: 2 * GiB},
			want: Budget{
				Tier:             TierSmall,
				GOMEMLIMIT:       2 * GiB * 45 / 100,
				SQLiteCacheMB:    16,
				ReadPool:         4,
				MergeBufferBytes: 1 * MiB,
				GOPBufferBytes:   24 * MiB,
				HLSMaxStreams:    4,
			},
		},
		{
			name:  "normal 4 GiB is heap-capped",
			probe: Probe{MemTotal: 4 * GiB},
			want: Budget{
				Tier:             TierNormal,
				GOMEMLIMIT:       1 * GiB, // 45% would be 1.8 GiB, cap is 1 GiB
				SQLiteCacheMB:    32,
				ReadPool:         5,
				MergeBufferBytes: 4 * MiB,
				GOPBufferBytes:   32 * MiB,
				HLSMaxStreams:    6,
			},
		},
		{
			name:  "large 16 GiB",
			probe: Probe{MemTotal: 16 * GiB},
			want: Budget{
				Tier:                TierLarge,
				GOMEMLIMIT:          1 * GiB, // heap stays a minority tenant on every tier
				SQLiteCacheMB:       64,
				ReadPool:            6,
				MergeBufferBytes:    16 * MiB,
				GOPBufferBytes:      64 * MiB,
				HLSMaxStreams:       12,
				IOBudgetBytesPerSec: 50 * MiB,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, Plan(tc.probe, Overrides{}))
		})
	}
}

func TestPlanUnknownMemoryLeavesHeapDefault(t *testing.T) {
	t.Parallel()
	b := Plan(Probe{}, Overrides{})
	assert.Equal(t, TierTiny, b.Tier)
	assert.Zero(t, b.GOMEMLIMIT, "unknown memory must not invent a heap limit")
	// Non-memory fields still get the conservative row.
	assert.Equal(t, 2, b.HLSMaxStreams)
}

func TestPlanHeapFloor(t *testing.T) {
	t.Parallel()
	b := Plan(Probe{MemTotal: 100 * MiB}, Overrides{})
	assert.Equal(t, MinHeapLimit, b.GOMEMLIMIT, "heap must never drop below the runtime floor")
}

func TestPlanOverrides(t *testing.T) {
	t.Parallel()
	o := Overrides{
		Tier:                TierLarge,
		GOMEMLIMIT:          700 * MiB,
		SQLiteCacheMB:       12,
		ReadPool:            3,
		MergeBufferBytes:    2 * MiB,
		GOPBufferBytes:      20 * MiB,
		HLSMaxStreams:       5,
		IOBudgetBytesPerSec: 10 * MiB,
	}
	b := Plan(Probe{MemTotal: 1 * GiB}, o)
	assert.Equal(t, TierLarge, b.Tier)
	assert.Equal(t, 700*MiB, b.GOMEMLIMIT)
	assert.Equal(t, 12, b.SQLiteCacheMB)
	assert.Equal(t, 3, b.ReadPool)
	assert.Equal(t, 2*MiB, b.MergeBufferBytes)
	assert.Equal(t, 20*MiB, b.GOPBufferBytes)
	assert.Equal(t, 5, b.HLSMaxStreams)
	assert.Equal(t, 10*MiB, b.IOBudgetBytesPerSec)
}

func TestPlanManualTierDoesNotInventRAM(t *testing.T) {
	t.Parallel()
	// Forcing "large" on a 1 GiB box raises concurrency limits but the heap
	// stays derived from real memory.
	b := Plan(Probe{MemTotal: 1 * GiB}, Overrides{Tier: TierLarge})
	assert.Equal(t, TierLarge, b.Tier)
	assert.Equal(t, 1*GiB*45/100, b.GOMEMLIMIT)
	assert.Equal(t, 12, b.HLSMaxStreams)
}

func TestPlanCgroupWins(t *testing.T) {
	t.Parallel()
	b := Plan(Probe{MemTotal: 32 * GiB, CgroupLimit: 1 * GiB}, Overrides{})
	assert.Equal(t, TierTiny, b.Tier)
	// cgroup tier is 80% of the ceiling (429.5 MiB), tighter than 45% of the
	// 32 GiB physical host capped at 1 GiB.
	assert.Equal(t, 1*GiB*80/100, b.GOMEMLIMIT)
}

// TestPlanSQLiteCacheStaysMinority encodes the guardrail from #1230: the total
// SQLite page cache (per-connection size times pool size) must stay within 15%
// of usable memory, otherwise the "let the page cache absorb I/O" strategy
// starves itself.
func TestPlanSQLiteCacheStaysMinority(t *testing.T) {
	t.Parallel()
	for _, mem := range []int64{1 * GiB, 2 * GiB, 4 * GiB, 16 * GiB, 64 * GiB} {
		b := Plan(Probe{MemTotal: mem}, Overrides{})
		total := int64(b.SQLiteCacheMB) * int64(b.ReadPool) * MiB
		assert.LessOrEqual(t, total, mem*15/100, "memory %d MiB", mem/MiB)
	}
}

func TestReadProbeFromFiles(t *testing.T) {
	// Not parallel: it swaps package-level path seams.
	dir := t.TempDir()
	meminfo := filepath.Join(dir, "meminfo")
	require.NoError(t, os.WriteFile(meminfo, []byte("MemTotal:       4194304 kB\nMemAvailable:  2097152 kB\nSwapTotal:           0 kB\n"), 0o600))
	cg := filepath.Join(dir, "memory.max")
	require.NoError(t, os.WriteFile(cg, []byte("1073741824\n"), 0o600))

	oldMem, oldV2, oldV1 := meminfoPath, cgroupV2Path, cgroupV1Path
	t.Cleanup(func() { meminfoPath, cgroupV2Path, cgroupV1Path = oldMem, oldV2, oldV1 })
	meminfoPath, cgroupV2Path = meminfo, cg
	cgroupV1Path = filepath.Join(dir, "missing")

	p := ReadProbe()
	assert.Equal(t, int64(4*GiB), p.MemTotal)
	assert.Equal(t, int64(2*GiB), p.MemAvailable)
	assert.Equal(t, int64(1*GiB), p.CgroupLimit)
	assert.Positive(t, p.CPUCores)
	assert.Equal(t, TierTiny, Classify(p), "1 GiB cgroup must win over 4 GiB physical")
}

func TestReadProbeToleratesMissingFiles(t *testing.T) {
	dir := t.TempDir()
	oldMem, oldV2, oldV1 := meminfoPath, cgroupV2Path, cgroupV1Path
	t.Cleanup(func() { meminfoPath, cgroupV2Path, cgroupV1Path = oldMem, oldV2, oldV1 })
	meminfoPath = filepath.Join(dir, "missing-meminfo")
	cgroupV2Path = filepath.Join(dir, "missing-max")
	cgroupV1Path = filepath.Join(dir, "missing-v1")

	p := ReadProbe()
	assert.Zero(t, p.MemTotal)
	assert.Zero(t, p.CgroupLimit)
	assert.Equal(t, TierTiny, Classify(p))
}

func TestReadLimitFileUnlimitedSentinels(t *testing.T) {
	t.Parallel() // reads separate temp files, no seam swaps
	dir := t.TempDir()
	v2max := filepath.Join(dir, "max")
	require.NoError(t, os.WriteFile(v2max, []byte("max\n"), 0o600))
	assert.Zero(t, readLimitFile(v2max, false))

	v1unlimited := filepath.Join(dir, "unlimited")
	require.NoError(t, os.WriteFile(v1unlimited, []byte("9223372036854771712\n"), 0o600))
	assert.Zero(t, readLimitFile(v1unlimited, true), "v1 unlimited sentinel must read as absent")
}

// TestComputeHeapLimitParity pins the heuristic to the values the previous
// memlimit implementation produced, so wiring memlimit to this package is a
// pure refactor rather than a silent budget change.
func TestComputeHeapLimitParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		mem      int64
		cgroup   int64
		override int64
		params   HeapParams
		want     int64
	}{
		{"override wins", 4 * GiB, 2 * GiB, 512 * MiB, HeapParams{}, 512 * MiB},
		{"512 MiB board", 512 * MiB, 0, 0, HeapParams{}, 512 * MiB * 45 / 100},
		{"1 GiB board", 1 * GiB, 0, 0, HeapParams{}, 1 * GiB * 45 / 100},
		{"4 GiB board capped", 4 * GiB, 0, 0, HeapParams{}, 1 * GiB},
		{"16 GiB server capped", 16 * GiB, 0, 0, HeapParams{}, 1 * GiB},
		{"unknown leaves default", 0, 0, 0, HeapParams{}, 0},
		{"cgroup 80 percent", 8 * GiB, 512 * MiB, 0, HeapParams{}, 512 * MiB * 8 / 10},
		{"cgroup looser than physical", 1 * GiB, 8 * GiB, 0, HeapParams{}, 1 * GiB * 45 / 100},
		{"small cgroup stays above floor", 4 * GiB, 128 * MiB, 0, HeapParams{}, 128 * MiB * 8 / 10},
		{"tiny cgroup hits floor", 4 * GiB, 64 * MiB, 0, HeapParams{}, MinHeapLimit},
		{"custom params physical", 4 * GiB, 0, 0, HeapParams{PhysicalPercent: 30, CapBytes: 256 * MiB, CgroupPercent: 60}, 256 * MiB},
		{"custom params cgroup", 4 * GiB, 384 * MiB, 0, HeapParams{PhysicalPercent: 30, CapBytes: 256 * MiB, CgroupPercent: 60}, 384 * MiB * 6 / 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ComputeHeapLimit(tc.mem, tc.cgroup, tc.override, tc.params))
		})
	}
}

func TestTierFromEnv(t *testing.T) {
	t.Setenv(EnvTier, "tiny")
	tier, ok := TierFromEnv()
	assert.True(t, ok)
	assert.Equal(t, TierTiny, tier)

	t.Setenv(EnvTier, "nonsense")
	_, ok = TierFromEnv()
	assert.False(t, ok, "unknown values must fall back to auto")

	t.Setenv(EnvTier, "")
	_, ok = TierFromEnv()
	assert.False(t, ok)
}

// TestTinyInvariants is the machine-checked version of the tiny cap table
// (#1230). Raising any of these defaults breaks the low-end promise and must
// be a deliberate, reviewed change — not a side effect of tuning a bigger box.
func TestTinyInvariants(t *testing.T) {
	t.Parallel()
	b := Plan(Probe{MemTotal: 1 * GiB}, Overrides{Tier: TierTiny})
	assert.Equal(t, TierTiny, b.Tier)
	assert.LessOrEqual(t, b.GOMEMLIMIT, 512*MiB, "heap cap")
	assert.LessOrEqual(t, b.SQLiteCacheMB, 8, "sqlite page cache per connection")
	assert.LessOrEqual(t, b.ReadPool, 4, "read pool")
	assert.LessOrEqual(t, b.MergeBufferBytes, 1*MiB, "merge buffer")
	assert.LessOrEqual(t, b.GOPBufferBytes, 16*MiB, "gop buffer")
	assert.LessOrEqual(t, b.HLSMaxStreams, 2, "hls concurrency")
	assert.Zero(t, b.IOBudgetBytesPerSec, "background io budget is opt-in")
}

// TestOverrideCannotRaiseTheTier is the escape hatch contract: a manual tier
// may lower budgets but the tiny caps still bound what the plan can produce
// for a small host, so "just force large" is not a way around the guardrail.
func TestOverrideCannotRaiseTheHeap(t *testing.T) {
	t.Parallel()
	small := Plan(Probe{MemTotal: 1 * GiB}, Overrides{})
	forced := Plan(Probe{MemTotal: 1 * GiB}, Overrides{Tier: TierLarge})
	assert.Equal(t, small.GOMEMLIMIT, forced.GOMEMLIMIT)
}
