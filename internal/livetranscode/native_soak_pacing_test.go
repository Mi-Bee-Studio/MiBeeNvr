package livetranscode

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSoakNextDue_NoCatchUpBurst(t *testing.T) {
	base := time.Unix(1000, 0)
	interval := 33 * time.Millisecond

	// On time or within one interval: keep the fixed cadence.
	due, realigned := soakNextDue(base, base, interval)
	require.Equal(t, base, due)
	require.False(t, realigned)

	due, realigned = soakNextDue(base, base.Add(interval), interval)
	require.Equal(t, base, due, "<= one interval late keeps the slot")
	require.False(t, realigned)

	// More than one interval late: skip missed slots and wait one interval
	// instead of writing a catch-up burst into the bounded input queue.
	now := base.Add(10 * interval)
	due, realigned = soakNextDue(base, now, interval)
	require.Equal(t, now.Add(interval), due)
	require.True(t, realigned)
}
