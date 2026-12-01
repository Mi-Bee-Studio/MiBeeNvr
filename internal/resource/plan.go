package resource

// MiB and GiB keep the budget table readable without importing a units package.
const (
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)

// Overrides lets an operator pin any single value. Zero means "use the plan".
// Tier forces a whole row (NVR_RESOURCE_TIER / resources.tier); the memory
// derived values are still computed from the real host, so forcing "large" on
// a 1 GiB box raises concurrency but never invents RAM.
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
	Tier                Tier
	GOMEMLIMIT          int64
	SQLiteCacheMB       int
	ReadPool            int
	MergeBufferBytes    int64
	GOPBufferBytes      int64
	HLSMaxStreams       int
	IOBudgetBytesPerSec int64
}

// heapCap is the ceiling for the Go heap per tier. It intentionally stops
// well short of total RAM: the page cache is what makes recording I/O cheap,
// so the heap must stay a minority tenant.
func heapCap(t Tier) int64 {
	switch t {
	case TierTiny:
		return 512 * MiB
	case TierSmall, TierNormal:
		return 1 * GiB
	default:
		return 2 * GiB
	}
}

// minHeap matches internal/memlimit: below this the runtime itself thrashes.
const minHeap int64 = 64 * MiB

// baseBudget is the static part of the table. Memory-derived fields
// (GOMEMLIMIT) and overrides are applied by Plan.
func baseBudget(t Tier) Budget {
	switch t {
	case TierTiny:
		return Budget{
			Tier:             t,
			SQLiteCacheMB:    8,
			ReadPool:         2,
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
			ReadPool:         4,
			MergeBufferBytes: 4 * MiB,
			GOPBufferBytes:   32 * MiB,
			HLSMaxStreams:    6,
		}
	}
}

// heapFor applies the 45% rule then clamps into [minHeap, heapCap(tier)].
func heapFor(mem int64, t Tier) int64 {
	if mem <= 0 {
		return 0
	}
	v := mem * 45 / 100
	if v > heapCap(t) {
		v = heapCap(t)
	}
	if v < minHeap {
		v = minHeap
	}
	return v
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
	b.GOMEMLIMIT = heapFor(EffectiveMemory(p), t)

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
