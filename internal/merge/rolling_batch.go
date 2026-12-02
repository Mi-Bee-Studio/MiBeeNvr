package merge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// Uses the per-batch lock release pattern to avoid blocking live events.
func (r *RollingMergeCoordinator) backfillMP4(ctx context.Context, cameraID string, recs []*model.Recording) (int, error) {
	const backfillBatchSize = 20 // small batches to yield lock to real-time events
	batchPause := adaptiveBatchPause(len(recs), r.diskFreePercent())

	// #810 (review follow-up): the live dispatch defers segments with
	// pending transcode tasks — the backfill must inherit the same hold. A
	// deep transcode backlog drains in minutes-to-tens-of-minutes while this
	// sweep runs every ~10m, so folding here would still delete sources
	// before their tasks run. Queried ONCE, before any merge lock is taken;
	// per segment it costs one set lookup.
	pendingTranscode, holdOK := r.queryTranscodeHold(ctx, cameraID)
	if !holdOK {
		// Fail-closed (#810 fold-site follow-up): skip this camera's sweep —
		// folding blind races the transcode queue; the next sweep retries.
		return 0, nil
	}
	// Age rail (#810 TOCTOU follow-up): the sweep's hold query can run before
	// a just-completed segment's transcode task row lands (the transcode
	// subscriber probes media before inserting) and
	// ListPendingSegmentsForRolling has no minimum-age filter — young
	// segments on transcode-enabled cameras defer by age, same as the live
	// dispatch.
	var youngTranscode func(endedAt time.Time) bool
	if grace := r.resolveRollingConfig(cameraID).TranscodeGrace; grace > 0 &&
		r.cameraTranscodeEnabled != nil && r.cameraTranscodeEnabled(cameraID) {
		now := time.Now()
		youngTranscode = func(endedAt time.Time) bool { return now.Sub(endedAt) < grace }
	}
	// Fragment-hold rail (#852): the sweep must not fold fragments the live
	// loop is still holding for batching — young MP4 segments defer by the
	// hold window (same age-rail pattern as the transcode grace above). The
	// live hold timer always fires within the window, so deferring here can
	// at most delay a fold to the next sweep if that timer's dispatch was
	// lost (shutdown, dropped signal).
	var youngHold func(endedAt time.Time) bool
	if hold := r.resolveRollingConfig(cameraID).FragmentHold; hold > 0 {
		now := time.Now()
		youngHold = func(endedAt time.Time) bool { return now.Sub(endedAt) < hold }
	}

	// Group recordings by natural-hour window for batch merging.
	// Segments in different hours go into separate merge batches.
	type windowBatch struct {
		start time.Time
		recs  []*model.Recording
	}
	var windows []windowBatch
	for _, rec := range recs {
		windowStart := rec.StartedAt.UTC().Truncate(time.Hour)
		if len(windows) == 0 || !windows[len(windows)-1].start.Equal(windowStart) {
			windows = append(windows, windowBatch{start: windowStart})
		}
		windows[len(windows)-1].recs = append(windows[len(windows)-1].recs, rec)
	}

	merged := 0
	for _, win := range windows {
		if ctx.Err() != nil {
			break
		}

		// Process each window in sub-batches to limit lock hold time.
		for i := 0; i < len(win.recs); i += backfillBatchSize {
			if ctx.Err() != nil {
				break
			}
			endIdx := i + backfillBatchSize
			if endIdx > len(win.recs) {
				endIdx = len(win.recs)
			}
			batch := win.recs[i:endIdx]

			// Filter missing files, and segments whose transcode task is
			// still pending (#810) — they stay pending for a later sweep.
			var valid []*model.Recording
			for _, rec := range batch {
				if _, err := os.Stat(rec.FilePath); os.IsNotExist(err) {
					continue
				}
				if pendingTranscode[rec.FilePath] {
					continue
				}
				if youngTranscode != nil && !rec.EndedAt.IsZero() &&
					youngTranscode(rec.EndedAt) {
					continue
				}
				if youngHold != nil && !rec.EndedAt.IsZero() &&
					youngHold(rec.EndedAt) {
					continue
				}
				valid = append(valid, rec)
			}
			if len(valid) < 2 {
				// Not enough segments to merge in this batch. See the long
				// comment in backfillBatchFormat for why we do NOT mark these
				// merged unconditionally — doing so would eject recent segments
				// from the queue before their neighbors arrive.
				//
				// BUT: historical singletons (older than
				// singletonPurgeAge) are different. A segment that has sat
				// pending alone in its window for this long will essentially
				// never gain a neighbor — the camera has long since moved on
				// to other hours. Leaving them pending forever is what caused
				// the 8500-segment backlog observed in production: backfill
				// always queries the oldest pending first, these singletons
				// always fail the >=2 check, and the queue never drains. Mark
				// them merged so the next cycle progresses past them.
				if r.shouldPurgeSingleton(valid) {
					n := r.markSingletonsMerged(ctx, cameraID, valid)
					merged += n
				}
				continue
			}

			release, ok := r.acquireMergeLock(cameraID)
			if !ok {
				select {
				case <-time.After(batchPause):
				case <-ctx.Done():
				}
				continue
			}

			// Disk-space admission: abort this batch (leave segments pending) if
			// there isn't room for ~1.1× the source size. Prevents backfill from
			// filling the disk on RPi 3B.
			var estSize int64
			for _, rec := range valid {
				estSize += rec.FileSize
			}
			if !checkDiskSpaceForMerge(r.store, estSize) {
				release()
				rollingLogger.Warn("backfill MP4: disk full, deferring remaining segments",
					"camera_id", cameraID, "processed", merged, "remaining", len(recs)-merged)
				return merged, nil
			}

			n, err := r.mergeBatchMP4(ctx, cameraID, valid)
			release()
			if err != nil {
				rollingLogger.Warn("backfill MP4: batch merge failed",
					"camera_id", cameraID, "error", err)
			}
			// Backfill batches also bypass the in-memory bucket state (see
			// mergeSegments) — drop the retained set to avoid double coverage,
			// with finalize accounting (this path runs every sweep in
			// production and dominates eviction).
			r.dropBuckets(cameraID, "batch_reset")
			merged += n

			rollingLogger.Info("backfill MP4 progress",
				"camera_id", cameraID, "merged", merged, "total", len(recs),
				"percent", merged*100/len(recs))
			select {
			case <-time.After(batchPause):
			case <-ctx.Done():
			}
		}
	}
	return merged, nil //nolint:nilerr // partial-on-cancel is intentional: report finished merges, don't fail the backfill
}

// mergeBatchMP4 merges a batch of MP4 segments into output file(s).
// Uses ParseSegment + MergeMP4Segments (the same as the periodic MergeManager).
// The batch is first split into consecutive merge-compatible runs (codec +
// SPS/PPS/VPS + audio): a batch that straddles a parameter-set or audio toggle
// boundary must not merge across it — a codec/SPS change hard-fails the merge
// and an audio change trips the mixed-audio policy that silently drops the
// audio from the whole output.
// Returns the number of segments successfully merged.

// mergeBatchMP4 merges a batch of MP4 segments into output file(s).
// Uses ParseSegment + MergeMP4Segments (the same as the periodic MergeManager).
// The batch is first split into consecutive merge-compatible runs (codec +
// SPS/PPS/VPS + audio): a batch that straddles a parameter-set or audio toggle
// boundary must not merge across it — a codec/SPS change hard-fails the merge
// and an audio change trips the mixed-audio policy that silently drops the
// audio from the whole output.
// Returns the number of segments successfully merged.
func (r *RollingMergeCoordinator) mergeBatchMP4(ctx context.Context, cameraID string, recs []*model.Recording) (int, error) {
	// Fold-site re-check (#810 residual): the dispatch/backfill filters hold
	// pending-task segments, but their snapshots can go stale across the
	// merge-lock wait or a long sweep — drop held segments HERE, at the
	// deletion moment. Everything held stays untouched for the next sweep.
	if held, ok := r.queryTranscodeHold(ctx, cameraID); ok {
		free := make([]*model.Recording, 0, len(recs))
		for _, rec := range recs {
			if held[rec.FilePath] {
				rollingLogger.Info("batch fold re-check: segment still held by a pending/running transcode task",
					"camera_id", cameraID, "recording_id", rec.ID)
				continue
			}
			free = append(free, rec)
		}
		recs = free
	} else {
		// Fail-closed: hold unknowable on a transcode camera — fold nothing.
		return 0, nil
	}
	if len(recs) < 2 {
		return 0, nil
	}

	infos := make([]*SegmentInfo, 0, len(recs))
	parsedRecs := make([]*model.Recording, 0, len(recs))
	for _, rec := range recs {
		info, err := ParseSegment(rec.FilePath)
		if err != nil {
			rollingLogger.Warn("backfill MP4: parse failed, skipping",
				"camera_id", cameraID, "recording_id", rec.ID, "path", rec.FilePath, "error", err)
			continue
		}
		infos = append(infos, info)
		parsedRecs = append(parsedRecs, rec)
	}

	if len(infos) < 2 {
		// Not enough parseable segments — mark only the valid ones as merged.
		for _, rec := range parsedRecs {
			if err := storage.RetryOnBusy(ctx, func() error {
				return r.db.SetMergeStatus(ctx, []string{rec.ID}, model.MergeStatusMerged)
			}); err != nil {
				rollingLogger.Warn("backfill MP4: failed to mark singleton",
					"camera_id", cameraID, "recording_id", rec.ID, "error", err)
			}
		}
		return len(parsedRecs), nil
	}

	merged := 0
	runs := splitRunsByCompatKey(parsedRecs, infos)
	// transcode_merge (#1150 C②): coalesce every compat-key run into one —
	// mergeAudioRun routes the coalesced run through the ffmpeg unify, so a
	// quality-flipping camera's hour lands as a single file instead of
	// fragmenting per codec/parameter set.
	if len(runs) > 1 && r.transcodeMergeFor(cameraID) {
		runs = []segmentRun{{recs: parsedRecs, infos: infos}}
	}
	rollingLogger.Info("backfill MP4 runs formed",
		"camera_id", cameraID, "runs", len(runs),
		"segments", len(parsedRecs),
		"transcode_merge", r.transcodeMergeFor(cameraID))
	for _, run := range runs {
		if len(run.infos) < 2 {
			// Lone segment in its audio run — no merge partner within the run.
			// Mark it merged; the file stays as a standalone recording.
			if err := storage.RetryOnBusy(ctx, func() error {
				return r.db.SetMergeStatus(ctx, []string{run.recs[0].ID}, model.MergeStatusMerged)
			}); err != nil {
				rollingLogger.Warn("backfill MP4: failed to mark singleton run",
					"camera_id", cameraID, "recording_id", run.recs[0].ID, "error", err)
			}
			merged++
			continue
		}
		n, err := r.mergeAudioRun(ctx, cameraID, run.recs, run.infos)
		if err != nil {
			rollingLogger.Warn("backfill MP4: run merge failed",
				"camera_id", cameraID, "segments", len(run.recs), "error", err)
			continue
		}
		merged += n
	}
	return merged, nil
}

// segmentRun is a consecutive, merge-compatible slice of a parsed batch.

// segmentRun is a consecutive, merge-compatible slice of a parsed batch.
type segmentRun struct {
	recs   []*model.Recording
	infos  []*SegmentInfo
	keyStr string
}

// segmentCompatKey is the merge-compatibility key for a parsed segment:
// codec + parameter sets + audio state. Segments with different keys cannot
// be merged into one MP4 — a codec/SPS change mid-run made the old
// audio-only split hard-fail the WHOLE run inside MergeMP4Segments and
// permanently mark it incompatible (#488 follow-up).

// segmentCompatKey is the merge-compatibility key for a parsed segment:
// codec + parameter sets + audio state. Segments with different keys cannot
// be merged into one MP4 — a codec/SPS change mid-run made the old
// audio-only split hard-fail the WHOLE run inside MergeMP4Segments and
// permanently mark it incompatible (#488 follow-up).
func segmentCompatKey(info *SegmentInfo) string {
	h := sha256.New()
	h.Write([]byte(info.Codec))
	h.Write(info.SPS)
	h.Write(info.PPS)
	h.Write(info.VPS)
	return hex.EncodeToString(h.Sum(nil)) + "|" + segmentAudioKey(info)
}

// splitRunsByCompatKey splits a parsed batch into consecutive runs sharing the
// same segmentCompatKey (codec + SPS/PPS/VPS + audio). recs and infos are
// parallel slices (same length).

// splitRunsByCompatKey splits a parsed batch into consecutive runs sharing the
// same segmentCompatKey (codec + SPS/PPS/VPS + audio). recs and infos are
// parallel slices (same length).
func splitRunsByCompatKey(recs []*model.Recording, infos []*SegmentInfo) []segmentRun {
	var runs []segmentRun
	for i, info := range infos {
		key := segmentCompatKey(info)
		if len(runs) > 0 && runs[len(runs)-1].keyStr == key {
			last := &runs[len(runs)-1]
			last.recs = append(last.recs, recs[i])
			last.infos = append(last.infos, info)
			continue
		}
		runs = append(runs, segmentRun{
			recs:   []*model.Recording{recs[i]},
			infos:  []*SegmentInfo{info},
			keyStr: key,
		})
	}
	return runs
}

// transcodeMergeFor reports whether the camera opted into the transcode_merge
// fallback (#1150 C②): rolling-merge MIXED-KEY runs route through an ffmpeg
// concat + re-encode so mixed codec/parameter windows land in one file.
// Resolved like every merge setting: per-camera override over the global
// (ResolveMergeConfig).
func (r *RollingMergeCoordinator) transcodeMergeFor(cameraID string) bool {
	global := r.getGlobalCfg()
	perCamera := r.getCameraCfg(cameraID)
	return config.ResolveMergeConfig(global, perCamera).TranscodeMerge
}

// mergeAudioRun merges one audio-homogeneous run into a single output file and
// updates the DB atomically. Returns the number of source segments merged.
func (r *RollingMergeCoordinator) mergeAudioRun(ctx context.Context, cameraID string, recs []*model.Recording, infos []*SegmentInfo) (int, error) {
	// Chronological order, always (#698): the row anchors on recs[0].StartedAt
	// and recs[last].EndedAt, and the merged FILE plays in input order — an
	// unsorted run inverts the row range AND the playback order. mergeSegments
	// sorts before dispatch; this guards backfill and any future caller.
	if len(recs) == len(infos) && len(recs) > 1 {
		idx := make([]int, len(recs))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool { return recs[idx[a]].StartedAt.Before(recs[idx[b]].StartedAt) })
		if !sort.IntsAreSorted(idx) {
			sortedRecs := make([]*model.Recording, len(recs))
			sortedInfos := make([]*SegmentInfo, len(infos))
			for i, j := range idx {
				sortedRecs[i], sortedInfos[i] = recs[j], infos[j]
			}
			recs, infos = sortedRecs, sortedInfos
		}
	}

	// Vanished-source tolerance (production 2026-09-16, 3×/6h): the legacy
	// MergeManager pass and this engine race over the same pending pool — a
	// source deleted between ParseSegment (batch head) and the merge fails
	// the WHOLE run with ENOENT (20-segment batches), leaving the survivors
	// pending for a retry that hit the same collision. A vanished file means
	// another engine already folded it: drop it and merge the survivors.
	if len(recs) > 1 {
		liveRecs := make([]*model.Recording, 0, len(recs))
		liveInfos := make([]*SegmentInfo, 0, len(infos))
		for i, rec := range recs {
			if _, err := os.Stat(rec.FilePath); os.IsNotExist(err) {
				rollingLogger.Info("run merge: source vanished under us (folded by another merge engine), skipping",
					"camera_id", cameraID, "recording_id", rec.ID)
				continue
			}
			liveRecs = append(liveRecs, rec)
			liveInfos = append(liveInfos, infos[i])
		}
		if len(liveRecs) < 2 {
			return 0, nil
		}
		recs, infos = liveRecs, liveInfos
	}

	sourcePaths := make([]string, 0, len(recs))
	for _, rec := range recs {
		sourcePaths = append(sourcePaths, rec.FilePath)
	}

	tempPath, finalPath, err := r.store.CreateSegment(cameraID, string(recs[0].Format))
	if err != nil {
		return 0, fmt.Errorf("create output: %w", err)
	}

	// Merge. transcode_merge cameras (#1150 C②) route MIXED-KEY runs through
	// the ffmpeg concat + re-encode unify — a quality-flipping camera's
	// window lands in ONE file instead of fragmenting per compat key.
	// Homogeneous runs keep the Go merger (no pointless re-encode). Failure
	// marks the run incompatible (with reason, #1149) — retryable via
	// backfill once the environment (ffmpeg presence) is fixed.
	mixedRun := false
	for i := 1; i < len(infos); i++ {
		if segmentCompatKey(infos[i]) != segmentCompatKey(infos[0]) {
			mixedRun = true
			break
		}
	}
	var stats *MergeStats
	tm := r.transcodeMergeFor(cameraID)
	rollingLogger.Info("run merge decision", "camera_id", cameraID,
		"segments", len(infos), "mixed", mixedRun, "transcode_merge", tm)
	if mixedRun && tm {
		rollingLogger.Info("transcode unify engaged", "camera_id", cameraID, "segments", len(infos))
		stats, err = transcodeUnifyTo(ctx, infos, tempPath)
	} else {
		var s MergeStats
		s, err = MergeMP4Segments(ctx, infos, tempPath, r.resolveTimelapseCadence(cameraID), r.resolveTimelapseGap(cameraID))
		stats = &s
	}
	if err != nil {
		os.Remove(tempPath)
		// Mark these as incompatible so we don't retry forever — with the
		// reason recorded (#1149): an empty merge_error made these rows
		// undiagnosable and, via the backfill query skipping the status,
		// unretryable.
		ids := make([]string, len(recs))
		for i, rec := range recs {
			ids[i] = rec.ID
		}
		_ = storage.RetryOnBusy(ctx, func() error {
			return r.db.SetMergeIncompatible(ctx, ids, mergeErrorReason(err))
		})
		return 0, fmt.Errorf("merge: %w", err)
	}
	// Keyframe-less segments are not in the output: mark them incompatible and
	// exclude them from the DB replacement + source deletion below (#488).
	if len(stats.SkippedNoKeyframe) > 0 {
		skipIDs := make([]string, 0, len(stats.SkippedNoKeyframe))
		for _, idx := range stats.SkippedNoKeyframe {
			skipIDs = append(skipIDs, recs[idx].ID)
		}
		_ = storage.RetryOnBusy(ctx, func() error {
			return r.db.SetMergeIncompatible(ctx, skipIDs, "no keyframe sample")
		})
		rollingLogger.Warn("audio run merge skipped keyframe-less segments",
			"camera_id", cameraID, "skipped", len(skipIDs))
	}
	if len(stats.Included) != len(recs) {
		keepRecs := make([]*model.Recording, 0, len(stats.Included))
		keepInfos := make([]*SegmentInfo, 0, len(stats.Included))
		keepPaths := make([]string, 0, len(stats.Included))
		for _, idx := range stats.Included {
			keepRecs = append(keepRecs, recs[idx])
			keepInfos = append(keepInfos, infos[idx])
			keepPaths = append(keepPaths, recs[idx].FilePath)
		}
		recs, infos, sourcePaths = keepRecs, keepInfos, keepPaths
	}
	if len(recs) == 0 {
		os.Remove(tempPath)
		return 0, ErrNoKeyframe
	}

	fi, err := os.Stat(tempPath)
	if err != nil || fi.Size() == 0 {
		os.Remove(tempPath)
		return 0, fmt.Errorf("output empty")
	}

	if err := r.store.CloseSegmentMerged(tempPath, finalPath); err != nil {
		os.Remove(tempPath)
		return 0, fmt.Errorf("finalize: %w", err)
	}

	// Compute merged metadata.
	var totalDur time.Duration
	totalFrames := 0
	for _, info := range infos {
		totalDur += info.TotalDuration
		totalFrames += info.SampleCount
	}
	durSec := math.Round(totalDur.Seconds()*1000) / 1000

	quality := ComputeMergeQuality(recs[0].StartedAt, recs[len(recs)-1].EndedAt, durSec, r.resolveRollingConfig(cameraID).MinDuration.Seconds())
	// #1297: the DB window and the file's playable span can diverge (a merged
	// row claiming 698s pointed at a file whose moov declared 22ms). Surface
	// the mismatch and mark the row instead of publishing an unreachable
	// timeline; clip planning already clamps to the effective duration.
	if stats != nil {
		if planned := time.Duration(stats.FileDurationSec() * float64(time.Second)); planned > 10*time.Second {
			if actual, diverged, verr := verifyMergedFile(finalPath, planned); verr == nil && diverged {
				rollingLogger.Warn("merged file shorter than planned", "path", finalPath,
					"planned_s", planned.Seconds(), "actual_s", actual.Seconds())
				quality = "fragmented"
			}
		}
	}

	mergedRec := &model.Recording{
		ID:           strconv.FormatInt(time.Now().UnixNano(), 10),
		CameraID:     cameraID,
		FilePath:     finalPath,
		Format:       recs[0].Format,
		StartedAt:    recs[0].StartedAt,
		EndedAt:      recs[len(recs)-1].EndedAt,
		Duration:     durSec,
		FileSize:     fi.Size(),
		FrameCount:   totalFrames,
		MergeStatus:  model.MergeStatusMerged,
		MergeQuality: quality,
		TimelineMap:  stats.TimelineMapJSON(),
	}

	ids := make([]string, len(recs))
	for i, rec := range recs {
		ids[i] = rec.ID
	}
	if err := storage.RetryOnBusy(ctx, func() error {
		return r.db.MergeAndReplaceRecordings(ctx, mergedRec, ids)
	}); err != nil {
		os.Remove(finalPath)
		return 0, fmt.Errorf("db replace: %w", err)
	}

	// Delete source files — with the deletion-moment hold re-check (#817
	// follow-up): a task landing while the batch merge ran keeps its source
	// file (the merged output is already committed; the orphan sweep
	// reclaims the retained file after the task finishes).
	heldDelete, holdOK := r.queryTranscodeHold(ctx, cameraID)
	for _, path := range sourcePaths {
		if !holdOK || heldDelete[path] {
			rollingLogger.Info("batch fold re-check: transcode task holds source — keeping file",
				"camera_id", cameraID, "file", filepath.Base(path))
			continue
		}
		rollingLogger.Info("fold deleted source", "site", "batch-mp4",
			"camera_id", cameraID, "file", filepath.Base(path))
		r.store.DeleteFile(path)
	}

	return len(recs), nil
}

// backfillBatchFormat handles AVI and MJPEG formats via window-bucketed batch merge.
// Unlike MP4 (per-segment rolling append), AVI/MJPEG use the existing batch merge
// functions (MergeAVISegments / MergeMJPEGSegments) which merge all segments in a
// window at once. This is simpler and avoids format-specific append complexities.

// backfillBatchFormat handles AVI and MJPEG formats via window-bucketed batch merge.
// Unlike MP4 (per-segment rolling append), AVI/MJPEG use the existing batch merge
// functions (MergeAVISegments / MergeMJPEGSegments) which merge all segments in a
// window at once. This is simpler and avoids format-specific append complexities.
func (r *RollingMergeCoordinator) backfillBatchFormat(ctx context.Context, cameraID string, recs []*model.Recording, format string) (int, error) {
	const batchBatchSize = 20 // small batches to yield lock to real-time events
	batchPause := adaptiveBatchPause(len(recs), r.diskFreePercent())

	merged := 0
	for startIdx := 0; startIdx < len(recs); startIdx += batchBatchSize {
		if ctx.Err() != nil {
			break
		}
		endIdx := startIdx + batchBatchSize
		if endIdx > len(recs) {
			endIdx = len(recs)
		}
		batch := recs[startIdx:endIdx]

		// Filter out missing files.
		var valid []*model.Recording
		for _, rec := range batch {
			if _, err := os.Stat(rec.FilePath); os.IsNotExist(err) {
				continue
			}
			valid = append(valid, rec)
		}
		if len(valid) < 2 {
			// Not enough segments to merge in this batch. Leave them pending —
			// do NOT mark as merged. Marking singletons merged (the old behavior)
			// permanently ejected them from the merge queue: backfill only selects
			// pending segments, so a segment marked merged here would never be
			// retried even when adjacent segments arrive later. This produced
			// thousands of "fake merged" 30s fragments that cluttered the timeline
			// (merge_status=merged but merge_path empty — never actually merged).
			// Keeping them pending means the next backfill/periodic merge will
			// reconsider them alongside any new neighbors.
			rollingLogger.Debug("backfill: batch has <2 valid segments, leaving pending",
				"camera_id", cameraID, "format", format,
				"valid", len(valid), "missing", len(batch)-len(valid))
			continue
		}

		release, ok := r.acquireMergeLock(cameraID)
		if !ok {
			select {
			case <-time.After(batchPause):
			case <-ctx.Done():
			}
			continue
		}

		// Disk-space admission (same rationale as backfillMP4).
		var estSize int64
		for _, rec := range valid {
			estSize += rec.FileSize
		}
		if !checkDiskSpaceForMerge(r.store, estSize) {
			release()
			rollingLogger.Warn("backfill batch: disk full, deferring remaining segments",
				"camera_id", cameraID, "format", format, "processed", merged, "remaining", len(recs)-merged)
			return merged, nil
		}

		n, err := r.mergeBatchSegments(ctx, cameraID, valid, format)
		release()
		if err != nil {
			rollingLogger.Warn("backfill: batch merge failed",
				"camera_id", cameraID, "format", format, "error", err)
		}
		merged += n

		rollingLogger.Info("backfill batch progress",
			"camera_id", cameraID, "format", format,
			"merged", merged, "total", len(recs),
			"percent", merged*100/len(recs))
		select {
		case <-time.After(batchPause):
		case <-ctx.Done():
		}
	}
	return merged, nil //nolint:nilerr // partial-on-cancel is intentional: report finished merges, don't fail the backfill
}

// mergeBatchSegments delegates to the format-specific batch merge function and
// updates the DB atomically. Returns the number of source segments merged.

// mergeBatchSegments delegates to the format-specific batch merge function and
// updates the DB atomically. Returns the number of source segments merged.
func (r *RollingMergeCoordinator) mergeBatchSegments(ctx context.Context, cameraID string, recs []*model.Recording, format string) (int, error) {
	var mergedRec *model.Recording
	var sourcePaths []string
	var err error

	switch model.Format(format) {
	case model.FormatAVI:
		mergedRec, sourcePaths, err = MergeAVISegments(ctx, recs, r.store, cameraID)
	case model.FormatMJPEG:
		mergedRec, sourcePaths, err = MergeMJPEGSegments(ctx, recs, r.store, cameraID)
	default:
		return 0, fmt.Errorf("unsupported batch format: %s", format)
	}
	if err != nil {
		return 0, fmt.Errorf("batch merge %s: %w", format, err)
	}

	mergedRec.MergeStatus = model.MergeStatusMerged

	// Atomic DB replace: insert merged + delete sources.
	ids := make([]string, len(recs))
	for i, rec := range recs {
		ids[i] = rec.ID
	}
	if err := storage.RetryOnBusy(ctx, func() error {
		return r.db.MergeAndReplaceRecordings(ctx, mergedRec, ids)
	}); err != nil {
		// DB failed — clean up merged file, keep sources.
		if format == string(model.FormatMJPEG) {
			os.RemoveAll(mergedRec.FilePath)
		} else {
			os.Remove(mergedRec.FilePath)
		}
		return 0, fmt.Errorf("db replace %s: %w", format, err)
	}

	// Delete source files/dirs AFTER successful DB commit.
	for _, path := range sourcePaths {
		if format == string(model.FormatMJPEG) {
			os.RemoveAll(path)
		} else {
			r.store.DeleteFile(path)
		}
	}

	rollingLogger.Info("batch merge complete",
		"camera_id", cameraID, "format", format,
		"segments", len(recs), "duration_s", mergedRec.Duration,
		"size_bytes", mergedRec.FileSize)

	return len(recs), nil
}

// Stop unsubscribes, signals all goroutines to exit via ctx cancellation, and
// WAITS for them to fully return before returning itself. This honors the
// App.Service contract ("must release all goroutines") and prevents the
// TempDir cleanup race (#143/#125 class) where outlived goroutines write files
// after the caller (e.g. a test's t.TempDir) begins cleanup.

// mergeErrorReason caps an error string for merge_error storage (#1149). MP4
// parse errors can embed long paths and sample-table dumps; merge_error is
// surfaced via APIs and the SPA verbatim, so keep it bounded and greppable.
func mergeErrorReason(err error) string {
	s := "merge failed: " + err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
