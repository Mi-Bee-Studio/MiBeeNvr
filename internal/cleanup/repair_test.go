package cleanup

// Tests for the DB self-repair strategies (repair.go): zero-duration repair
// via the pure-Go mediaprobe, and stale MJPEG record marking. No external
// ffprobe binary is ever spawned.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/muxer"
	"github.com/stretchr/testify/require"
)

// writeGarbageMedia writes a non-MP4 file so mediaprobe cannot read it.
func writeGarbageMedia(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("definitely-not-an-mp4"), 0o644))
}

// buildRepairMP4 writes a tiny valid H.264 MP4 using the internal muxer.
func buildRepairMP4(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	sps := []byte{0x67, 0x42, 0x00, 0x0a, 0xe2, 0x40, 0x40, 0x04, 0x00, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0xc8, 0x40}
	pps := []byte{0x68, 0xce, 0x38, 0x80}
	m := muxer.NewMP4Muxer(path)
	trackID, err := m.AddH264Track(sps, pps)
	require.NoError(t, err)
	for i := range 30 {
		nalu := []byte{0x41, 0x10, 0x00, byte(i)}
		require.NoError(t, m.WriteSample(trackID, nalu, time.Duration(i)*33*time.Millisecond, 33*time.Millisecond))
	}
	require.NoError(t, m.Close())
}

// TestProbeDuration_PureGoOnly proves the cleanup probe never spawns an
// external ffprobe even when one is present on PATH, and returns 0 for
// non-MP4 input.
func TestProbeDuration_PureGoOnly(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)

	file := filepath.Join(env.dir, "garbage.mp4")
	writeGarbageMedia(t, file)

	fakeBin := t.TempDir()
	marker := filepath.Join(fakeBin, "ffprobe-called")
	fakeFFprobe := filepath.Join(fakeBin, "ffprobe")
	require.NoError(t, os.WriteFile(fakeFFprobe,
		[]byte("#!/bin/sh\ntouch "+marker+"\necho 32.4\n"), 0o755))
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfg := defaultCleanupConfig()
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)

	require.Equal(t, 0.0, cm.probeDuration(file),
		"non-MP4 input must yield 0 without any fallback probe")
	_, err = os.Stat(marker)
	require.ErrorIs(t, err, os.ErrNotExist, "ffprobe must never be executed")
	if _, lookErr := exec.LookPath("ffprobe"); lookErr != nil {
		t.Fatalf("test setup: fake ffprobe not discoverable: %v", lookErr)
	}
}

func TestProbeDuration_ValidMP4(t *testing.T) {
	env := newTestEnv(t)
	defer env.close(t)

	file := filepath.Join(env.dir, "valid.mp4")
	buildRepairMP4(t, file)

	cfg := defaultCleanupConfig()
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)

	d := cm.probeDuration(file)
	require.InDelta(t, 0.99, d, 0.1, "30 samples × 33ms read from the MP4 moov")
}

// insertZeroDurationRecording inserts a duration=0 recording matching the
// repair candidates query (file_size>1MB, non-MJPEG, ended_at set, pending).
func insertZeroDurationRecording(t *testing.T, env *testEnv, id, filePath string, fileExists bool) {
	t.Helper()
	ctx := context.Background()
	_, err := env.db.DB().ExecContext(ctx,
		`INSERT INTO recordings(id, camera_id, file_path, format, started_at, ended_at, duration, file_size, frame_count, merge_status)
		 VALUES(?,?,?,?,?,?,0,?,?,?);`,
		id, "cam1", filePath, model.FormatH264,
		time.Now().UTC().Add(-time.Hour), time.Now().UTC(),
		2*1024*1024, 0, model.MergeStatusPending)
	require.NoError(t, err)
	if fileExists {
		writeGarbageMedia(t, filePath)
	}
}

func TestRepairZeroDuration_RepairsViaPureGo(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	file := filepath.Join(env.dir, "repair.mp4")
	buildRepairMP4(t, file)
	insertZeroDurationRecording(t, env, "repair-me", file, false)

	cfg := defaultCleanupConfig()
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)

	cm.repairZeroDurationRecordings(ctx)

	rec, err := env.db.GetRecording(ctx, "repair-me")
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.InDelta(t, 0.99, rec.Duration, 0.1, "duration should be updated from mediaprobe")
	expectedEnd := rec.StartedAt.Add(time.Duration(rec.Duration * float64(time.Second)))
	require.WithinDuration(t, expectedEnd, rec.EndedAt, 2*time.Second,
		"ended_at should be recomputed as started_at + probed duration")
}

func TestRepairZeroDuration_LeavesUnprobeableFile(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	file := filepath.Join(env.dir, "garbage.mp4")
	writeGarbageMedia(t, file)
	insertZeroDurationRecording(t, env, "garbage-me", file, false)

	cfg := defaultCleanupConfig()
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)

	cm.repairZeroDurationRecordings(ctx)

	rec, err := env.db.GetRecording(ctx, "garbage-me")
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.Equal(t, 0.0, rec.Duration, "unprobeable file must be left untouched")
}

func TestRepairZeroDuration_SkipsMissingFile(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	insertZeroDurationRecording(t, env, "gone", filepath.Join(env.dir, "missing.mp4"), false)

	cfg := defaultCleanupConfig()
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)

	cm.repairZeroDurationRecordings(ctx)

	rec, err := env.db.GetRecording(ctx, "gone")
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.Equal(t, 0.0, rec.Duration, "recording with missing file must be left untouched")
}

// insertPendingMJPEG inserts an mjpeg-format pending recording; onDisk
// controls whether the backing file exists.
func insertPendingMJPEG(t *testing.T, env *testEnv, id string, onDisk bool) string {
	t.Helper()
	ctx := context.Background()
	fullPath := filepath.Join(env.store.RootDir(), "cam1", id+".mjpeg")
	_, err := env.db.DB().ExecContext(ctx,
		`INSERT INTO recordings(id, camera_id, file_path, format, started_at, ended_at, duration, file_size, frame_count, merge_status)
		 VALUES(?,?,?,?,?,?,?,?,?,?);`,
		id, "cam1", fullPath, model.FormatMJPEG,
		time.Now().UTC().Add(-time.Hour), time.Now().UTC(),
		60, 1024, 0, model.MergeStatusPending)
	require.NoError(t, err)
	if onDisk {
		require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o755))
		require.NoError(t, os.WriteFile(fullPath, []byte("mjpeg-data"), 0o644))
	}
	return fullPath
}

func TestStaleRecordCleanup_DeletesMissingMJPEGRows(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	defer env.close(t)

	insertPendingMJPEG(t, env, "stale-mjpeg", false) // file gone → ghost
	insertPendingMJPEG(t, env, "live-mjpeg", true)   // file present → untouched

	// The sweep only fires past the grace window — backdate both rows via
	// SQL (never rely on the test running fast).
	old := time.Now().UTC().Add(-48 * time.Hour).Format("2006-01-02 15:04:05.999999999")
	_, err := env.db.DB().ExecContext(ctx,
		`UPDATE recordings SET started_at=? WHERE id IN ('stale-mjpeg','live-mjpeg');`, old)
	require.NoError(t, err)

	cfg := defaultCleanupConfig()
	cm, err := NewCleanupManager(env.db, env.store, cfg)
	require.NoError(t, err)

	cm.staleRecordCleanup(ctx)

	stale, err := env.db.GetRecording(ctx, "stale-mjpeg")
	require.NoError(t, err)
	require.Nil(t, stale, "stale MJPEG record (file missing, past grace) should be deleted")

	live, err := env.db.GetRecording(ctx, "live-mjpeg")
	require.NoError(t, err)
	require.NotNil(t, live)
	require.Equal(t, model.MergeStatusPending, live.MergeStatus, "record with file on disk must stay pending")
}
