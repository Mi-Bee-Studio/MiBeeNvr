package camerasapi

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type recordingMotor struct {
	mu    sync.Mutex
	calls []string
}

func (m *recordingMotor) fn(direction string, _ int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, direction)
	return nil
}

func (m *recordingMotor) snapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.calls...)
}

func TestXiaomiMotorHoldRepeatsUntilStop(t *testing.T) {
	t.Helper()
	h := NewXiaomiMotorHold()
	h.SetStepInterval(func(int) time.Duration { return 10 * time.Millisecond })
	m := &recordingMotor{}

	require.NoError(t, h.Start("cam-1", "left", 5, m.fn))
	require.Eventually(t, func() bool {
		count := 0
		for _, d := range m.snapshot() {
			if d == "left" {
				count++
			}
		}
		return count >= 3
	}, time.Second, 5*time.Millisecond)

	h.Stop("cam-1", m.fn)
	calls := m.snapshot()
	require.Equal(t, "stop", calls[len(calls)-1], "stop must be sent on release")
	leftAtStop := 0
	for _, d := range calls {
		if d == "left" {
			leftAtStop++
		}
	}
	time.Sleep(60 * time.Millisecond)
	leftAfter := 0
	for _, d := range m.snapshot() {
		if d == "left" {
			leftAfter++
		}
	}
	require.Equal(t, leftAtStop, leftAfter, "no steps after Stop")
}

func TestXiaomiMotorHoldAutoStopAtMaxDuration(t *testing.T) {
	t.Helper()
	h := NewXiaomiMotorHold()
	h.SetStepInterval(func(int) time.Duration { return 10 * time.Millisecond })
	h.SetMaxHold(40 * time.Millisecond)
	m := &recordingMotor{}

	require.NoError(t, h.Start("cam-2", "up", 5, m.fn))
	require.Eventually(t, func() bool {
		for _, d := range m.snapshot() {
			if d == "stop" {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond)
	time.Sleep(25 * time.Millisecond)
	count := 0
	for _, d := range m.snapshot() {
		if d == "up" {
			count++
		}
	}
	require.LessOrEqual(t, count, 12, "runaway hold must be bounded")
}

func TestXiaomiMotorHoldCancelsPreviousDirection(t *testing.T) {
	t.Helper()
	h := NewXiaomiMotorHold()
	h.SetStepInterval(func(int) time.Duration { return 10 * time.Millisecond })
	m := &recordingMotor{}

	require.NoError(t, h.Start("cam-3", "left", 5, m.fn))
	require.NoError(t, h.Start("cam-3", "right", 5, m.fn))
	time.Sleep(60 * time.Millisecond)
	h.Stop("cam-3", m.fn)

	calls := m.snapshot()
	require.Contains(t, calls, "stop", "previous direction must be stopped before new hold")
	var lastMove string
	for _, d := range calls {
		if d == "left" || d == "right" {
			lastMove = d
		}
	}
	require.Equal(t, "right", lastMove)
}
