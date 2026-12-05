package recorder

import (
	"sync"
	"sync/atomic"
)

// Per-camera RTP clock-discontinuity counters.
//
// The GB28181 writer closes a segment whenever the upstream RTP clock domain
// jumps (internal/recorder/gb28181.go). An OCCASIONAL jump is a device
// re-INVITE or reboot; a CHRONIC one is a device-side clock problem (observed:
// +5.000s every ~30s on a third-party GB agent, 7-day evidence in
// mibee-nvr#75). The camera time-sync surface surfaces the counter so the
// operator can tell "drifts between sparse NTP syncs" from "healthy".

var (
	clockJumpMu    sync.RWMutex
	clockJumpCount = map[string]*atomic.Int64{}
)

// RecordRTPClockJump bumps the per-camera clock-discontinuity counter.
// Cheap enough for the per-jump log path.
func RecordRTPClockJump(cameraID string) {
	clockJumpMu.RLock()
	c, ok := clockJumpCount[cameraID]
	clockJumpMu.RUnlock()
	if ok {
		c.Add(1)
		return
	}
	clockJumpMu.Lock()
	defer clockJumpMu.Unlock()
	if c, ok := clockJumpCount[cameraID]; ok {
		c.Add(1)
		return
	}
	clockJumpCount[cameraID] = &atomic.Int64{}
	clockJumpCount[cameraID].Add(1)
}

// RTPClockJumpCount returns how many RTP clock-domain discontinuities the
// recorder has seen for a camera since process start (0 = none/unknown).
func RTPClockJumpCount(cameraID string) int64 {
	clockJumpMu.RLock()
	defer clockJumpMu.RUnlock()
	if c, ok := clockJumpCount[cameraID]; ok {
		return c.Load()
	}
	return 0
}
