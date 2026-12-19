package storage

// Disk-pressure write guard: an architectural backstop that makes it
// impossible for recordings to fill the volume to 100% even when the cleanup
// sweeper is stalled, slow, or blocked on a protected row.
//
// The guard reads the filesystem usage on a short interval (throttled per
// CreateSegment call) and, once usage crosses the configured threshold,
// refuses to create new segments. Recorders already have a "storage failed —
// keep the stream live, skip disk writes" path (`isStorageFailed` /
// `handleStorageFailure`), and SegmentStore callers (merge, transcode, upload)
// surface the error; nothing has to know about disk pressure specifically.
//
// Hysteresis: writes resume only after usage drops a few percentage points
// below the threshold, so a deletion sweep that frees just enough space does
// not oscillate create/refuse every segment.
//
// The threshold is the SAME value the cleanup sweeper uses
// (cleanup.disk_threshold_percent): cleanup deletes oldest recordings when
// usage exceeds it, and the write guard stops creating new ones when it is
// crossed — the two act together, so the sweeper always has headroom to run.

import (
	"context"
	"fmt"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

const (
	// diskGuardCheckInterval throttles the statfs read on the CreateSegment
	// hot path (one statfs per interval, not per segment — a 13-camera fleet
	// at 30s rotation is ~26 CreateSegment calls/minute).
	diskGuardCheckInterval = 5 * time.Second
	// diskGuardHysteresisPct is how far below the limit usage must drop
	// before the guard reopens the write path (prevents create/refuse flapping
	// while a cleanup sweep is still running).
	diskGuardHysteresisPct = 3
)

// SetDiskLimitPercent configures the disk-pressure write guard threshold
// (percentage of the storage filesystem, same scale as
// cleanup.disk_threshold_percent). 0 disables the guard. Wired from the
// cleanup config at startup and on settings PUT.
func (m *Manager) SetDiskLimitPercent(pct int) {
	if pct < 0 {
		pct = 0
	}
	m.diskLimitPct.Store(int32(pct))
}

// DiskLimitPercent reports the configured guard threshold (0 = disabled).
func (m *Manager) DiskLimitPercent() int {
	return int(m.diskLimitPct.Load())
}

// SetDiskGuardHook registers a callback fired when the guard trips (usage
// crossed the limit) so the cleanup sweeper can run immediately instead of
// waiting for its next interval. Wired from app startup. Safe to call once;
// pass nil to clear.
func (m *Manager) SetDiskGuardHook(fn func()) {
	m.diskGuardHookMu.Lock()
	m.diskGuardHook = fn
	m.diskGuardHookMu.Unlock()
}

// DiskPressure reports whether the write guard is currently engaged
// (usage at/above the limit). Observability hook for diagnostics/health.
func (m *Manager) DiskPressure() bool {
	return m.diskPressure.Load()
}

// diskUsagePercent reads the filesystem usage of the given path. Returns
// (0, false) when the measurement is unavailable — callers fail open.
func (m *Manager) diskUsagePercentFor(path string) (int, int64, bool) {
	usageFn := m.diskGuardUsageFn
	if usageFn == nil {
		usageFn = statfsFree
	}
	total, free, err := usageFn(path)
	if err != nil || total <= 0 {
		return 0, 0, false
	}
	return int(float64(total-free) / float64(total) * 100), free, true
}

// checkDiskGuard evaluates the write guard for a target root. Returns true
// when writes are allowed (below the limit, disabled, or measurement failed).
//
// The state transition (below→above) fires the cleanup hook exactly once per
// crossing, so a stuck sweeper is nudged immediately rather than only on its
// next scheduled tick.
func (m *Manager) checkDiskGuard(targetRoot string) bool {
	limit := m.DiskLimitPercent()
	if limit <= 0 {
		// Guard disabled. Reset any latched pressure state so enabling it
		// later starts from a fresh measurement.
		if m.diskPressure.Swap(false) {
			logger.Info("disk guard disabled — write path reopened")
		}
		return true
	}

	nowNs := time.Now().UnixNano()
	last := m.lastDiskCheckNs.Load()
	if last != 0 && nowNs-last < int64(diskGuardCheckInterval) {
		// Within the throttle window — use the cached verdict.
		return !m.diskPressure.Load()
	}
	if !m.lastDiskCheckNs.CompareAndSwap(last, nowNs) {
		// Another goroutine is measuring right now; use the cached verdict.
		return !m.diskPressure.Load()
	}

	pct, _, ok := m.diskUsagePercentFor(targetRoot)
	if !ok {
		// Measurement failure: fail open (never block writes on a statfs
		// hiccup). Clear a latched pressure state.
		if m.diskPressure.Swap(false) {
			logger.Warn("disk guard: usage probe failed — write path reopened")
		}
		return true
	}

	wasPressed := m.diskPressure.Load()
	if !wasPressed {
		if pct >= limit {
			if m.diskPressure.CompareAndSwap(false, true) {
				logger.Warn("disk guard tripped — new segment writes blocked until cleanup frees space",
					"usage_percent", pct, "limit_percent", limit)
				m.fireDiskGuardHook()
			}
			return false
		}
		return true
	}

	// Pressed: reopen only once usage falls a hysteresis band below the limit.
	if pct <= limit-diskGuardHysteresisPct {
		if m.diskPressure.CompareAndSwap(true, false) {
			logger.Info("disk guard released — write path reopened",
				"usage_percent", pct, "limit_percent", limit)
		}
		return true
	}
	return false
}

// fireDiskGuardHook invokes the registered cleanup nudge callback.
func (m *Manager) fireDiskGuardHook() {
	m.diskGuardHookMu.RLock()
	fn := m.diskGuardHook
	m.diskGuardHookMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// WaitDiskGuard waits until writes are allowed or ctx is done. Used by
// non-recorder callers (merge/transcode) that want to defer rather than fail.
// Returns false when ctx ends first.
func (m *Manager) WaitDiskGuard(ctx context.Context) bool {
	if m.checkDiskGuard(m.currentRoot()) {
		return true
	}
	t := time.NewTicker(diskGuardCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			if m.checkDiskGuard(m.currentRoot()) {
				return true
			}
		}
	}
}

// diskFullError builds the error CreateSegment returns when the guard blocks.
func (m *Manager) diskFullError(pct int) error {
	return &model.StorageFullError{Message: fmt.Sprintf(
		"disk usage %d%% at/above the write guard limit %d%% — waiting for cleanup to free space",
		pct, m.DiskLimitPercent())}
}
