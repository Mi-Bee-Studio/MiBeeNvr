package autodiscover

import (
	"context"
	"errors"
	"sync"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// scannerRunner is the active-sweep lifecycle surface the Service drives.
type scannerRunner interface {
	Run(ctx context.Context)
}

// helloListener is the passive WS-Discovery listener lifecycle surface.
type helloListener interface {
	Start(ctx context.Context) error
	Stop()
}

// Service orchestrates background ONVIF auto-discovery. It implements
// internal/app.Service and wires together the passive HelloListener and the active
// Scanner, both feeding the shared Adder.
//
// The service is ALWAYS registered (default OFF). Its two discovery modes
// follow the live config: Reconfigure() starts, restarts or stops them when
// the auto-discover settings are saved, so enabling or disabling discovery no
// longer requires an NVR restart.
type Service struct {
	cfg   *config.AutoDiscoverConfig
	adder *Adder

	// Factories for the two discovery modes. Overridable in tests so the
	// reconfigure lifecycle can be pinned without real multicast sockets.
	newScanner  func(*Adder, int) scannerRunner
	newListener func(string, func(onvif.DiscoveredDevice)) (helloListener, error)

	mu       sync.Mutex
	baseCtx  context.Context
	cancel   context.CancelFunc
	listener helloListener
	scanner  scannerRunner
	started  bool
}

// New constructs a Service from its dependencies. cfg is the effective
// AutoDiscoverConfig (ApplyDefaults already applied) and is held by pointer:
// settings PUTs mutate it in place and Reconfigure re-reads it. camMgr is typed
// as CameraEnroller (an interface satisfied by *camera.CameraManager) so the
// adder can be unit-tested with a fake; db/bus are the shared instances from
// internal/app, bus may be nil.
func New(cfg *config.AutoDiscoverConfig, camMgr CameraEnroller, db *storage.DB, bus *event.EventBus) *Service {
	adder := NewAdder(cfg, camMgr, db, bus)
	return &Service{
		cfg:   cfg,
		adder: adder,
		newScanner: func(a *Adder, intervalSeconds int) scannerRunner {
			return NewScanner(a, intervalSeconds)
		},
		newListener: func(iface string, handler func(onvif.DiscoveredDevice)) (helloListener, error) {
			return onvif.NewHelloListener(iface, handler)
		},
	}
}

// Name implements internal/app.Service.
func (s *Service) Name() string { return "autodiscover" }

// SetCredentialProber wires the default-credential probe hook (#credprobe)
// through to the Adder.
func (s *Service) SetCredentialProber(p CredentialProber) {
	s.adder.SetCredentialProber(p)
}

// Start records the lifecycle context and applies the current config. With
// auto-discover disabled this starts nothing (the settings PUT can enable it
// later via Reconfigure).
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	s.started = true
	s.baseCtx = ctx
	s.applyLocked()
	return nil
}

// Stop tears down both modes. Idempotent.
func (s *Service) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = false
	s.baseCtx = nil
	s.teardownLocked()
	return nil
}

// Reconfigure re-applies the current cfg to the running service: it starts,
// restarts or stops the passive listener and the active scanner without a
// process restart. Called by the settings API after auto-discover settings
// are saved. Safe to call before Start (no-op) and concurrently with Stop.
func (s *Service) Reconfigure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return nil
	}
	s.teardownLocked()
	s.applyLocked()
	return nil
}

// applyLocked launches discovery according to the current config. Caller
// holds s.mu.
func (s *Service) applyLocked() {
	if !s.cfg.AutoDiscoverEnabled() {
		if s.baseCtx != nil {
			logger.Info("auto-discover disabled; discovery stopped")
		}
		return
	}
	if s.baseCtx == nil || s.baseCtx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.baseCtx)
	s.cancel = cancel

	// Passive mode: resident Hello listener. Degrades gracefully on bind
	// failure (e.g. port 3702 unavailable, no multicast interface) -- the
	// scanner still provides discovery, just with higher latency. Start blocks
	// (it owns the receive loop), so it runs on its own goroutine.
	if s.cfg.ListenForHelloEnabled() {
		listener, err := s.newListener(s.cfg.NetworkInterface, s.handleDiscovered)
		if err != nil {
			logger.Warn("Hello listener construction failed; falling back to scanner-only mode",
				"error", err, "interface", s.cfg.NetworkInterface)
		} else {
			s.listener = listener
			go func() {
				if err := listener.Start(ctx); err != nil && !errors.Is(err, onvif.ErrListenerStopped) {
					logger.Warn("Hello listener start failed; falling back to scanner-only mode",
						"error", err, "interface", s.cfg.NetworkInterface)
				}
			}()
		}
	} else {
		logger.Info("auto-discover passive listener disabled by config (scanner-only mode)")
	}

	// Active mode: periodic Probe sweep. Always runs -- it is the backstop for
	// devices that don't send Hello and for listener bind failures.
	s.scanner = s.newScanner(s.adder, s.cfg.ScanIntervalSeconds)
	go s.scanner.Run(ctx)

	logger.Info("auto-discover service started",
		"scan_interval_s", s.cfg.ScanIntervalSeconds,
		"hello_listener", s.cfg.ListenForHelloEnabled(),
		"interface", s.cfg.NetworkInterface)
}

// teardownLocked cancels the running modes and releases the listener. Caller
// holds s.mu.
func (s *Service) teardownLocked() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.listener != nil {
		s.listener.Stop()
		s.listener = nil
	}
	s.scanner = nil
}

// handleDiscovered is the callback wired into the HelloListener. It offloads
// work to a goroutine because the listener runs on a single recv loop and must
// not block on enrichment/DB writes. The scanner already offloads per-device,
// so this mirrors that contract.
func (s *Service) handleDiscovered(dev onvif.DiscoveredDevice) {
	go s.adder.HandleDiscovered(context.Background(), dev)
}

// AdderForTest exposes the Adder for tests that want to drive enrollment
// directly without the listener/scanner. Production code should go through
// Start(). Kept unexported-by-convention via the ForTest suffix to signal intent.
func (s *Service) AdderForTest() *Adder { return s.adder }
