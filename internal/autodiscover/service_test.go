package autodiscover

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
)

func TestService_Name(t *testing.T) {
	t.Helper()
	s := New(&config.AutoDiscoverConfig{}, nil, nil, nil)
	if got := s.Name(); got != "autodiscover" {
		t.Errorf("Name() = %q, want autodiscover", got)
	}
}

func TestService_StartStopIdempotent(t *testing.T) {
	t.Helper()
	// Disabled listener (no real network) + a scanner that exits on ctx cancel.
	// ListenForHello is left default-true but NewHelloListener will fail to bind
	// a real multicast socket in CI; Service must degrade to scanner-only rather
	// than error. We assert Start returns nil and Stop is clean.
	cfg := &config.AutoDiscoverConfig{
		ScanIntervalSeconds: 30,
	}
	s := New(cfg, nil, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start returned error: %v (listener bind failure must degrade, not error)", err)
	}
	// Double Start is a no-op (started flag).
	if err := s.Start(ctx); err != nil {
		t.Fatalf("second Start returned error: %v", err)
	}
	// Give the scanner a moment to enter its loop, then stop.
	time.Sleep(50 * time.Millisecond)
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop returned error: %v", err)
	}
	// Double Stop is a no-op.
	if err := s.Stop(); err != nil {
		t.Fatalf("second Stop returned error: %v", err)
	}
}

func TestNewScanner_EnforcesMinimumInterval(t *testing.T) {
	t.Helper()
	// ScanIntervalSeconds below 30 must be clamped to 30 — RPi-3B safety.
	adder := NewAdder(&config.AutoDiscoverConfig{}, nil, nil, nil)
	sc := NewScanner(adder, 5)
	if sc.interval != 30*time.Second {
		t.Errorf("interval = %v, want 30s (clamped floor)", sc.interval)
	}
}

func TestNewScanner_RespectsValidInterval(t *testing.T) {
	t.Helper()
	adder := NewAdder(&config.AutoDiscoverConfig{}, nil, nil, nil)
	sc := NewScanner(adder, 60)
	if sc.interval != 60*time.Second {
		t.Errorf("interval = %v, want 60s", sc.interval)
	}
}

// --- live reconfiguration (hot reload) -------------------------------------

// fakeScanner records its Run lifecycle and exits when its ctx is cancelled.
type fakeScanner struct {
	run  chan struct{}
	done chan struct{}
}

func (f *fakeScanner) Run(ctx context.Context) {
	close(f.run)
	<-ctx.Done()
	close(f.done)
}

// fakeHelloListener records Start/Stop; Start returns when ctx is cancelled.
type fakeHelloListener struct {
	started chan struct{}
	stopped chan struct{}
	once    sync.Once
}

func (f *fakeHelloListener) Start(ctx context.Context) error {
	close(f.started)
	<-ctx.Done()
	return onvif.ErrListenerStopped
}

func (f *fakeHelloListener) Stop() {
	f.once.Do(func() { close(f.stopped) })
}

func waitClosed(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestService_ReconfigureAppliesLive pins the hot-reload contract: saving the
// auto-discover settings must start/restart/stop discovery in the running
// process instead of requiring an NVR restart (the service is registered
// unconditionally and reads cfg through its shared pointer).
func TestService_ReconfigureAppliesLive(t *testing.T) {
	t.Helper()
	enabled := false
	cfg := &config.AutoDiscoverConfig{ScanIntervalSeconds: 30, Enabled: &enabled}
	s := New(cfg, nil, nil, nil)

	var scanners []*fakeScanner
	var listeners []*fakeHelloListener
	s.newScanner = func(_ *Adder, _ int) scannerRunner {
		f := &fakeScanner{run: make(chan struct{}), done: make(chan struct{})}
		scanners = append(scanners, f)
		return f
	}
	s.newListener = func(_ string, _ func(onvif.DiscoveredDevice)) (helloListener, error) {
		f := &fakeHelloListener{started: make(chan struct{}), stopped: make(chan struct{})}
		listeners = append(listeners, f)
		return f, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if len(scanners) != 0 || len(listeners) != 0 {
		t.Fatalf("disabled Start must not launch discovery (scanners=%d listeners=%d)", len(scanners), len(listeners))
	}

	// Enable at runtime.
	enabled = true
	if err := s.Reconfigure(); err != nil {
		t.Fatalf("Reconfigure(enable): %v", err)
	}
	if len(scanners) != 1 || len(listeners) != 1 {
		t.Fatalf("enable must launch one scanner+listener, got scanners=%d listeners=%d", len(scanners), len(listeners))
	}
	waitClosed(t, scanners[0].run, "scanner run")
	waitClosed(t, listeners[0].started, "listener start")

	// Change the scan interval: the old pair stops and a new pair starts.
	cfg.ScanIntervalSeconds = 60
	if err := s.Reconfigure(); err != nil {
		t.Fatalf("Reconfigure(interval): %v", err)
	}
	if len(scanners) != 2 || len(listeners) != 2 {
		t.Fatalf("reconfigure must restart the pair, got scanners=%d listeners=%d", len(scanners), len(listeners))
	}
	waitClosed(t, scanners[0].done, "old scanner exit")
	waitClosed(t, listeners[0].stopped, "old listener stop")

	// Disable at runtime: the current pair stops and nothing new starts.
	enabled = false
	if err := s.Reconfigure(); err != nil {
		t.Fatalf("Reconfigure(disable): %v", err)
	}
	waitClosed(t, scanners[1].done, "scanner exit on disable")
	waitClosed(t, listeners[1].stopped, "listener stop on disable")
	if len(scanners) != 2 || len(listeners) != 2 {
		t.Fatalf("disable must not launch a new pair, got scanners=%d listeners=%d", len(scanners), len(listeners))
	}

	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestService_ReconfigureBeforeStartIsNoop: the settings hook may fire while
// the app has not started the service yet; it must not launch goroutines.
func TestService_ReconfigureBeforeStartIsNoop(t *testing.T) {
	t.Helper()
	enabled := true
	cfg := &config.AutoDiscoverConfig{ScanIntervalSeconds: 30, Enabled: &enabled}
	s := New(cfg, nil, nil, nil)
	launched := 0
	s.newScanner = func(_ *Adder, _ int) scannerRunner {
		launched++
		return &fakeScanner{run: make(chan struct{}), done: make(chan struct{})}
	}
	s.newListener = func(_ string, _ func(onvif.DiscoveredDevice)) (helloListener, error) {
		launched++
		return &fakeHelloListener{started: make(chan struct{}), stopped: make(chan struct{})}, nil
	}
	if err := s.Reconfigure(); err != nil {
		t.Fatalf("Reconfigure before Start: %v", err)
	}
	if launched != 0 {
		t.Fatalf("Reconfigure before Start launched %d runners, want 0", launched)
	}
}
