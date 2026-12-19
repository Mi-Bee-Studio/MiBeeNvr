package storage

import (
	"context"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// TestDiskGuardBlocksSegmentCreation pins the write-side disk-pressure guard:
// once the filesystem usage crosses the configured limit, CreateSegment
// refuses new segments instead of letting recordings fill the volume to 100%.
func TestDiskGuardBlocksSegmentCreation(t *testing.T) {
	m, err := NewManager(t.TempDir())
	require.NoError(t, err)

	usagePct := 80
	m.diskGuardUsageFn = func(string) (int64, int64, error) {
		total := int64(100 << 30)
		return total, total - int64(usagePct)<<30, nil
	}
	m.SetDiskLimitPercent(90)

	// Below the limit: segment creation succeeds.
	_, _, err = m.CreateSegment("cam-1", "h264")
	require.NoError(t, err)

	// Cross the limit: new segments are refused with StorageFullError.
	usagePct = 95
	time.Sleep(diskGuardCheckInterval + 10*time.Millisecond)
	_, _, err = m.CreateSegment("cam-1", "h264")
	require.Error(t, err)
	var full *model.StorageFullError
	require.ErrorAs(t, err, &full)

	// Recorders observe the same state via StorageFailed (they keep the
	// stream live and skip disk writes through handleStorageFailure).
	require.True(t, m.StorageFailed("cam-1"))

	// Hysteresis: dropping only just below the limit keeps writes blocked;
	// dropping a few points below reopens the path.
	usagePct = 89
	time.Sleep(diskGuardCheckInterval + 10*time.Millisecond)
	require.True(t, m.StorageFailed("cam-1"), "must stay blocked inside the hysteresis band")
	usagePct = 85
	time.Sleep(diskGuardCheckInterval + 10*time.Millisecond)
	require.False(t, m.StorageFailed("cam-1"), "reopened once usage is a band below the limit")
}

// TestDiskGuardFiresHookOnCrossing pins the cleanup nudge: crossing the limit
// fires the registered hook exactly once per crossing, so the sweeper runs
// immediately instead of waiting for its next hourly tick.
func TestDiskGuardFiresHookOnCrossing(t *testing.T) {
	m, err := NewManager(t.TempDir())
	require.NoError(t, err)

	usagePct := 80
	m.diskGuardUsageFn = func(string) (int64, int64, error) {
		total := int64(100 << 30)
		return total, total - int64(usagePct)<<30, nil
	}
	m.SetDiskLimitPercent(90)
	var calls int
	m.SetDiskGuardHook(func() { calls++ })

	require.False(t, m.StorageFailed("cam-1")) // below
	usagePct = 95
	time.Sleep(diskGuardCheckInterval + 10*time.Millisecond)
	require.True(t, m.StorageFailed("cam-1")) // crossing
	require.True(t, m.StorageFailed("cam-1")) // still pressed
	require.Equal(t, 1, calls, "hook fires exactly once per crossing")
}

// TestDiskGuardDisabledByDefault: zero limit disables the guard (legacy behavior).
func TestDiskGuardDisabledByDefault(t *testing.T) {
	m, err := NewManager(t.TempDir())
	require.NoError(t, err)
	m.diskGuardUsageFn = func(string) (int64, int64, error) { return 100 << 30, 1 << 30, nil }

	require.Equal(t, 0, m.DiskLimitPercent())
	_, _, err = m.CreateSegment("cam-1", "h264")
	require.NoError(t, err)
}

// TestUpdateRecordingAIStatusStampsProcessingLease pins the lease stamp: a
// processing claim records when it started; a terminal status clears it.
func TestUpdateRecordingAIStatusStampsProcessingLease(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.InsertRecording(ctx, &model.Recording{
		ID: "lease-1", CameraID: "cam-1", FilePath: "/x/lease.mp4", Format: model.FormatH264,
		StartedAt: time.Now(), EndedAt: time.Now().Add(time.Second), Duration: 1,
	}))

	require.NoError(t, db.UpdateRecordingAIStatus(ctx, "lease-1", "processing", ""))
	var stamp *string
	require.NoError(t, db.DB().QueryRowContext(ctx, `SELECT ai_processing_at FROM recordings WHERE id='lease-1'`).Scan(&stamp))
	require.NotNil(t, stamp, "processing must stamp the lease timestamp")

	require.NoError(t, db.UpdateRecordingAIStatus(ctx, "lease-1", "completed", ""))
	require.NoError(t, db.DB().QueryRowContext(ctx, `SELECT ai_processing_at FROM recordings WHERE id='lease-1'`).Scan(&stamp))
	require.Nil(t, stamp, "terminal status must clear the lease")
}
