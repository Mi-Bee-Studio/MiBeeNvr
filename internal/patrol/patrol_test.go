package patrol

// White-box tests: Start/Stop exercise the lifecycle, and tickRun is driven
// directly so dwell/schedule/manual-pause behavior is deterministic (no
// real-timer flakiness).

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/stretchr/testify/require"
)

// --- fakes -----------------------------------------------------------------

type fakeTour struct {
	supported  bool
	supportErr error
	tours      map[string][]onvif.TourSpot // name -> spots pushed by EnsureTour
	started    int
	paused     int
	stopped    int
	startErr   error
}

func (f *fakeTour) Supported(context.Context) (bool, error) {
	if f.supportErr != nil {
		return false, f.supportErr
	}
	return f.supported, nil
}

func (f *fakeTour) EnsureTour(_ context.Context, name string, spots []onvif.TourSpot) (string, error) {
	if f.tours == nil {
		f.tours = map[string][]onvif.TourSpot{}
	}
	f.tours[name] = spots
	return "tour-1", nil
}

func (f *fakeTour) Start(context.Context, string) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.started++
	return nil
}

func (f *fakeTour) Pause(context.Context, string) error { f.paused++; return nil }
func (f *fakeTour) Stop(context.Context, string) error  { f.stopped++; return nil }

type harness struct {
	m         *Manager
	cameraID  string
	gotoCalls []string
	tour      *fakeTour
	cfg       *config.PatrolConfig
	now       time.Time
}

func newHarness(t *testing.T, cfg *config.PatrolConfig, tour *fakeTour) *harness {
	t.Helper()
	h := &harness{
		m:        New(nil),
		cameraID: "cam-1",
		tour:     tour,
		cfg:      cfg,
		now:      time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local),
	}
	h.m.now = func() time.Time { return h.now }
	h.m.Config = func(string) *config.PatrolConfig { return h.cfg }
	h.m.Cameras = func() []string { return []string{h.cameraID} }
	h.m.Presets = func(context.Context, string) ([]onvif.PTZPreset, error) {
		return []onvif.PTZPreset{{Token: "1", Name: "door"}, {Token: "2", Name: "yard"}}, nil
	}
	h.m.GoTo = func(_ context.Context, _ string, token string) error {
		h.gotoCalls = append(h.gotoCalls, token)
		return nil
	}
	h.m.Tours = func(context.Context, string) (onvif.TourController, error) {
		if h.tour == nil {
			return nil, onvif.ErrNoTourSupport
		}
		return h.tour, nil
	}
	return h
}

func patrolCfg(mode string, steps ...config.PatrolStep) *config.PatrolConfig {
	return &config.PatrolConfig{Enabled: true, Mode: mode, Steps: steps}
}

// --- tier resolution --------------------------------------------------------

func TestStartNVRTierExplicit(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}, config.PatrolStep{PresetToken: "2"}), nil)
	st, err := h.m.Start(context.Background(), h.cameraID)
	require.NoError(t, err)
	require.Equal(t, TierNVR, st.Tier)
	require.Equal(t, StateRunning, st.State)
}

func TestStartAutoFallsBackWhenUnsupported(t *testing.T) {
	h := newHarness(t, patrolCfg("", config.PatrolStep{PresetToken: "1"}), &fakeTour{supported: false})
	st, err := h.m.Start(context.Background(), h.cameraID)
	require.NoError(t, err)
	require.Equal(t, TierNVR, st.Tier, "auto mode must fall back to the NVR tier")
}

func TestStartAutoUsesNativeWhenSupported(t *testing.T) {
	tour := &fakeTour{supported: true}
	h := newHarness(t, patrolCfg("", config.PatrolStep{PresetToken: "1", DwellSec: 5}, config.PatrolStep{PresetToken: "2", DwellSec: 7}), tour)
	st, err := h.m.Start(context.Background(), h.cameraID)
	require.NoError(t, err)
	require.Equal(t, TierNative, st.Tier)
	spots := tour.tours[nativeTourName]
	require.Len(t, spots, 2)
	require.Equal(t, "1", spots[0].PresetToken)
	require.Equal(t, 5*time.Second, spots[0].StayTime)
	require.Equal(t, 7*time.Second, spots[1].StayTime)
	require.Equal(t, 1, tour.started, "tour must be started immediately")
}

func TestStartForcedNativeUnsupportedFails(t *testing.T) {
	h := newHarness(t, patrolCfg("native", config.PatrolStep{PresetToken: "1"}), &fakeTour{supported: false})
	_, err := h.m.Start(context.Background(), h.cameraID)
	require.Error(t, err)
	require.ErrorIs(t, err, onvif.ErrNoTourSupport)
}

func TestStartUnknownPresetRejected(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "999"}), nil)
	_, err := h.m.Start(context.Background(), h.cameraID)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown preset")
}

func TestStartNotConfiguredRejected(t *testing.T) {
	h := newHarness(t, &config.PatrolConfig{Enabled: false}, nil)
	_, err := h.m.Start(context.Background(), h.cameraID)
	require.Error(t, err)
}

// --- NVR tier stepping -------------------------------------------------------

func TestNVRTickAdvancesSteps(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr",
		config.PatrolStep{PresetToken: "1", DwellSec: 3},
		config.PatrolStep{PresetToken: "2", DwellSec: 3},
	), nil)
	r, err := h.m.buildRun(context.Background(), h.cameraID, h.cfg)
	require.NoError(t, err)
	require.Equal(t, TierNVR, r.tier)

	ctx := context.Background()
	// At step 0; two ticks < dwell → stay, third tick reaches dwell → advance.
	require.True(t, h.m.tickRun(ctx, r))
	require.True(t, h.m.tickRun(ctx, r))
	require.Empty(t, h.gotoCalls)
	require.True(t, h.m.tickRun(ctx, r))
	require.Equal(t, []string{"2"}, h.gotoCalls, "after dwell elapses the tour moves to step 1")
	require.Equal(t, 1, r.stepIdx)
	require.Equal(t, 1, r.snapshot().Step)
	// Second transition wraps back to step 0.
	h.m.tickRun(ctx, r)
	h.m.tickRun(ctx, r)
	h.m.tickRun(ctx, r)
	require.Equal(t, []string{"2", "1"}, h.gotoCalls, "the tour wraps to the first preset")
}

func TestNVRRetriesTransientGotoFailure(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr",
		config.PatrolStep{PresetToken: "1", DwellSec: 3}, config.PatrolStep{PresetToken: "2", DwellSec: 3},
	), nil)
	fail := true
	h.m.GoTo = func(_ context.Context, _ string, token string) error {
		if fail {
			return errors.New("device busy")
		}
		h.gotoCalls = append(h.gotoCalls, token)
		return nil
	}
	r, err := h.m.buildRun(context.Background(), h.cameraID, h.cfg)
	require.NoError(t, err)
	ctx := context.Background()
	h.m.tickRun(ctx, r)
	h.m.tickRun(ctx, r)
	h.m.tickRun(ctx, r) // dwell reached, goto fails → run survives, retries
	fail = false
	h.m.tickRun(ctx, r) // retry lands
	require.Equal(t, []string{"2"}, h.gotoCalls)
	require.Equal(t, StateRunning, r.snapshot().State)
}

// --- manual pause / auto resume ----------------------------------------------

func TestManualPauseAutoResume(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}, config.PatrolStep{PresetToken: "2", DwellSec: 3}), nil)
	h.cfg.ResumeAfterSec = 30
	registerRun(t, h)
	r := h.m.runs[h.cameraID]
	require.NotNil(t, r)

	h.m.NotifyManualPTZ(h.cameraID)
	require.Equal(t, StatePausedManual, r.snapshot().State)

	// Ticks before the resume deadline keep it parked.
	h.m.tickRun(context.Background(), r)
	require.Equal(t, StatePausedManual, r.snapshot().State)

	// Past the deadline the next tick resumes.
	h.now = h.now.Add(31 * time.Second)
	h.m.tickRun(context.Background(), r)
	require.Equal(t, StateRunning, r.snapshot().State)
}

func TestManualPauseStaysWithoutResumeAfter(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}), nil)
	registerRun(t, h)
	r := h.m.runs[h.cameraID]
	require.NotNil(t, r)
	h.m.NotifyManualPTZ(h.cameraID)
	h.now = h.now.Add(2 * time.Hour)
	h.m.tickRun(context.Background(), r)
	require.Equal(t, StatePausedManual, r.snapshot().State, "resume_after_s=0 stays paused")
}

func TestNotifyManualPTZIgnoredWhenNotRunning(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}), nil)
	h.m.NotifyManualPTZ(h.cameraID) // must not panic / create a run
	require.Equal(t, StateStopped, h.m.Status(h.cameraID).State)
}

// --- native tier runtime ------------------------------------------------------

func TestNativePauseResumeForwarded(t *testing.T) {
	tour := &fakeTour{supported: true}
	h := newHarness(t, patrolCfg("native", config.PatrolStep{PresetToken: "1"}), tour)
	r := registerRun(t, h)
	require.Equal(t, TierNative, r.tier)

	require.NoError(t, h.m.Pause(h.cameraID))
	require.Equal(t, 1, tour.paused)
	require.Equal(t, StatePaused, r.snapshot().State)
	require.NoError(t, h.m.Resume(context.Background(), h.cameraID))
	require.Equal(t, 2, tour.started, "resume rides Start (no ONVIF Resume op)")
	require.Equal(t, StateRunning, r.snapshot().State)
}

func TestNativeManualPauseForwardsToTour(t *testing.T) {
	tour := &fakeTour{supported: true}
	h := newHarness(t, patrolCfg("native", config.PatrolStep{PresetToken: "1"}), tour)
	registerRun(t, h)
	r := h.m.runs[h.cameraID]
	require.NotNil(t, r)
	h.m.NotifyManualPTZ(h.cameraID)
	require.Equal(t, StatePausedManual, r.snapshot().State)
	require.Equal(t, 1, tour.paused)
}

func TestNativeStopStopsTour(t *testing.T) {
	tour := &fakeTour{supported: true}
	h := newHarness(t, patrolCfg("native", config.PatrolStep{PresetToken: "1"}), tour)
	r, err := h.m.buildRun(context.Background(), h.cameraID, h.cfg)
	require.NoError(t, err)
	_ = r
	registerRun(t, h)
	require.NoError(t, h.m.Stop(context.Background(), h.cameraID))
	require.Equal(t, 1, tour.stopped)
	require.Equal(t, StateStopped, h.m.Status(h.cameraID).State)
}

// registerRun builds a run, installs it into the manager and returns it.
// Several entry points (NotifyManualPTZ, Pause/Resume, Stop) look the run up
// in Manager.runs; building one directly mirrors what Start does without
// spawning the supervisor goroutine.
func registerRun(t *testing.T, h *harness) *run {
	t.Helper()
	r, err := h.m.buildRun(context.Background(), h.cameraID, h.cfg)
	require.NoError(t, err)
	r.cancel = func() {}
	r.done = make(chan struct{})
	close(r.done)
	h.m.mu.Lock()
	h.m.runs[h.cameraID] = r
	h.m.mu.Unlock()
	return r
}

func TestStopReturnHomeGoesToFirstPreset(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr",
		config.PatrolStep{PresetToken: "1"},
		config.PatrolStep{PresetToken: "2", DwellSec: 3},
	), nil)
	h.cfg.ReturnHome = true
	registerRun(t, h)
	require.NoError(t, h.m.Stop(context.Background(), h.cameraID))
	require.Equal(t, []string{"1"}, h.gotoCalls, "return home recalls the first preset")
}

func TestStopWithoutRunErrors(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}), nil)
	require.Error(t, h.m.Stop(context.Background(), h.cameraID))
}

// --- schedule window -----------------------------------------------------------

func TestScheduleWindowContains(t *testing.T) {
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, time.Local)
	cases := []struct {
		window string
		at     time.Time
		want   bool
	}{
		{"07:00-22:00", day.Add(8 * time.Hour), true},
		{"07:00-22:00", day.Add(23 * time.Hour), false},
		{"07:00-22:00", day.Add(6 * time.Hour), false},
		{"07:00-22:00", day, false},
		{"22:00-06:00", day.Add(23 * time.Hour), true},  // overnight wrap
		{"22:00-06:00", day.Add(2 * time.Hour), true},   // past midnight
		{"22:00-06:00", day.Add(12 * time.Hour), false}, // midday
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, scheduleWindowContains(tc.window, tc.at), "window %s at %s", tc.window, tc.at.Format("15:04"))
	}
}

func TestTicksParkOutsideScheduleWindow(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}), nil)
	h.cfg.Schedule = "07:00-22:00"
	r, err := h.m.buildRun(context.Background(), h.cameraID, h.cfg)
	require.NoError(t, err)
	require.Equal(t, StateRunning, r.snapshot().State) // 12:00 local, inside

	h.now = time.Date(2026, 12, 24, 23, 0, 0, 0, time.Local)
	h.m.tickRun(context.Background(), r)
	require.Equal(t, StateIdle, r.snapshot().State)

	h.now = time.Date(2026, 12, 25, 8, 0, 0, 0, time.Local)
	h.m.tickRun(context.Background(), r)
	require.Equal(t, StateRunning, r.snapshot().State, "the window re-opening resumes the tour")
}

// --- lifecycle ------------------------------------------------------------------

func TestDoubleStartRejected(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}), nil)
	_, err := h.m.Start(context.Background(), h.cameraID)
	require.NoError(t, err)
	_, err = h.m.Start(context.Background(), h.cameraID)
	require.Error(t, err)
	require.NoError(t, h.m.Stop(context.Background(), h.cameraID))
	// After a stop the camera can start again.
	_, err = h.m.Start(context.Background(), h.cameraID)
	require.NoError(t, err)
	require.NoError(t, h.m.Stop(context.Background(), h.cameraID))
}

func TestStatusStoppedWhenNoRun(t *testing.T) {
	h := newHarness(t, patrolCfg("nvr", config.PatrolStep{PresetToken: "1"}), nil)
	require.Equal(t, StateStopped, h.m.Status(h.cameraID).State)
}
