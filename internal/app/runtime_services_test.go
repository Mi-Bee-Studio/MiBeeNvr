package app

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

type fakeHot struct {
	started atomic.Int32
	stopped atomic.Int32
}

func (f *fakeHot) Name() string { return "fake" }
func (f *fakeHot) Start(ctx context.Context) error {
	f.started.Add(1)
	<-ctx.Done()
	return nil
}
func (f *fakeHot) Stop() error {
	f.stopped.Add(1)
	return nil
}

func TestHotServiceStartStopRestart(t *testing.T) {
	var f *fakeHot
	h := NewHotService("fake", func() (Service, error) {
		f = &fakeHot{}
		return f, nil
	})
	require.False(t, h.Running())

	require.NoError(t, h.Apply(true))
	require.Eventually(t, func() bool { return f != nil && f.started.Load() == 1 },
		time.Second, 5*time.Millisecond)
	require.True(t, h.Running())

	require.NoError(t, h.Apply(true)) // idempotent
	require.Equal(t, int32(1), f.started.Load())

	old := f
	require.NoError(t, h.Restart())
	require.Equal(t, int32(1), old.stopped.Load(), "restart must stop the old instance")
	require.Eventually(t, func() bool { return f != old && f.started.Load() == 1 },
		time.Second, 5*time.Millisecond)

	require.NoError(t, h.Apply(false))
	require.False(t, h.Running())
	require.Equal(t, int32(1), f.stopped.Load(), "the new instance must be stopped")
	require.NoError(t, h.Apply(false)) // idempotent
}

func TestRuntimeServicesReconcile(t *testing.T) {
	cfg := &config.Config{}
	made := 0
	r := &runtimeServices{cfg: cfg}
	r.slots = []*runtimeSlot{{
		hot: NewHotService("fake", func() (Service, error) {
			made++
			return &fakeHot{}, nil
		}),
		enabled:     func(c *config.Config) bool { return c.FTP.Enabled != nil && *c.FTP.Enabled },
		fingerprint: func(c *config.Config) string { return fmt.Sprint(c.FTP.Port) },
	}}

	require.NoError(t, r.Apply()) // disabled: nothing started
	require.Equal(t, 0, made)

	on := true
	cfg.FTP.Enabled = &on
	cfg.FTP.Port = 1
	require.NoError(t, r.Apply())
	require.Equal(t, 1, made)

	require.NoError(t, r.Apply()) // unchanged fingerprint: no restart
	require.Equal(t, 1, made)

	cfg.FTP.Port = 2 // changed input: restart
	require.NoError(t, r.Apply())
	require.Equal(t, 2, made)

	off := false
	cfg.FTP.Enabled = &off
	require.NoError(t, r.Apply())
	require.Equal(t, 2, made)
}
