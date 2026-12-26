package camerasapi

import (
	"context"
	"sync"
	"time"
)

// XiaomiMotorHold turns the UI's "press and hold" PTZ gesture into repeated
// single-step MISS motor commands. Modern Xiaomi cameras move one discrete step
// per 0x112 {"operation":N} command, so holding a direction requires repeating
// it until release (/ptz/stop) or a safety timeout.
type XiaomiMotorHold struct {
	mu      sync.Mutex
	cancels map[string]*xiaomiHoldEntry

	intervalFn func(speed int) time.Duration
	maxHold    time.Duration
}

type xiaomiHoldEntry struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func NewXiaomiMotorHold() *XiaomiMotorHold {
	return &XiaomiMotorHold{
		cancels:    make(map[string]*xiaomiHoldEntry),
		intervalFn: defaultXiaomiStepInterval,
		maxHold:    10 * time.Second,
	}
}

// SetStepInterval overrides the step cadence (tests).
func (h *XiaomiMotorHold) SetStepInterval(fn func(speed int) time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if fn != nil {
		h.intervalFn = fn
	}
}

// SetMaxHold overrides the safety timeout (tests).
func (h *XiaomiMotorHold) SetMaxHold(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d > 0 {
		h.maxHold = d
	}
}

// defaultXiaomiStepInterval maps UI speed (1..100, default 5) onto a
// 200..600ms cadence. Community hardware tests found ~1.4s command-to-motion
// dead time and no reliable ACK, so faster than 200ms risks command pileup.
func defaultXiaomiStepInterval(speed int) time.Duration {
	d := 400*time.Millisecond - time.Duration(speed-5)*2*time.Millisecond
	if d < 200*time.Millisecond {
		return 200 * time.Millisecond
	}
	if d > 600*time.Millisecond {
		return 600 * time.Millisecond
	}
	return d
}

func (h *XiaomiMotorHold) cancel(cameraID string) {
	h.mu.Lock()
	entry := h.cancels[cameraID]
	delete(h.cancels, cameraID)
	h.mu.Unlock()
	if entry != nil {
		entry.cancel()
		select {
		case <-entry.done:
		case <-time.After(2 * time.Second):
		}
	}
}

// Start sends the first step synchronously (so errors reach the caller), then
// repeats until Stop, another Start on the same camera, or maxHold.
func (h *XiaomiMotorHold) Start(cameraID, direction string, speed int, motor func(string, int) error) error {
	// Stop any previous hold before issuing a new command.
	h.cancel(cameraID)
	if err := motor(direction, speed); err != nil {
		return err
	}
	if direction == "stop" {
		return nil
	}

	h.mu.Lock()
	if h.cancels == nil {
		h.cancels = make(map[string]*xiaomiHoldEntry)
	}
	interval := h.intervalFn(speed)
	maxHold := h.maxHold
	ctx, cancel := context.WithTimeout(context.Background(), maxHold)
	entry := &xiaomiHoldEntry{cancel: cancel, done: make(chan struct{})}
	h.cancels[cameraID] = entry
	h.mu.Unlock()

	go func() {
		defer close(entry.done)
		defer func() {
			cancel()
			h.mu.Lock()
			if h.cancels[cameraID] == entry {
				delete(h.cancels, cameraID)
			}
			h.mu.Unlock()
		}()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = motor("stop", 0)
				return
			case <-ticker.C:
				if err := motor(direction, speed); err != nil {
					return
				}
			}
		}
	}()
	return nil
}

// Stop cancels the active hold and sends a final stop command.
func (h *XiaomiMotorHold) Stop(cameraID string, motor func(string, int) error) {
	h.cancel(cameraID)
	if motor != nil {
		_ = motor("stop", 0)
	}
}
