// Package patrol runs the per-camera preset patrol loop (#1443): an ordered
// sequence of PTZ presets the camera walks while the patrol is running.
//
// Two executor tiers, selected per camera via PatrolConfig.Mode:
//
//   - "native" — the camera's own ONVIF preset tour (PTZNode advertises
//     SupportedPresetTour). The tour is created/reconfigured on the device
//     (EnsureTour is idempotent) and started/stopped/paused with tour
//     operations; dwell and transition timing live on the camera and survive
//     NVR restarts.
//   - "nvr" — NVR-side orchestration: a supervisor goroutine recalls each
//     preset (GoToPreset) and dwells between stops. Works on every camera
//     that has presets, including devices whose tour implementation is
//     broken or absent.
//
// Manual PTZ commands pause the patrol (NotifyManualPTZ, wired next to the
// pixgate suppressor) so an operator can grab the camera without the loop
// fighting them; it auto-resumes after ResumeAfterSec when configured.
package patrol

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
)

// Runtime states reported by Status. "idle" means started but parked outside
// its schedule window.
const (
	StateStopped      = "stopped"
	StateRunning      = "running"
	StatePaused       = "paused"
	StatePausedManual = "paused_manual"
	StateIdle         = "idle"
)

// Tour name is fixed so EnsureTour reconfigures the same device-side tour
// across NVR restarts instead of accumulating tours.
const nativeTourName = "mibee-patrol"

// defaultDwellSec applies when a step does not pin its own dwell.
const defaultDwellSec = 10

// tick is the supervisor cadence: fine enough that dwell/schedule boundaries
// land within a second, coarse enough to be free.
const tick = time.Second

// Tier names the executor actually in effect.
type Tier string

const (
	TierNative      Tier = "native"
	TierNVR         Tier = "nvr"
	TierUnsupported Tier = "unsupported"
)

// Manager runs at most one patrol per camera.
type Manager struct {
	mu  sync.Mutex
	now func() time.Time
	log *slog.Logger
	// runs is guarded by mu; each run's mutable fields live behind run.mu.
	runs map[string]*run

	// Config returns the camera's patrol block (nil = none configured).
	Config func(cameraID string) *config.PatrolConfig
	// Cameras lists camera IDs worth auto-starting (patrol enabled).
	Cameras func() []string
	// Presets lists the camera's saved presets (NVR-tier validation).
	Presets func(ctx context.Context, cameraID string) ([]onvif.PTZPreset, error)
	// GoTo recalls a preset (NVR tier).
	GoTo func(ctx context.Context, cameraID, token string) error
	// Tours returns the native tour controller (nil = not reachable).
	Tours func(ctx context.Context, cameraID string) (onvif.TourController, error)
}

// New builds a Manager. All deps must be non-nil for a tier to be usable;
// Start reports a configuration error when the tier it needs is unwired.
func New(log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		now:  time.Now,
		log:  log,
		runs: make(map[string]*run),
	}
}

type run struct {
	cameraID string
	cancel   context.CancelFunc
	done     chan struct{}

	mu          sync.Mutex
	state       string
	reason      string // why paused/idle (schedule, manual, ...)
	tier        Tier
	tourToken   string
	tourCtrl    onvif.TourController
	steps       []config.PatrolStep
	stepIdx     int
	stepElapsed time.Duration
	resumeAt    time.Time
}

// Start begins the patrol for cameraID. It fails when no patrol is
// configured (or disabled), when an explicit "native" camera does not
// actually support tours, or when the NVR tier lacks its callbacks.
func (m *Manager) Start(ctx context.Context, cameraID string) (Status, error) {
	cfg := m.configFor(cameraID)
	if cfg == nil || !cfg.Enabled || len(cfg.Steps) == 0 {
		return Status{}, fmt.Errorf("camera %q has no enabled patrol configuration", cameraID)
	}

	m.mu.Lock()
	if old, ok := m.runs[cameraID]; ok {
		st := old.snapshot()
		m.mu.Unlock()
		return st, fmt.Errorf("patrol already %s for camera %q", st.State, cameraID)
	}
	m.runs[cameraID] = nil // reserve the slot while resolving the tier
	m.mu.Unlock()

	r, err := m.buildRun(ctx, cameraID, cfg)
	if err != nil {
		m.mu.Lock()
		delete(m.runs, cameraID)
		m.mu.Unlock()
		return Status{}, err
	}

	runCtx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan struct{})
	m.mu.Lock()
	m.runs[cameraID] = r
	m.mu.Unlock()

	go m.supervise(runCtx, r)
	st := r.snapshot()
	m.log.Info("patrol started", "camera_id", cameraID, "tier", st.Tier, "steps", len(r.steps))
	return st, nil
}

// buildRun resolves the executor tier and prepares the run's initial state.
func (m *Manager) buildRun(ctx context.Context, cameraID string, cfg *config.PatrolConfig) (*run, error) {
	r := &run{cameraID: cameraID, steps: cfg.Steps, state: StateRunning}

	forcedNative := cfg.Mode == config.PatrolModeNative
	forcedNVR := cfg.Mode == config.PatrolModeNVR

	if forcedNVR {
		if err := m.validatePresets(ctx, cameraID, cfg); err != nil {
			return nil, err
		}
		r.tier = TierNVR
		return r, nil
	}

	tour, err := m.tourFor(ctx, cameraID)
	if err == nil && tour != nil {
		supported, serr := tour.Supported(ctx)
		switch {
		case serr == nil && supported:
			token, terr := tour.EnsureTour(ctx, nativeTourName, tourSpots(cfg.Steps))
			if terr != nil {
				if forcedNative {
					return nil, fmt.Errorf("camera %q: configure native tour: %w", cameraID, terr)
				}
				m.log.Warn("patrol native tour configure failed; falling back to NVR tier", "camera_id", cameraID, "error", terr)
			} else {
				if err := tour.Start(ctx, token); err != nil {
					if forcedNative {
						return nil, fmt.Errorf("camera %q: start native tour: %w", cameraID, err)
					}
					m.log.Warn("patrol native tour start failed; falling back to NVR tier", "camera_id", cameraID, "error", err)
				} else {
					r.tier = TierNative
					r.tourToken = token
					r.tourCtrl = tour
					return r, nil
				}
			}
		case forcedNative:
			wrapErr := serr
			if wrapErr == nil {
				// Device answered but does not advertise the facility.
				wrapErr = onvif.ErrNoTourSupport
			}
			return nil, fmt.Errorf("camera %q: native tour requested but device does not support preset tours (%w)", cameraID, wrapErr)
		default:
			m.log.Info("patrol native tours unsupported; using NVR tier", "camera_id", cameraID)
		}
	} else if forcedNative {
		return nil, fmt.Errorf("camera %q: native tour requested but tour controller unavailable (%v)", cameraID, err)
	}

	if err := m.validatePresets(ctx, cameraID, cfg); err != nil {
		return nil, err
	}
	r.tier = TierNVR
	return r, nil
}

// validatePresets checks that every configured step references a preset the
// camera actually has — a typo'd token would otherwise surface as a
// mid-patrol device fault.
func (m *Manager) validatePresets(ctx context.Context, cameraID string, cfg *config.PatrolConfig) error {
	if m.Presets == nil || m.GoTo == nil {
		return fmt.Errorf("camera %q: NVR patrol tier is not wired (no preset source)", cameraID)
	}
	presets, err := m.Presets(ctx, cameraID)
	if err != nil {
		return fmt.Errorf("camera %q: list presets: %w", cameraID, err)
	}
	have := make(map[string]bool, len(presets))
	for _, p := range presets {
		have[p.Token] = true
	}
	for i, s := range cfg.Steps {
		if !have[s.PresetToken] {
			return fmt.Errorf("camera %q: patrol step %d references unknown preset %q", cameraID, i, s.PresetToken)
		}
	}
	return nil
}

// Stop halts the patrol. With ReturnHome the NVR tier recalls the first
// step's preset so the camera ends where the tour began.
func (m *Manager) Stop(ctx context.Context, cameraID string) error {
	m.mu.Lock()
	r := m.runs[cameraID]
	delete(m.runs, cameraID)
	m.mu.Unlock()
	if r == nil {
		return fmt.Errorf("camera %q: patrol is not running", cameraID)
	}

	r.mu.Lock()
	tier := r.tier
	tourToken := r.tourToken
	tourCtrl := r.tourCtrl
	r.cancel()
	r.mu.Unlock()
	<-r.done

	if tier == TierNative && tourCtrl != nil {
		if err := tourCtrl.Stop(ctx, tourToken); err != nil {
			m.log.Warn("patrol native tour stop failed", "camera_id", cameraID, "error", err)
		}
	}
	if cfg := m.configFor(cameraID); cfg != nil && cfg.ReturnHome && len(cfg.Steps) > 0 && m.GoTo != nil {
		hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := m.GoTo(hctx, cameraID, cfg.Steps[0].PresetToken); err != nil {
			m.log.Warn("patrol return-home failed", "camera_id", cameraID, "error", err)
		}
	}
	m.log.Info("patrol stopped", "camera_id", cameraID, "tier", tier)
	return nil
}

// Pause halts movement (both tiers) without ending the run.
func (m *Manager) Pause(cameraID string) error {
	m.mu.Lock()
	r := m.runs[cameraID]
	m.mu.Unlock()
	if r == nil {
		return fmt.Errorf("camera %q: patrol is not running", cameraID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == StatePaused || r.state == StatePausedManual {
		return nil
	}
	if r.tier == TierNative && r.tourCtrl != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := r.tourCtrl.Pause(ctx, r.tourToken); err != nil {
			return fmt.Errorf("pause native tour: %w", err)
		}
	}
	r.state = StatePaused
	r.reason = "paused by operator"
	r.resumeAt = time.Time{}
	r.stepElapsed = 0
	return nil
}

// Resume unpauses (native tours resume via Start).
func (m *Manager) Resume(ctx context.Context, cameraID string) error {
	m.mu.Lock()
	r := m.runs[cameraID]
	m.mu.Unlock()
	if r == nil {
		return fmt.Errorf("camera %q: patrol is not running", cameraID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tier == TierNative && r.tourCtrl != nil {
		if err := r.tourCtrl.Start(ctx, r.tourToken); err != nil {
			return fmt.Errorf("resume native tour: %w", err)
		}
	}
	r.state = StateRunning
	r.resumeAt = time.Time{}
	r.reason = ""
	return nil
}

// NotifyManualPTZ is the hook fired from every manual PTZ command path (the
// same places that arm the pixgate suppressor): the operator is driving, so
// the patrol steps aside. The run auto-resumes after ResumeAfterSec when the
// camera configures that; otherwise it stays paused until told otherwise.
func (m *Manager) NotifyManualPTZ(cameraID string) {
	m.mu.Lock()
	r := m.runs[cameraID]
	m.mu.Unlock()
	if r == nil {
		return
	}
	cfg := m.configFor(cameraID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != StateRunning && r.state != StateIdle {
		return
	}
	if cfg == nil {
		return
	}
	var resumeAt time.Time
	if cfg.ResumeAfterSec > 0 {
		resumeAt = m.now().Add(time.Duration(cfg.ResumeAfterSec) * time.Second)
	}
	if r.tier == TierNative && r.tourCtrl != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := r.tourCtrl.Pause(ctx, r.tourToken); err != nil {
			m.log.Warn("patrol native tour pause failed", "camera_id", cameraID, "error", err)
		}
	}
	r.state = StatePausedManual
	r.reason = "manual PTZ"
	r.resumeAt = resumeAt
	r.stepElapsed = 0
}

// Status reports the runtime state (StateStopped when nothing runs).
func (m *Manager) Status(cameraID string) Status {
	m.mu.Lock()
	r := m.runs[cameraID]
	m.mu.Unlock()
	if r == nil {
		return Status{State: StateStopped}
	}
	return r.snapshot()
}

// Status is the externally visible patrol state.
type Status struct {
	State string `json:"state"`
	Tier  Tier   `json:"tier"`
	// Reason explains paused_manual / paused / idle states.
	Reason string `json:"reason,omitempty"`
	// Step is the 0-based index of the current stop (NVR tier).
	Step int `json:"step,omitempty"`
}

func (r *run) snapshot() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Status{State: r.state, Tier: r.tier, Reason: r.reason, Step: r.stepIdx}
}

// supervise is the per-run loop: one-second ticks drive dwell advancement
// (NVR tier), the schedule window and manual-pause auto-resume (both tiers).
func (m *Manager) supervise(ctx context.Context, r *run) {
	defer close(r.done)
	timer := m.newTicker()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.ch():
			if !m.tickRun(ctx, r) {
				return
			}
		}
	}
}

// tickRun advances one run one tick; false ends the supervisor.
func (m *Manager) tickRun(ctx context.Context, r *run) bool {
	cfg := m.configFor(r.cameraID)
	if cfg == nil || !cfg.Enabled || len(cfg.Steps) == 0 {
		// Camera or patrol removed under us — end quietly.
		m.mu.Lock()
		if m.runs[r.cameraID] == r {
			delete(m.runs, r.cameraID)
		}
		m.mu.Unlock()
		return false
	}

	inWindow := cfg.Schedule == "" || scheduleWindowContains(cfg.Schedule, m.now())
	r.mu.Lock()
	defer r.mu.Unlock()

	// Manual-pause auto-resume.
	if r.state == StatePausedManual && !r.resumeAt.IsZero() && !m.now().Before(r.resumeAt) {
		if r.tier == TierNative && r.tourCtrl != nil {
			tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := r.tourCtrl.Start(tctx, r.tourToken); err != nil {
				m.log.Warn("patrol native tour resume failed", "camera_id", r.cameraID, "error", err)
			}
		}
		r.state = StateRunning
		r.reason = ""
		r.resumeAt = time.Time{}
	}

	switch {
	case !inWindow && r.state != StatePaused && r.state != StatePausedManual:
		// Park outside the schedule window (native tours stop on the device;
		// the NVR tier simply holds position).
		if r.tier == TierNative && r.tourCtrl != nil && r.state == StateRunning {
			tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := r.tourCtrl.Stop(tctx, r.tourToken); err != nil {
				m.log.Warn("patrol native tour schedule stop failed", "camera_id", r.cameraID, "error", err)
			}
		}
		if r.state != StateIdle {
			r.state = StateIdle
			r.reason = "outside schedule window"
			m.log.Info("patrol parked (schedule window closed)", "camera_id", r.cameraID)
		}
		return true
	case inWindow && r.state == StateIdle:
		if r.tier == TierNative && r.tourCtrl != nil {
			tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := r.tourCtrl.Start(tctx, r.tourToken); err != nil {
				m.log.Warn("patrol native tour schedule start failed", "camera_id", r.cameraID, "error", err)
			}
		}
		r.state = StateRunning
		r.reason = ""
		r.stepIdx = 0
		r.stepElapsed = 0
		m.log.Info("patrol resumed (schedule window open)", "camera_id", r.cameraID)
		return true
	case !inWindow || r.state == StatePaused || r.state == StatePausedManual:
		return true
	}

	if r.tier != TierNVR || m.GoTo == nil {
		return true // native tier: the device walks the tour itself
	}

	step := cfg.Steps[r.stepIdx%len(cfg.Steps)]
	r.stepElapsed += tick
	if r.stepElapsed < dwellFor(step) {
		return true
	}
	next := (r.stepIdx + 1) % len(cfg.Steps)
	gctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := m.GoTo(gctx, r.cameraID, cfg.Steps[next].PresetToken); err != nil {
		// Transient device faults (PTZ busy, brief disconnect) must not tear
		// down the patrol — log and retry the transition next tick.
		m.log.Warn("patrol goto preset failed; will retry", "camera_id", r.cameraID, "step", next, "error", err)
		r.stepElapsed = dwellFor(step) // retry soon
		return true
	}
	r.stepIdx = next
	r.stepElapsed = 0
	return true
}

func (m *Manager) configFor(cameraID string) *config.PatrolConfig {
	if m.Config == nil {
		return nil
	}
	return m.Config(cameraID)
}

func (m *Manager) tourFor(ctx context.Context, cameraID string) (onvif.TourController, error) {
	if m.Tours == nil {
		return nil, onvif.ErrNoTourSupport
	}
	return m.Tours(ctx, cameraID)
}

func dwellFor(s config.PatrolStep) time.Duration {
	if s.DwellSec <= 0 {
		return time.Duration(defaultDwellSec) * time.Second
	}
	return time.Duration(s.DwellSec) * time.Second
}

func tourSpots(steps []config.PatrolStep) []onvif.TourSpot {
	spots := make([]onvif.TourSpot, 0, len(steps))
	for _, s := range steps {
		spots = append(spots, onvif.TourSpot{PresetToken: s.PresetToken, StayTime: dwellFor(s)})
	}
	return spots
}

// scheduleWindowContains reports whether t falls inside "HH:MM-HH:MM"; a
// window whose start is after its end wraps across midnight.
func scheduleWindowContains(window string, t time.Time) bool {
	var start, end string
	for i := 0; i < len(window); i++ {
		if window[i] == '-' {
			start, end = window[:i], window[i+1:]
			break
		}
	}
	if start == "" || end == "" {
		return true // unparseable windows were rejected at validation time
	}
	sh, sm, ok1 := parseClock(start)
	eh, em, ok2 := parseClock(end)
	if !ok1 || !ok2 {
		return true
	}
	cur := t.Hour()*60 + t.Minute()
	s := sh*60 + sm
	e := eh*60 + em
	if s <= e {
		return cur >= s && cur < e
	}
	return cur >= s || cur < e // overnight wrap
}

func parseClock(s string) (int, int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, false
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// ticker isolates time for tests.
type ticker interface {
	ch() <-chan time.Time
	Stop()
}

type realTicker struct {
	t *time.Ticker
}

func (m *Manager) newTicker() ticker {
	return realTicker{t: time.NewTicker(tick)}
}

func (t realTicker) ch() <-chan time.Time { return t.t.C }
func (t realTicker) Stop()                { t.t.Stop() }

// AutoStart starts every patrol whose config enables it and pins a schedule
// window (the supervisor parks outside the window). Patrols without a
// schedule wait for an explicit start command. Called at app start.
func (m *Manager) AutoStart(ctx context.Context) {
	if m.Cameras == nil {
		return
	}
	for _, id := range m.Cameras() {
		cfg := m.configFor(id)
		if cfg == nil || !cfg.Enabled || cfg.Schedule == "" {
			continue
		}
		if _, err := m.Start(ctx, id); err != nil {
			m.log.Warn("patrol auto-start failed", "camera_id", id, "error", err)
		}
	}
}

// StopAll ends every running patrol. Return-home is skipped here — at
// shutdown the camera is simply left where it is rather than given a new
// movement command.
func (m *Manager) StopAll(_ context.Context) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.runs))
	for id := range m.runs {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := m.Stop(ctx, id); err != nil {
			m.log.Warn("patrol shutdown stop failed", "camera_id", id, "error", err)
		}
		cancel()
	}
}
