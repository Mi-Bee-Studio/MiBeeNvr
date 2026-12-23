package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/credprobe"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/discovery"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/ftp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/sntp"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// HotService owns one optional service that can be started and stopped while
// the process keeps running. The App lifecycle only starts/stops this wrapper;
// the settings hook calls Apply to change the live state.
//
// Start/Stop hand-off: a service that blocks inside Start (FTP, SNTP) runs on
// a goroutine with a cancelable context. Stop cancels that context and calls
// the service's own Stop, then waits for Start to return. Services must honor
// ctx before binding so a stop racing a start cannot leave a listener behind.
type HotService struct {
	name string
	new  func() (Service, error)

	mu      sync.Mutex
	running Service
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewHotService builds a hot slot. new is called every time the service is
// (re)started and must read the live configuration at that moment.
func NewHotService(name string, new func() (Service, error)) *HotService {
	return &HotService{name: name, new: new}
}

// Name implements Service for the wrapper itself.
func (h *HotService) Name() string { return h.name }

// Apply turns the service on or off. Idempotent; on a start error the slot is
// left off and the error is returned to the settings caller.
func (h *HotService) Apply(enabled bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !enabled {
		if h.running == nil {
			return nil
		}
		cancel, svc, done := h.cancel, h.running, h.done
		h.running, h.cancel, h.done = nil, nil, nil
		cancel()
		err := svc.Stop()
		<-done
		return err
	}
	if h.running != nil {
		return nil
	}
	svc, err := h.new()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	h.running, h.cancel, h.done = svc, cancel, done
	go func() {
		defer close(done)
		if err := svc.Start(ctx); err != nil && ctx.Err() == nil {
			slog.Error("hot service stopped", "service", h.name, "error", err)
		}
	}()
	return nil
}

// Restart stops and starts the service when it is currently running (a port or
// credential change needs a fresh listener).
func (h *HotService) Restart() error {
	h.mu.Lock()
	running := h.running != nil
	h.mu.Unlock()
	if !running {
		return nil
	}
	if err := h.Apply(false); err != nil {
		return err
	}
	return h.Apply(true)
}

// Running reports whether the slot currently owns a service.
func (h *HotService) Running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running != nil
}

// Current returns the service instance the slot currently owns (nil when
// stopped). Callers must type-assert and tolerate nil.
func (h *HotService) Current() Service {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running
}

// runtimeSlot couples a HotService with the live-config predicates that decide
// whether it should run and whether its inputs changed.
type runtimeSlot struct {
	hot         *HotService
	enabled     func(*config.Config) bool
	fingerprint func(*config.Config) string
	lastFP      string
}

// runtimeServices is the single App service owning every optional listener
// whose state is editable from the settings UI (FTP, SNTP, LAN discovery,
// mDNS and the loopback pprof server). Registered last so it starts after
// everything else and stops first, before the camera/DB teardown.
type runtimeServices struct {
	cfg       *config.Config
	store     *storage.Manager
	db        *storage.DB
	credProbe *credprobe.Service
	sntp      *HotService

	mu    sync.Mutex
	slots []*runtimeSlot
}

// newRuntimeServices wires the hot slots. The factories read cfg at start
// time, so Restart picks up port/credential changes.
func newRuntimeServices(cfg *config.Config, store *storage.Manager, db *storage.DB, credProbe *credprobe.Service) *runtimeServices {
	r := &runtimeServices{cfg: cfg, store: store, db: db, credProbe: credProbe}
	r.sntp = NewHotService("sntp", r.newSNTP)
	r.slots = []*runtimeSlot{
		{
			hot:         NewHotService("ftp", r.newFTP),
			enabled:     func(c *config.Config) bool { return c.FTP.Enabled != nil && *c.FTP.Enabled },
			fingerprint: ftpFingerprint,
		},
		{
			hot:         r.sntp,
			enabled:     func(c *config.Config) bool { return c.TimeSync.SNTP.EnabledOrDefault() },
			fingerprint: func(c *config.Config) string { return fmt.Sprintf("%s", c.TimeSync.SNTP.Listen) },
		},
		{
			hot: NewHotService("discovery", r.newDiscovery),
			enabled: func(c *config.Config) bool {
				return c.Server.Discovery.UDP.Enabled == nil || *c.Server.Discovery.UDP.Enabled
			},
			fingerprint: discoveryUDPFingerprint,
		},
		{
			hot: NewHotService("mdns", r.newMDNS),
			enabled: func(c *config.Config) bool {
				return c.Server.Discovery.MDNS.Enabled == nil || *c.Server.Discovery.MDNS.Enabled
			},
			fingerprint: mdnsFingerprint,
		},
		{
			hot: NewHotService("pprof-loopback", func() (Service, error) {
				return newPprofLoopback(), nil
			}),
			enabled:     func(c *config.Config) bool { return c.Observability.EnablePprof },
			fingerprint: func(*config.Config) string { return "pprof" },
		},
	}
	return r
}

func ftpFingerprint(c *config.Config) string {
	return fmt.Sprintf("%d|%s|%s|%s|%s|%s", c.FTP.Port, c.FTP.PassivePortRange,
		c.FTP.Username, c.FTP.Password, c.Auth.Username, c.Auth.Password)
}

func discoveryUDPFingerprint(c *config.Config) string {
	return fmt.Sprintf("%d|%s|%s|%s|%s", c.Server.Discovery.UDP.Port,
		c.Server.DeviceID, c.Server.DeviceName, c.Server.Listen, c.Server.TLSListen)
}

func mdnsFingerprint(c *config.Config) string {
	return fmt.Sprintf("%s|%s|%s|%s", c.Server.DeviceID, c.Server.DeviceName,
		c.Server.Listen, c.Server.TLSListen)
}

func (r *runtimeServices) newFTP() (Service, error) {
	addr := config.ListenAddr(r.cfg.FTP.Port)
	user, pass := r.cfg.Auth.Username, r.cfg.Auth.Password
	if r.cfg.FTP.Username != "" && r.cfg.FTP.Password != "" {
		user, pass = r.cfg.FTP.Username, r.cfg.FTP.Password
	} else {
		slog.Warn("ftp: no dedicated credentials, falling back to the admin account (FTP is cleartext; set ftp.username/ftp.password)")
	}
	return ftp.NewServer(addr, r.cfg.FTP.PassivePortRange, user, pass, r.store, r.db), nil
}

func (r *runtimeServices) newSNTP() (Service, error) {
	return sntp.NewServer(r.cfg.TimeSync.SNTP.Listen), nil
}

// SNTPRunning reports whether the hot SNTP slot currently has a bound socket
// (consumed by the time-sync status payload).
func (r *runtimeServices) SNTPRunning() bool {
	srv, ok := r.sntp.Current().(*sntp.Server)
	return ok && srv.Running()
}

func (r *runtimeServices) newDiscovery() (Service, error) {
	return discovery.NewUDPResponder(
		r.cfg.Server.DeviceID,
		r.cfg.Server.DeviceName,
		discovery.ParseAPIPort(r.cfg.Server.Listen),
		discovery.APISpeaksTLS(r.cfg.Server.Listen, r.cfg.Server.TLSListen),
		r.cfg.Server.Discovery.UDP.Port,
	), nil
}

func (r *runtimeServices) newMDNS() (Service, error) {
	return discovery.NewMDNSRegistrar(
		r.cfg.Server.DeviceID,
		r.cfg.Server.DeviceName,
		discovery.ParseAPIPort(r.cfg.Server.Listen),
		discovery.APISpeaksTLS(r.cfg.Server.Listen, r.cfg.Server.TLSListen),
	), nil
}

// Name implements Service.
func (r *runtimeServices) Name() string { return "runtime-services" }

// Start applies the boot configuration. Boot stays best-effort (a busy FTP
// port or an occupied pprof socket must never abort NVR startup); the settings
// hook calls Apply directly and does surface the error.
func (r *runtimeServices) Start(context.Context) error {
	if err := r.Apply(); err != nil {
		slog.Warn("runtime services partially started", "error", err)
	}
	return nil
}

// Stop tears every hot slot down (reverse order) and clears fingerprints.
func (r *runtimeServices) Stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var first error
	for i := len(r.slots) - 1; i >= 0; i-- {
		if err := r.slots[i].hot.Apply(false); err != nil && first == nil {
			first = err
		}
		r.slots[i].lastFP = ""
	}
	return first
}

// Apply reconciles the live configuration with the running slots: start what
// should run, stop what should not, restart what changed. Called at boot and by
// the settings PUT after the config has been persisted.
func (r *runtimeServices) Apply() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var first error
	for _, slot := range r.slots {
		if !slot.enabled(r.cfg) {
			if err := slot.hot.Apply(false); err != nil && first == nil {
				first = fmt.Errorf("stop %s: %w", slot.hot.Name(), err)
			}
			slot.lastFP = ""
			continue
		}
		fp := slot.fingerprint(r.cfg)
		var err error
		if slot.hot.Running() {
			if fp != slot.lastFP {
				err = slot.hot.Restart()
			}
		} else {
			err = slot.hot.Apply(true)
		}
		if err != nil {
			if first == nil {
				first = fmt.Errorf("apply %s: %w", slot.hot.Name(), err)
			}
			slot.lastFP = ""
			continue
		}
		slot.lastFP = fp
	}
	if r.credProbe != nil {
		r.credProbe.SetConfig(r.cfg.CredentialProbe)
	}
	return first
}

// pprofLoopback serves net/http/pprof on loopback only. It is a HotService so
// the diagnostics listener exists exactly when observability.enable_pprof is on
// (it used to bind 6060 unconditionally, colliding with a second NVR instance).
type pprofLoopback struct {
	mu  sync.Mutex
	srv *http.Server
	ln  net.Listener
}

func newPprofLoopback() *pprofLoopback { return &pprofLoopback{} }

func (p *pprofLoopback) Name() string { return "pprof-loopback" }

func (p *pprofLoopback) Start(context.Context) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:6060")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: http.DefaultServeMux, ReadHeaderTimeout: 5 * time.Second}
	p.mu.Lock()
	p.srv, p.ln = srv, ln
	p.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Warn("pprof loopback server stopped", "error", err)
		}
	}()
	return nil
}

func (p *pprofLoopback) Stop() error {
	p.mu.Lock()
	srv, ln := p.srv, p.ln
	p.srv, p.ln = nil, nil
	p.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
	return nil
}
