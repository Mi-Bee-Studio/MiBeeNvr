package cleanup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// insertTimelapseMergeOutput inserts a completed timelapse_merges row with a
// window ending at windowEnd and creates its output file under the real
// periodic-merge layout (<root>/periodic-merge/<camera>/). Returns the row ID
// and the absolute output path.
func insertTimelapseMergeOutput(t *testing.T, env *testEnv, cameraID string, windowEnd time.Time) (int64, string) {
	t.Helper()
	ctx := context.Background()
	windowStart := windowEnd.Add(-24 * time.Hour)
	outPath := filepath.Join(env.store.RootDir(), "periodic-merge", cameraID,
		"periodic_"+windowStart.Format("2006-01-02_150405")+".mp4")
	require.NoError(t, os.MkdirAll(filepath.Dir(outPath), 0o755))
	require.NoError(t, os.WriteFile(outPath, []byte("periodic-merge-output"), 0o644))

	row := &model.TimelapseMerge{
		CameraID:         cameraID,
		WindowStart:      windowStart,
		WindowEnd:        windowEnd,
		DurationLabel:    "natural-day",
		OutputPath:       outPath,
		FileSize:         int64(len("periodic-merge-output")),
		FrameCount:       10,
		Codec:            model.TimelapseMergeCodecH265,
		FPS:              30,
		Status:           model.TimelapseMergeStatusCompleted,
		SourceSegmentIDs: "[]",
		CreatedAt:        windowEnd,
		CompletedAt:      windowEnd,
	}
	id, err := env.db.InsertTimelapseMerge(ctx, row)
	require.NoError(t, err)
	return id, outPath
}

// TestTimelapseMergeCleanup_ExpiredDeleted verifies hourly cleanup deletes
// expired periodic-merge outputs (DB row + output file) while keeping recent
// ones; a missing output file must not block removing the stale row.
func TestTimelapseMergeCleanup_ExpiredDeleted(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	now := time.Now().UTC()
	expiredID, expiredPath := insertTimelapseMergeOutput(t, env, "cam1", now.Add(-31*24*time.Hour))
	recentID, recentPath := insertTimelapseMergeOutput(t, env, "cam1", now.Add(-24*time.Hour))

	// Expired row whose output file is already gone must still be removed.
	missingPath := filepath.Join(env.store.RootDir(), "periodic-merge", "cam1", "periodic_missing.mp4")
	missingID, err := env.db.InsertTimelapseMerge(ctx, &model.TimelapseMerge{
		CameraID:         "cam1",
		WindowStart:      now.Add(-33 * 24 * time.Hour),
		WindowEnd:        now.Add(-32 * 24 * time.Hour),
		DurationLabel:    "natural-day",
		OutputPath:       missingPath,
		Status:           model.TimelapseMergeStatusCompleted,
		SourceSegmentIDs: "[]",
	})
	require.NoError(t, err)

	cfg := defaultCleanupConfig()
	cfg.RetentionDays = 30
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)
	// Hermetic disk usage: keep disk-threshold cleanup out of the picture.
	cm.diskUsageFn = func() (int64, int64, error) { return 100 << 30, 10 << 30, nil }

	require.NoError(t, cm.RunOnce(ctx))

	got, err := env.db.GetTimelapseMerge(ctx, expiredID)
	require.Error(t, err, "expired timelapse merge row should be deleted")
	require.Nil(t, got)
	_, err = os.Stat(expiredPath)
	require.True(t, os.IsNotExist(err), "expired periodic-merge output file should be deleted")

	got, err = env.db.GetTimelapseMerge(ctx, missingID)
	require.Error(t, err, "expired row with missing file should still be deleted")
	require.Nil(t, got)

	got, err = env.db.GetTimelapseMerge(ctx, recentID)
	require.NoError(t, err)
	require.NotNil(t, got, "recent timelapse merge must survive retention")
	_, err = os.Stat(recentPath)
	require.NoError(t, err, "recent periodic-merge output file must survive retention")
}

// TestTimelapseMergeCleanup_RefusesOutsideRoot verifies output paths outside
// the storage root are never unlinked (and their row stays for manual review).
func TestTimelapseMergeCleanup_RefusesOutsideRoot(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	outsideDir := t.TempDir()
	outsidePath := filepath.Join(outsideDir, "precious.mp4")
	require.NoError(t, os.WriteFile(outsidePath, []byte("keep-me"), 0o644))

	now := time.Now().UTC()
	id, err := env.db.InsertTimelapseMerge(ctx, &model.TimelapseMerge{
		CameraID:         "cam1",
		WindowStart:      now.Add(-32 * 24 * time.Hour),
		WindowEnd:        now.Add(-31 * 24 * time.Hour),
		DurationLabel:    "natural-day",
		OutputPath:       outsidePath,
		Status:           model.TimelapseMergeStatusCompleted,
		SourceSegmentIDs: "[]",
	})
	require.NoError(t, err)

	cfg := defaultCleanupConfig()
	cfg.RetentionDays = 30
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)
	cm.diskUsageFn = func() (int64, int64, error) { return 100 << 30, 10 << 30, nil }

	require.NoError(t, cm.RunOnce(ctx))

	_, statErr := os.Stat(outsidePath)
	require.NoError(t, statErr, "file outside the storage root must not be deleted")
	got, err := env.db.GetTimelapseMerge(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, got, "row with refused path stays for manual review")
}

// TestTimelapseMergeCleanup_UsesConfiguredRetention verifies the cleanup
// cutoff follows cleanup.retention_days (not a hard-coded window).
func TestTimelapseMergeCleanup_UsesConfiguredRetention(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	now := time.Now().UTC()
	expiredID, expiredPath := insertTimelapseMergeOutput(t, env, "cam1", now.Add(-10*24*time.Hour))
	recentID, recentPath := insertTimelapseMergeOutput(t, env, "cam1", now.Add(-3*24*time.Hour))

	cfg := defaultCleanupConfig()
	cfg.RetentionDays = 7
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)
	cm.diskUsageFn = func() (int64, int64, error) { return 100 << 30, 10 << 30, nil }

	require.NoError(t, cm.RunOnce(ctx))

	got, err := env.db.GetTimelapseMerge(ctx, expiredID)
	require.Error(t, err)
	require.Nil(t, got)
	_, err = os.Stat(expiredPath)
	require.True(t, os.IsNotExist(err))

	got, err = env.db.GetTimelapseMerge(ctx, recentID)
	require.NoError(t, err)
	require.NotNil(t, got)
	_, err = os.Stat(recentPath)
	require.NoError(t, err)
}
