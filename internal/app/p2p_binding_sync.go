package app

import (
	"context"
	"log/slog"
	"time"
)

// p2pBindingSyncService keeps the NVR's authoritative binding mirror fresh
// even when no browser is open: >=1 binding keeps the signaling long
// connection alive, 0 bindings closes it. Uses the cached short-lived device
// token, so periodic polls do not consume re-enroll quota.
type p2pBindingSyncService struct {
	handler interface{ RefreshBindingState(context.Context) error }
}

func (s *p2pBindingSyncService) Name() string { return "p2p-binding-sync" }

func (s *p2pBindingSyncService) Start(ctx context.Context) error {
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			if err := s.handler.RefreshBindingState(ctx); err != nil {
				slog.Debug("p2p binding sync deferred", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func (s *p2pBindingSyncService) Stop() error { return nil }
