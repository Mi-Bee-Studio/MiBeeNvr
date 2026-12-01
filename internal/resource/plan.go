package resource

// MiB and GiB keep the budget table readable without importing a units package.
const (
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)

// MinHeapLimit is the floor below which the Go runtime itself (stacks,
// goroutine-local buffers, a dozen recorder metadata structures) would thrash.
const MinHeapLimit int64 = 64 * MiB

// HeapParams carries the operator-tunable knobs of the automatic GOMEMLIMIT
// heuristic. Zero fields mean the documented defaults (45 / 1 GiB / 80).
type HeapParams struct {
	// PhysicalPercent is the share of physical RAM the heap may target.
	PhysicalPercent int
	// CapBytes caps the physical tier on big hosts.
	CapBytes int64
	// CgroupPercent is the share taken from a cgroup memory ceiling.
	CgroupPercent int
}

func (p HeapParams) withDefaults() HeapParams {
	if p.PhysicalPercent <= 0 {
		p.PhysicalPercent = 45
	}
	if p.CapBytes <= 0 {
		p.CapBytes = 1 << 30
	}
	if p.CgroupPercent <= 0 {
		p.CgroupPercent = 80
	}
	return p
}

// ComputeHeapLimit is the single implementation of the GOMEMLIMIT heuristic
// (#756). It deliberately stays tier-independent: the heap must remain a
// minority tenant on every device class so the page cache keeps recording I/O
// cheap. Tier-specific heaps would trade that away for a larger GC headroom
// no NVR workload has asked for.
//
//   - override > 0 wins (explicit operator intent);
//   - otherwise the tightest of CgroupPercent% of the cgroup limit and
//     min(PhysicalPercent% of RAM, CapBytes);
//   - 0 when nothing is known (caller leaves the Go default untouched).
//
// A cgroup "limit" far above physical RAM (the v1 unlimited sentinel leaking
// through on misconfigured hosts) is ignored by the min().
func ComputeHeapLimit(memTotal, cgroupLimit, override int64, p HeapParams) int64 {
	if override > 0 {
		return max(override, MinHeapLimit)
	}
	p = p.withDefaults()
	var candidates []int64
	if cgroupLimit > 0 {
		candidates = append(candidates, cgroupLimit*int64(p.CgroupPercent)/100)
	}
	if memTotal > 0 {
		candidates = append(candidates, min(memTotal*int64(p.PhysicalPercent)/100, p.CapBytes))
	}
	if len(candidates) == 0 {
		return 0
	}
	limit := candidates[0]
	for _, c := range candidates[1:] {
		limit = min(limit, c)
	}
	if limit < MinHeapLimit {
		return MinHeapLimit
	}
	return limit
}

// Overrides lets an operator pin any single value. Zero means "use the plan".
// Tier forces a whole row (NVR_RESOURCE_TIER / resources.tier); the heap is
// still computed from the real host, so forcing "large" on a 1 GiB box raises
// concurrency but never invents RAM.
type Overrides struct {
	Tier                Tier
	GOMEMLIMIT          int64
	SQLiteCacheMB       int
	ReadPool            int
	MergeBufferBytes    int64
	GOPBufferBytes      int64
	HLSMaxStreams       int
	IOBudgetBytesPerSec int64
}

// Budget is the resolved plan for one host. Every field has exactly one
// consumer, and consumers must not apply values of zero (0 = "leave the
// subsystem default alone").
type Budget struct {
	Tier                Tier  `json:"tier"`
	GOMEMLIMIT          int64 `json:"gomemlimit"`
	SQLiteCacheMB       int   `json:"sqlite_cache_mb"`
	ReadPool            int   `json:"read_pool"`
	MergeBufferBytes    int64 `json:"merge_buffer_bytes"`
	GOPBufferBytes      int64 `json:"gop_buffer_bytes"`
	HLSMaxStreams       int   `json:"hls_max_streams"`
	IOBudgetBytesPerSec int64 `json:"io_budget_bytes_per_sec"`
}

// baseBudget is the static part of the table; memory-derived fields and
// overrides are applied by Plan.
func baseBudget(t Tier) Budget {
	switch t {
	case TierTiny:
		return Budget{
			Tier:             t,
			SQLiteCacheMB:    8,
			ReadPool:         4, // the dashboard fires 4 concurrent reads; fewer blocks
			MergeBufferBytes: 1 * MiB,
			GOPBufferBytes:   16 * MiB,
			HLSMaxStreams:    2,
		}
	case TierSmall:
		return Budget{
			Tier:             t,
			SQLiteCacheMB:    16,
			ReadPool:         4,
			MergeBufferBytes: 1 * MiB,
			GOPBufferBytes:   24 * MiB,
			HLSMaxStreams:    4,
		}
	case TierLarge:
		return Budget{
			Tier:                t,
			SQLiteCacheMB:       64,
			ReadPool:            6,
			MergeBufferBytes:    16 * MiB,
			GOPBufferBytes:      64 * MiB,
			HLSMaxStreams:       12,
			IOBudgetBytesPerSec: 50 * MiB,
		}
	default: // TierNormal
		return Budget{
			Tier:             TierNormal,
			SQLiteCacheMB:    32,
			ReadPool:         5,
			MergeBufferBytes: 4 * MiB,
			GOPBufferBytes:   32 * MiB,
			HLSMaxStreams:    6,
		}
	}
}

// Plan resolves the budget for one probe. It is pure: same inputs, same
// output, no I/O. Callers apply the result once at startup (and may re-plan
// on a manual tier change) — never per request.
func Plan(p Probe, o Overrides) Budget {
	t := o.Tier
	if !t.Valid() {
		t = Classify(p)
	}
	b := baseBudget(t)
	b.GOMEMLIMIT = ComputeHeapLimit(p.MemTotal, p.CgroupLimit, 0, HeapParams{})

	if o.GOMEMLIMIT > 0 {
		b.GOMEMLIMIT = o.GOMEMLIMIT
	}
	if o.SQLiteCacheMB > 0 {
		b.SQLiteCacheMB = o.SQLiteCacheMB
	}
	if o.ReadPool > 0 {
		b.ReadPool = o.ReadPool
	}
	if o.MergeBufferBytes > 0 {
		b.MergeBufferBytes = o.MergeBufferBytes
	}
	if o.GOPBufferBytes > 0 {
		b.GOPBufferBytes = o.GOPBufferBytes
	}
	if o.HLSMaxStreams > 0 {
		b.HLSMaxStreams = o.HLSMaxStreams
	}
	if o.IOBudgetBytesPerSec > 0 {
		b.IOBudgetBytesPerSec = o.IOBudgetBytesPerSec
	}
	return b
}
