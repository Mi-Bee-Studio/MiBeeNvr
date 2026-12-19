package cleanup

// This file holds the disk-threshold cleanup strategy: when disk usage
// exceeds the configured percentage, delete the oldest recordings in batches
// until usage drops back below the threshold. Runs once per RunOnce cycle.
//
// Extracted from cleanup.go (#227).

import (
	"context"
)

// diskThresholdCleanup deletes oldest recordings in batches when disk usage exceeds threshold.
func (cm *CleanupManager) diskThresholdCleanup(ctx context.Context) error {
	getUsage := cm.store.GetDiskUsage
	if cm.diskUsageFn != nil {
		getUsage = cm.diskUsageFn
	}
	total, used, err := getUsage()
	if err != nil {
		return err
	}

	if total == 0 {
		return nil
	}

	usagePercent := int(float64(used) / float64(total) * 100)
	if usagePercent <= cm.diskThreshold {
		return nil
	}

	logger.Info("disk usage exceeds threshold, starting cleanup", "usage_percent", usagePercent, "threshold_percent", cm.diskThreshold)

	// Fetch recordings in batches of 50 until usage drops below threshold.
	// Uses BatchDeleteRecordingsWithFiles instead of row-by-row deleteRecording.
	// With motion-aware ordering (issue #435) the eviction prefers boring
	// segments: static first, unanalyzed neutral, active last — age still
	// breaks ties, so within one score band behavior matches the legacy path.
	fetch := cm.db.ListOldestRecordings
	if cm.motionAwareDisk {
		fetch = cm.db.ListOldestRecordingsMotionAware
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		batch, err := fetch(ctx, 50)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}

		deleted, err := cm.BatchDeleteRecordingsWithFiles(ctx, batch, "disk_threshold")
		if err != nil {
			logger.Warn("disk threshold batch delete failed", "error", err)
			return err
		}
		if len(deleted) == 0 {
			// The whole batch was protected (e.g. ai_status=processing rows
			// left over from a stalled consumer); retrying the same query
			// would spin forever without freeing anything. The candidate
			// queries already exclude processing rows, so this is a last
			// guard for any other non-deletable state.
			logger.Warn("disk threshold cleanup made no progress; stopping this cycle",
				"batch_size", len(batch), "usage_percent", usagePercent, "threshold_percent", cm.diskThreshold)
			break
		}

		for range deleted {
			logger.Info("deleted recording (disk-threshold)")
			if cm.metrics != nil {
				cm.metrics.CleanupDeleted.WithLabelValues("disk_threshold").Add(1)
			}
		}

		// Recheck disk usage
		_, used, err = getUsage()
		if err != nil {
			return err
		}
		usagePercent = int(float64(used) / float64(total) * 100)
		if usagePercent <= cm.diskThreshold {
			break
		}
	}

	return nil
}
