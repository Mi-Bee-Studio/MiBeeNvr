// Package resource turns a host's memory situation into one explicit budget
// plan that every memory-sensitive subsystem can share (#1221).
//
// Historically each subsystem picked its own numbers: GOMEMLIMIT was 45% of
// RAM capped at 1 GiB (internal/memlimit), the merge buffer switched between
// 1 MiB and 4 MiB at 1.5 GiB, SQLite kept 20 MiB per connection, HLS allowed
// four streams, and every adaptive camera defaulted to a 32 MiB GOP buffer.
// On a 1 GiB board that combination is too generous; on an 8 GiB NAS most of
// the machine sits idle. Plan replaces the scattered constants with one
// table, and Classify decides which row applies.
//
// The package is deliberately pure: it reads /proc and cgroup files through
// seams, starts no goroutines and mutates no runtime state. Applying a budget
// is the caller's job, which keeps the migration incremental and the whole
// thing table-testable.
package resource

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// EnvTier is the environment variable that forces a tier for testing, CI and
// operators who want the conservative profile on a big box.
const EnvTier = "NVR_RESOURCE_TIER"

// Tier is the coarse device class the budget table is keyed on.
type Tier string

const (
	// TierTiny covers boards at or below 1 GiB of usable memory (RPi 3B class).
	TierTiny Tier = "tiny"
	// TierSmall covers 1-2 GiB boards (RPi 4 entry models, small NAS).
	TierSmall Tier = "small"
	// TierNormal covers 2-8 GiB hosts (Banana Pi M5 class, x86 mini-PC).
	TierNormal Tier = "normal"
	// TierLarge covers hosts above 8 GiB.
	TierLarge Tier = "large"
)

// Valid reports whether t is one of the four known tiers.
func (t Tier) Valid() bool {
	switch t {
	case TierTiny, TierSmall, TierNormal, TierLarge:
		return true
	}
	return false
}

// TierFromString parses a tier name (case-insensitive). The bool is false when
// the value is empty or unknown, so callers can distinguish "not set" from
// "invalid" if they need to.
func TierFromString(s string) (Tier, bool) {
	t := Tier(strings.ToLower(strings.TrimSpace(s)))
	if !t.Valid() {
		return "", false
	}
	return t, true
}

// Probe is one snapshot of the host's resources. Zero fields mean "unknown",
// which every consumer must treat conservatively.
type Probe struct {
	// MemTotal is physical RAM in bytes (/proc/meminfo MemTotal).
	MemTotal int64 `json:"mem_total"`
	// MemAvailable is the kernel's best estimate of allocatable memory.
	MemAvailable int64 `json:"mem_available"`
	// SwapTotal is configured swap in bytes (0 = no swap).
	SwapTotal int64 `json:"swap_total"`
	// CgroupLimit is the container/cgroup memory ceiling in bytes (0 = none).
	CgroupLimit int64 `json:"cgroup_limit"`
	// CPUCores is the number of usable CPUs.
	CPUCores int `json:"cpus"`
}

// Path seams for tests.
var (
	meminfoPath  = "/proc/meminfo"
	cgroupV2Path = "/sys/fs/cgroup/memory.max"
	cgroupV1Path = "/sys/fs/cgroup/memory/memory.limit_in_bytes"
)

// ReadProbe snapshots the host. Unreadable sources degrade to zero fields
// rather than failing: a non-Linux or sandboxed host simply classifies as
// TierTiny by the unknown-memory rule.
func ReadProbe() Probe {
	p := Probe{CPUCores: runtime.NumCPU()}
	p.MemTotal, p.MemAvailable, p.SwapTotal = readMeminfo()
	p.CgroupLimit = readCgroupLimit()
	return p
}

func readMeminfo() (total, available, swap int64) {
	data, err := os.ReadFile(meminfoPath)
	if err != nil {
		return 0, 0, 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kb <= 0 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		case "SwapTotal:":
			swap = kb * 1024
		}
	}
	return total, available, swap
}

func readCgroupLimit() int64 {
	if n := readLimitFile(cgroupV2Path, false); n > 0 {
		return n
	}
	return readLimitFile(cgroupV1Path, true)
}

func readLimitFile(path string, v1 bool) int64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	s := strings.TrimSpace(string(data))
	if s == "" || s == "max" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	// cgroup v1 encodes "unlimited" as PAGE_COUNTER_MAX, a value no real host
	// can have. Treat anything beyond 2^48 bytes as absent.
	if v1 && n > 1<<48 {
		return 0
	}
	return n
}

// EffectiveMemory is the tightest real ceiling: the smaller of physical RAM
// and a sane cgroup limit. 0 means "nothing known".
func EffectiveMemory(p Probe) int64 {
	limit := p.MemTotal
	if p.CgroupLimit > 0 && (limit == 0 || p.CgroupLimit < limit) {
		limit = p.CgroupLimit
	}
	if limit < 0 {
		return 0
	}
	return limit
}

// Bound thresholds. Exported values would invite callers to compare against
// them instead of calling Classify; keep them unexported.
const (
	tinyMax   int64 = 1 << 30 // 1 GiB
	smallMax  int64 = 2 << 30 // 2 GiB
	normalMax int64 = 8 << 30 // 8 GiB
)

// Classify picks the tier for a probe. Unknown memory (0) classifies as tiny:
// guessing low is recoverable, guessing high on a small board is not.
func Classify(p Probe) Tier {
	limit := EffectiveMemory(p)
	switch {
	case limit == 0, limit <= tinyMax:
		return TierTiny
	case limit <= smallMax:
		return TierSmall
	case limit <= normalMax:
		return TierNormal
	default:
		return TierLarge
	}
}

// TierFromEnv reads NVR_RESOURCE_TIER. An empty or unknown value returns
// ("", false) so callers keep the automatic classification.
func TierFromEnv() (Tier, bool) {
	return TierFromString(os.Getenv(EnvTier))
}
