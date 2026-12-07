package timelapse

import (
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

// Hot timezone swap (#timelapse-tz): a settings PUT must re-point merge
// windows and schedule evaluation without a restart. These tests pin the
// SetLocation contracts on the merge scheduler and the recording scheduler.

func TestMergeSchedulerSetLocationReschedulesNextRun(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	s := NewMergeScheduler(time.UTC)
	s.AddOrUpdate("cam-1", 24*time.Hour)

	entry, ok := s.entries["cam-1"]
	if !ok {
		t.Fatal("entry missing")
	}
	if got := entry.nextRun.In(sh); got.Hour() != 8 || got.Minute() != 0 {
		// Sanity on the fixture itself: with a UTC-aligned scheduler the next
		// run is UTC midnight, which reads as 08:00 in Shanghai — the bug
		// signature from the report.
		t.Fatalf("precondition: next run should be UTC midnight (08:00 in Shanghai), got %s", entry.nextRun)
	}

	s.SetLocation(sh)

	if got := s.Loc(); got != sh {
		t.Fatalf("location not swapped: %v", got)
	}
	if got := entry.nextRun.In(sh); got.Hour() != 0 || got.Minute() != 0 {
		t.Fatalf("after hot swap the next run should align to Shanghai midnight, got %s (in Shanghai: %s)", entry.nextRun, got)
	}
	if !entry.nextRun.After(time.Now()) {
		t.Fatalf("rescheduled next run is in the past: %s", entry.nextRun)
	}
}

func TestSchedulerSetLocationChangesScheduleEvaluation(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	s := NewScheduler(time.UTC)
	// 2026-12-07 08:30 UTC = 16:30 Shanghai. The injected clock mirrors the
	// production path: getNow converts through the CURRENT location, so the
	// closure must read s.Loc() at call time (a fixed instant would bypass
	// the swap entirely — that path is test-only).
	base := time.Date(2026, 12, 7, 8, 30, 0, 0, time.UTC)
	s.SetClockForTesting(func() time.Time { return base.In(s.Loc()) })

	cfg := config.CameraTimelapseConfig{
		Schedule: &config.ScheduleConfig{
			TimeRanges: []config.TimeRange{{Start: "08:00", End: "09:00"}},
		},
	}
	if !s.IsRecordingTime(cfg) {
		t.Fatal("precondition: 08:30 UTC must be inside the 08:00-09:00 UTC window")
	}

	s.SetLocation(sh)
	if s.IsRecordingTime(cfg) {
		// 16:30 Shanghai is outside the window once evaluated in Shanghai.
		t.Fatal("after hot swap to Shanghai the same instant must fall outside the window")
	}

	s.SetLocation(nil) // nil restores the Local default instead of panicking
	if s.Loc() != time.Local {
		t.Fatalf("nil SetLocation should fall back to time.Local, got %v", s.Loc())
	}
}

func TestPeriodicMergeManagerSetLocationAffectsWindows(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	m := NewPeriodicMergeManager(nil, nil, nil, 1, t.TempDir(), 24*time.Hour, time.UTC)
	// 2026-12-07 12:00 UTC sits inside 2026-12-07 (UTC day) but inside
	// 2026-12-07 20:00 CST — still the same CST date; use an instant whose
	// UTC date and CST date differ: 2026-12-07 16:30 UTC = 2026-12-08 00:30 CST.
	instant := time.Date(2026, 12, 7, 16, 30, 0, 0, time.UTC)
	start, _ := parseMergeRange(instant, 24*time.Hour, m.Loc())
	if got := start.In(time.UTC); got != time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("precondition: UTC-aligned window should start at 12-07 00:00 UTC, got %s", got)
	}

	m.SetLocation(sh)
	start, _ = parseMergeRange(instant, 24*time.Hour, m.Loc())
	if got := start.In(sh); got != time.Date(2026, 12, 8, 0, 0, 0, 0, sh) {
		t.Fatalf("after hot swap the window should align to the Shanghai day (12-08), got %s", got)
	}
}
