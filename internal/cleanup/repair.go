package cleanup

// This file holds the database self-repair strategies:
//   - staleRecordCleanup: recordings stuck in merge_status='pending' whose
//     file no longer exists (and never did — ghost rows) → deleted, once
//     older than ghostPendingGrace.
//   - repairZeroDurationRecordings: recordings with duration=0 are re-probed
//     with pure-Go mediaprobe and updated with the real duration.
//
// Both run once per RunOnce cycle.
//
// Extracted from cleanup.go (#227); ghost-row sweep generalized from the
// MJPEG-only 'failed' marking (2026-09-08 incident: the startup temp-cleanup
// scan deleted an in-flight segment temp; the recorder still inserted its DB
// row and the entry became a permanent 404 in the recordings list).

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mediaprobe"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// ghostPendingGrace is how long a pending row with a missing file survives
// before the sweep deletes it. The guard window tolerates temporarily
// unmounted storage (per-camera root override hiccup): files come back on
// remount and must not take their metadata with them.
const ghostPendingGrace = 24 * time.Hour

// staleRecordCleanup deletes ghost rows: merge_status='pending' recordings
// whose file does not exist on disk and are older than ghostPendingGrace.
// Such rows can never merge or play — they are permanent 404 entries and
// endless retry fuel for the merge pipeline.
func (cm *CleanupManager) staleRecordCleanup(ctx context.Context) {
	cutoff := time.Now().Add(-ghostPendingGrace)
	recordings, err := cm.db.ListStalePendingRecordings(ctx, cutoff, 500)
	if err != nil {
		logger.Warn("stale record cleanup: failed to list pending recordings", "error", err)
		return
	}
	var ghostIDs []string
	for i := range recordings {
		if !cm.recordingFileMissing(&recordings[i]) {
			continue
		}
		ghostIDs = append(ghostIDs, recordings[i].ID)
	}
	if len(ghostIDs) == 0 {
		return
	}
	if _, err := cm.db.DeleteRecordingsBatch(ctx, ghostIDs); err != nil {
		logger.Warn("stale record cleanup: failed to delete ghost rows", "error", err)
		return
	}
	logger.Info("deleted ghost pending recordings (file missing)", "count", len(ghostIDs))
}

// recordingFileMissing reports whether a recording's file is absent. Main
// recorders store absolute paths; tierrec sub-layer rows store paths
// relative to the storage root. Stat errors other than NotExist are treated
// as present (conservative — never delete metadata on a stat failure).
func (cm *CleanupManager) recordingFileMissing(rec *model.Recording) bool {
	path := rec.FilePath
	if path == "" {
		return true
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cm.store.RootDir(), path)
	}
	_, err := os.Stat(path)
	return err != nil && os.IsNotExist(err)
}

// repairZeroDurationRecordings fixes recordings with duration=0 by probing actual
// media files. Uses the pure-Go mediaprobe by default (no external binary);
// only (no external binary; returns 0 for non-MP4 or unreadable inputs).
func (cm *CleanupManager) repairZeroDurationRecordings(ctx context.Context) {
	recordings, err := cm.db.RepairZeroDurationRecordings(ctx)
	if err != nil {
		logger.Warn("zero-duration repair: failed to query recordings", "error", err)
		return
	}
	if len(recordings) == 0 {
		return
	}
	logger.Info("zero-duration repair: found recordings to repair", "count", len(recordings))
	var repaired int
	for _, rec := range recordings {
		if _, err := os.Stat(rec.FilePath); err != nil {
			continue
		}
		duration := cm.probeDuration(rec.FilePath)
		// < 1ms in seconds — skip sub-ms values that truncate to zero
		// when converted to time.Duration (anti-pattern: avoid duration <= 0)
		if duration < 0.001 {
			continue
		}
		// Calculate corrected ended_at = started_at + probed duration
		endedAt := rec.StartedAt.Add(time.Duration(duration * float64(time.Second)))
		if err := cm.db.UpdateRecordingDuration(ctx, rec.ID, duration, endedAt); err != nil {
			logger.Warn("zero-duration repair: failed to update recording",
				"id", rec.ID, "error", err)
			continue
		}
		logger.Info("zero-duration repair: fixed recording",
			"id", rec.ID, "camera_id", rec.CameraID, "duration", duration)
		repaired++
	}
	if repaired > 0 {
		logger.Info("zero-duration repair: completed", "repaired", repaired, "total", len(recordings))
	}
}

// probeDuration returns the duration (in seconds) of a media file using the
// pure-Go mediaprobe (reads MP4 box metadata only — no external process).
// Returns 0 on any error (non-MP4, corrupt metadata, missing file) — best
// effort, never fatal.
func (cm *CleanupManager) probeDuration(filePath string) float64 {
	if d, err := mediaprobe.ProbeDuration(filePath); err == nil && d > 0 {
		return d
	}
	return 0
}
