package timelapse

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// frameProgressRegex matches frame=N in ffmpeg stderr progress output.
var frameProgressRegex = regexp.MustCompile(`frame=\s*(\d+)`)

// retryInfo tracks the retry count and timestamp for a segment merge attempt.

// retryInfo tracks the retry count and timestamp for a segment merge attempt.
type retryInfo struct {
	count     int
	timestamp time.Time
}

// TimelapseMergeStore is the interface for persisting periodic-merge output
// metadata to the timelapse_merges table. Implementations must be safe for
// concurrent use (one Run per camera, but API-triggered merges may race with
// scheduled ones).

// TimelapseMergeStore is the interface for persisting periodic-merge output
// metadata to the timelapse_merges table. Implementations must be safe for
// concurrent use (one Run per camera, but API-triggered merges may race with
// scheduled ones).
type TimelapseMergeStore interface {
	InsertTimelapseMerge(ctx context.Context, m *model.TimelapseMerge) (int64, error)
	UpdateTimelapseMergeStatus(ctx context.Context, id int64, status, errMsg string) error
	CompleteTimelapseMerge(ctx context.Context, id int64, outputPath string, fileSize int64, frameCount int, codec, sourceSegmentIDs string) error
	FindTimelapseMergeByWindow(ctx context.Context, cameraID string, windowStart time.Time, durationLabel string) (*model.TimelapseMerge, error)
}

// IntermediateMP4Pruner is implemented by storage.DB to let the periodic
// merger clear the recordings.merge_path pointer for source segments whose
// intermediate .mp4 output has been pruned. Kept as a separate interface so
// the shared MergeStatusUpdater (used by the rolling merger too) does not
// need to grow a periodic-merge-specific method.

// IntermediateMP4Pruner is implemented by storage.DB to let the periodic
// merger clear the recordings.merge_path pointer for source segments whose
// intermediate .mp4 output has been pruned. Kept as a separate interface so
// the shared MergeStatusUpdater (used by the rolling merger too) does not
// need to grow a periodic-merge-specific method.
type IntermediateMP4Pruner interface {
	ClearMergePathBatch(ctx context.Context, ids []string) error
}

// PeriodicMergeManager handles merge operations for timelapse recordings
// with configurable merge intervals (8h, 12h, 24h, 7d, 30d).

// PeriodicMergeManager handles merge operations for timelapse recordings
// with configurable merge intervals (8h, 12h, 24h, 7d, 30d).
type PeriodicMergeManager struct {
	store    RecordingLister
	updater  MergeStatusUpdater
	merger   TimelapseMerger
	fps      int
	dataDir  string
	duration time.Duration
	// loc is read per window computation so a settings PUT can hot-swap the
	// timezone (SetLocation) without a restart.
	loc atomic.Pointer[time.Location]

	// tempDirGrace bounds the startup temp-dir sweep (see
	// defaultTempDirGrace); 0 = default. Injected via WithTempDirGrace from
	// storage.periodic_temp_grace_s (#797 review).
	tempDirGrace time.Duration

	retryCounts map[string]retryInfo
	retryMu     sync.Mutex

	// recordingEnabledProvider reports whether a camera has recording_enabled=true.
	// When set and returns true, Run extracts frames from video recordings in the
	// merge window and includes them alongside existing timelapse recordings.
	recordingEnabledProvider func(cameraID string) bool

	// mergeStore, when set, persists one row per periodic-merge output to the
	// timelapse_merges table so the frontend can discover / play / delete the
	// long-window videos. nil = legacy behavior (file on disk, no DB record).
	mergeStore TimelapseMergeStore

	// retainIntermediateMP4, when false (the default), makes finalizeMerge
	// delete each source segment's rolling-merge .mp4 output (the file at
	// recordings.merge_path) after the periodic merge has folded those
	// segments into a long-window output. This reclaims disk without losing
	// data — the raw frame directories (frame_*.h264/.h265/.jpg) are kept so
	// the periodic output can be regenerated if needed.
	retainIntermediateMP4 bool

	// pruner, when set AND retainIntermediateMP4 is false, clears the
	// recordings.merge_path DB pointer for source segments whose intermediate
	// .mp4 has been pruned. nil = skip DB cleanup (legacy behavior).
	pruner IntermediateMP4Pruner

	// durationLabel is the original config string (e.g. "24h", "natural-day",
	// "8h") preserved so DB rows record what the user configured, not the
	// parsed duration. Empty when the manager was constructed without a label
	// (legacy callers / tests) — in that case the row uses duration.String().
	durationLabel string

	// extractionInterval is the per-camera timelapse.interval — how often a
	// frame is sampled from source video recordings when recording_enabled=true.
	// Zero/negative falls back to defaultExtractionInterval at the use site.
	// This is the timelapse compression knob (30s default → 24h becomes ~96s
	// of output at 30fps), NOT the output playback fps (m.fps).
	extractionInterval time.Duration

	// deleteRecordingsAfterMerge implements the per-camera
	// delete_recordings_after_merge config: when true (and a sourceDeleter is
	// wired), source video recordings are deleted after their frames have been
	// successfully folded into a periodic-merge output. Never on merge failure.
	deleteRecordingsAfterMerge bool

	// sourceDeleter deletes source recordings (DB rows + disk files) for the
	// deleteRecordingsAfterMerge behavior. nil = deletion disabled. Production
	// wiring adapts cleanup.CleanupManager.BatchDeleteRecordingsWithFiles,
	// which skips recordings being processed by MiBeeVision.
	sourceDeleter SourceRecordingDeleter

	// runCtx holds per-Run metadata (camera/window/label) that finalizeMerge
	// needs to write the timelapse_merges DB row. Set at the top of Run under
	// runCtxMu. Empty runCtx.cameraID signals "no DB recording" (legacy mode
	// when mergeStore is nil).
	runCtxMu sync.Mutex
	runCtx   periodicRunContext
}

// periodicRunContext is the per-Run metadata stashed on the manager so that
// deep callees (finalizeMerge) can write a timelapse_merges DB row without
// threading extra arguments through every function signature.

// periodicRunContext is the per-Run metadata stashed on the manager so that
// deep callees (finalizeMerge) can write a timelapse_merges DB row without
// threading extra arguments through every function signature.
type periodicRunContext struct {
	cameraID      string
	startTime     time.Time
	endTime       time.Time
	durationLabel string
}

// SourceRecordingDeleter deletes source video recordings (DB rows + disk
// files) after their frames have been folded into a periodic-merge output.
// Implementations must skip recordings protected by MiBeeVision processing —
// the production adapter wraps cleanup.CleanupManager.BatchDeleteRecordingsWithFiles.
type SourceRecordingDeleter interface {
	DeleteRecordings(ctx context.Context, recordings []model.Recording, reason string) ([]string, error)
}

// Option configures PeriodicMergeManager behavior.

// Option configures PeriodicMergeManager behavior.
type Option func(*PeriodicMergeManager)

// WithExtractionInterval sets the frame-sampling interval used when extracting
// timelapse frames from video recordings (per-camera timelapse.interval,
// default 30s). Smaller interval → denser timelapse; this is independent of
// the output playback fps.
func WithExtractionInterval(d time.Duration) Option {
	return func(m *PeriodicMergeManager) {
		m.extractionInterval = d
	}
}

// WithDeleteRecordingsAfterMerge enables the per-camera
// WithTempDirGrace overrides the startup temp-dir sweep grace period
// (storage.periodic_temp_grace_s, #797 review). Non-positive falls back to
// defaultTempDirGrace.
func WithTempDirGrace(d time.Duration) Option {
	return func(m *PeriodicMergeManager) {
		m.tempDirGrace = d
	}
}

// TempDirGrace reports the effective temp-dir sweep grace (default when the
// injected value is non-positive). Exposed read-only for wiring tests
// (builders.go → storage.periodic_temp_grace_s).
func (m *PeriodicMergeManager) TempDirGrace() time.Duration {
	if m.tempDirGrace > 0 {
		return m.tempDirGrace
	}
	return defaultTempDirGrace
}

// delete_recordings_after_merge behavior: source video recordings in the
// window are deleted after a successful periodic merge (opt-in, default off).
// A source deleter must also be wired (SetSourceRecordingDeleter).
func WithDeleteRecordingsAfterMerge(enabled bool) Option {
	return func(m *PeriodicMergeManager) {
		m.deleteRecordingsAfterMerge = enabled
	}
}

// SetSourceRecordingDeleter wires the deleter used by
// delete_recordings_after_merge. Wired post-construction because the cleanup
// manager is built after the periodic-merge managers in app assembly.
// Deletion runs only when BOTH the flag (WithDeleteRecordingsAfterMerge) and
// this deleter are set.
func (m *PeriodicMergeManager) SetSourceRecordingDeleter(d SourceRecordingDeleter) {
	m.sourceDeleter = d
}

// ExtractionInterval returns the effective frame-sampling interval (the
// configured timelapse.interval, or the 30s default when unset). Exposed for
// wiring regression tests.
func (m *PeriodicMergeManager) ExtractionInterval() time.Duration {
	if m.extractionInterval <= 0 {
		return defaultExtractionInterval
	}
	return m.extractionInterval
}

// HasSourceDeleter reports whether a source-recording deleter is wired.
// Exposed for wiring regression tests.
func (m *PeriodicMergeManager) HasSourceDeleter() bool {
	return m.sourceDeleter != nil
}

// tempDirBase returns the parent directory for merge intermediate frame
// directories (#746). Dense-sampling windows (e.g. 1s over a natural day ≈
// 86,400 frames × 40–80KB, ×2 during extract+copy phases) need several GB —
// the system /tmp usually sits on the small root partition and fills up
// (ENOSPC on Banana Pi-class devices), so intermediates live under the merge
// data dir on the storage root instead. Empty dataDir (never in production)
// falls back to the os.MkdirTemp default.
func (m *PeriodicMergeManager) tempDirBase() string {
	if m.dataDir == "" {
		return ""
	}
	return filepath.Join(m.dataDir, "tmp")
}

// Temp-dir families the periodic merge pipeline creates under the temp base.
// Single source of truth shared by the creation sites and the startup sweep —
// renaming a prefix without updating the sweep would silently blind it
// (review #797-2).
const (
	periodicTempExtractPrefix = "periodic_extract_"  // frame-extraction outputs (probe)
	periodicTempGoMergePrefix = "periodic_go_merge_" // Go-merge staging (full copied frame set)
)

var periodicTempDirPrefixes = []string{periodicTempExtractPrefix, periodicTempGoMergePrefix}

// defaultTempDirGrace bounds how long a periodic temp directory may sit under
// the temp base before the startup sweep reclaims it. Live merges hold their
// temp dir only for one Run (minutes); the 24h default covers a natural-day
// window's worst case on slow ARM + USB HDD with 1s-interval extraction, so
// anything older is a crash/interrupt leftover (server died mid-window, or a
// Ctrl-C'd timelapse-merge CLI — one such run as root even left root-owned
// dirs on M5, 2026-09-14). Operators can tune it via
// storage.periodic_temp_grace_s (#797 review): smaller risks eating a live
// merge's inputs on very slow disks; larger leaks longer.
const defaultTempDirGrace = 24 * time.Hour

// sweepStaleTempDirs removes periodic temp-dir leftovers (both families) older
// than the configured grace from the temp base. Returns the number of dirs
// removed. Unreadable entries are skipped (WARN) — a root-owned leftover must
// not silence the sweep.
func (m *PeriodicMergeManager) sweepStaleTempDirs() int {
	base := m.tempDirBase()
	if base == "" {
		return 0
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		slog.Warn("periodic merge: temp-dir sweep cannot read temp base", "dir", base, "error", err)
		return 0
	}
	grace := m.tempDirGrace
	if grace <= 0 {
		grace = defaultTempDirGrace
	}
	cutoff := time.Now().Add(-grace)
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || !hasAnyPrefix(e.Name(), periodicTempDirPrefixes) {
			continue
		}
		dir := filepath.Join(base, e.Name())
		info, err := e.Info()
		if err != nil {
			slog.Warn("periodic merge: temp-dir sweep cannot stat entry", "dir", dir, "error", err)
			continue
		}
		if info.ModTime().After(cutoff) {
			continue // possibly live (or grace-period young)
		}
		if err := os.RemoveAll(dir); err != nil {
			slog.Warn("periodic merge: temp-dir sweep cannot remove stale dir", "dir", dir, "error", err)
			continue
		}
		slog.Info("periodic merge: swept stale temp dir", "dir", dir, "age", time.Since(info.ModTime()).Round(time.Minute))
		removed++
	}
	return removed
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// TempDirBase exposes the effective intermediate-frame directory base.
// Exposed for wiring regression tests.
func (m *PeriodicMergeManager) TempDirBase() string {
	return m.tempDirBase()
}

// mkdirTemp creates a unique directory for merge intermediates under
// tempDirBase (created on demand). Pattern semantics match os.MkdirTemp.
func (m *PeriodicMergeManager) mkdirTemp(pattern string) (string, error) {
	base := m.tempDirBase()
	if base != "" {
		if err := os.MkdirAll(base, 0o755); err != nil {
			return "", fmt.Errorf("create temp base %s: %w", base, err)
		}
	}
	return os.MkdirTemp(base, pattern)
}

// mergeWindowStillOpen reports whether the current Run's window end is in the
// future (e.g. a mid-day manual preview of a natural-day window). Source
// deletion must be suppressed in that case — see runPerCodecMerge.
func (m *PeriodicMergeManager) mergeWindowStillOpen() bool {
	m.runCtxMu.Lock()
	defer m.runCtxMu.Unlock()
	return !m.runCtx.endTime.IsZero() && m.runCtx.endTime.After(time.Now())
}

// WithRecordingEnabledProvider sets a function that reports if a camera has
// recording_enabled=true. When true, Run will extract frames from video
// recordings in the merge window and include them in the timelapse output.
// The provider is called once per Run invocation with the camera ID.
// Use functional options pattern so existing call sites need no changes.

// WithRecordingEnabledProvider sets a function that reports if a camera has
// recording_enabled=true. When true, Run will extract frames from video
// recordings in the merge window and include them in the timelapse output.
// The provider is called once per Run invocation with the camera ID.
// Use functional options pattern so existing call sites need no changes.
func WithRecordingEnabledProvider(p func(cameraID string) bool) Option {
	return func(m *PeriodicMergeManager) {
		m.recordingEnabledProvider = p
	}
}

// WithMergeStore enables persistence of periodic-merge outputs to the
// timelapse_merges table. When set, Run inserts a 'merging' row at start,
// completes it on success (with output path, file size, frame count, codec,
// source segment ids), or marks it failed on error. nil opts out (legacy
// behavior: file on disk, no DB record).

// WithMergeStore enables persistence of periodic-merge outputs to the
// timelapse_merges table. When set, Run inserts a 'merging' row at start,
// completes it on success (with output path, file size, frame count, codec,
// source segment ids), or marks it failed on error. nil opts out (legacy
// behavior: file on disk, no DB record).
func WithMergeStore(s TimelapseMergeStore) Option {
	return func(m *PeriodicMergeManager) {
		m.mergeStore = s
	}
}

// WithDurationLabel records the original config string (e.g. "natural-day",
// "8h", "7d") so DB rows reflect what the user configured rather than the
// parsed Go duration. Optional — when unset, Run falls back to duration.String().

// WithDurationLabel records the original config string (e.g. "natural-day",
// "8h", "7d") so DB rows reflect what the user configured rather than the
// parsed Go duration. Optional — when unset, Run falls back to duration.String().
func WithDurationLabel(label string) Option {
	return func(m *PeriodicMergeManager) {
		m.durationLabel = label
	}
}

// WithRetainIntermediateMP4 controls whether per-segment rolling-merge .mp4
// outputs are kept after a periodic merge folds them into a long-window
// output. Pass true to retain (debugging / re-merge safety); pass false (the
// default) to clean them up and reclaim disk. The raw frame directories are
// always preserved regardless.

// WithRetainIntermediateMP4 controls whether per-segment rolling-merge .mp4
// outputs are kept after a periodic merge folds them into a long-window
// output. Pass true to retain (debugging / re-merge safety); pass false (the
// default) to clean them up and reclaim disk. The raw frame directories are
// always preserved regardless.
func WithRetainIntermediateMP4(retain bool) Option {
	return func(m *PeriodicMergeManager) {
		m.retainIntermediateMP4 = retain
	}
}

// WithIntermediateMP4Pruner wires the storage layer used to clear
// recordings.merge_path after intermediate .mp4 files are pruned. Optional —
// when nil, finalizeMerge prunes the files but cannot update the DB pointer
// (the row would still point at a now-deleted path). Production wiring passes
// the *storage.DB here.

// WithIntermediateMP4Pruner wires the storage layer used to clear
// recordings.merge_path after intermediate .mp4 files are pruned. Optional —
// when nil, finalizeMerge prunes the files but cannot update the DB pointer
// (the row would still point at a now-deleted path). Production wiring passes
// the *storage.DB here.
func WithIntermediateMP4Pruner(p IntermediateMP4Pruner) Option {
	return func(m *PeriodicMergeManager) {
		m.pruner = p
	}
}

// NewPeriodicMergeManager creates a new PeriodicMergeManager with the given merge duration.
// If loc is nil, UTC is used for window alignment.
// Variadic opts enable optional behavior without breaking existing call sites.

// NewPeriodicMergeManager creates a new PeriodicMergeManager with the given merge duration.
// If loc is nil, UTC is used for window alignment.
// Variadic opts enable optional behavior without breaking existing call sites.
func NewPeriodicMergeManager(store RecordingLister, updater MergeStatusUpdater, merger TimelapseMerger, fps int, dataDir string, duration time.Duration, loc *time.Location, opts ...Option) *PeriodicMergeManager {
	if loc == nil {
		loc = time.UTC
	}
	m := &PeriodicMergeManager{
		store:       store,
		updater:     updater,
		merger:      merger,
		fps:         fps,
		dataDir:     dataDir,
		duration:    duration,
		retryCounts: make(map[string]retryInfo),
	}
	m.loc.Store(loc)
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// SetLocation hot-swaps the timezone used for window alignment (settings PUT
// hook). The next window computation reads it — no restart needed.
func (m *PeriodicMergeManager) SetLocation(loc *time.Location) {
	if loc == nil {
		loc = time.UTC
	}
	m.loc.Store(loc)
}

// Loc returns the timezone currently used for window alignment.
func (m *PeriodicMergeManager) Loc() *time.Location {
	return m.loc.Load()
}

// Duration returns the configured merge duration.

// Duration returns the configured merge duration.
func (m *PeriodicMergeManager) Duration() time.Duration {
	return m.duration
}

// Run executes the merge pipeline for the given camera for the merge window
// containing the reference time t.
//
// When recording is enabled (recordingEnabledProvider returns true), the method
// also queries video-format recordings (H264, H265, AVI, MJPEG) in the same
// window, extracts frames via RecordingFrameExtractor, and merges them alongside
// existing timelapse recordings. Extracted frames are organized into per-codec
// temporary directories and cleaned up after merge completion.

// Run executes the merge pipeline for the given camera for the merge window
// containing the reference time t.
//
// When recording is enabled (recordingEnabledProvider returns true), the method
// also queries video-format recordings (H264, H265, AVI, MJPEG) in the same
// window, extracts frames via RecordingFrameExtractor, and merges them alongside
// existing timelapse recordings. Extracted frames are organized into per-codec
// temporary directories and cleaned up after merge completion.
func (m *PeriodicMergeManager) Run(ctx context.Context, cameraID string, t time.Time) error {
	// Reclaim crash/interrupt leftovers before creating new ones — a killed
	// merge (server crash, Ctrl-C'd CLI) skips the deferred cleanup.
	m.sweepStaleTempDirs()

	startTime, endTime := parseMergeRange(t, m.duration, m.Loc())
	windowLabel := startTime.Format("2006-01-02_150405")

	// Stash per-Run context so deep callees (finalizeMerge) can write a
	// timelapse_merges DB row. cameraID == "" signals legacy no-DB mode.
	durationLabel := m.durationLabel
	if durationLabel == "" {
		durationLabel = m.duration.String()
	}
	m.runCtxMu.Lock()
	m.runCtx = periodicRunContext{
		cameraID:      cameraID,
		startTime:     startTime,
		endTime:       endTime,
		durationLabel: durationLabel,
	}
	m.runCtxMu.Unlock()
	defer func() {
		// Clear context on exit so a stale Run doesn't leak into the next one.
		m.runCtxMu.Lock()
		m.runCtx = periodicRunContext{}
		m.runCtxMu.Unlock()
	}()

	// Query ALL timelapse segments in the date range — both merged (rolling
	// merge produced .mp4) and unmerged (raw frame directories, when
	// merge_enabled=false skips rolling merge). The pipeline tiers handle both.
	recordings, err := m.store.ListRecordings(ctx, model.RecordingFilter{
		CameraID:  cameraID,
		Format:    model.FormatTimelapse,
		StartTime: startTime,
		EndTime:   endTime,
	})
	if err != nil {
		return fmt.Errorf("periodic merge: list recordings: %w", err)
	}

	// Filter to only include eligible segments (merged, or unmerged raw dirs,
	// or retryable failed segments).
	segments := m.filterEligibleSegments(recordings)

	// Deferred cleanup for extracted frame temporary directories (when
	// recording is enabled and recordings are found).
	var tmpDirs []string
	defer func() {
		for _, d := range tmpDirs {
			if err := os.RemoveAll(d); err != nil {
				slog.Warn("periodic merge: failed to clean up temp dir",
					"dir", d, "error", err)
			}
		}
	}()

	// When recording is enabled, extract frames from video recordings in the
	// merge window and include them alongside existing timelapse segments.
	// This supports:
	//   - H264 ✅ (keyframe-sync IDR samples from MP4)
	//   - H265 ✅ (IRAP NAL type 19/20 sync samples from MP4)
	//   - AVI ✅  (MJPEG JPEG frames via internal/avi demuxer)
	//   - MJPEG ✅ (same JPEG extraction as AVI)
	//   - MPEG-TS ✗ (no moov/stss boxes, too expensive to probe)
	recordingEnabled := m.recordingEnabledProvider != nil && m.recordingEnabledProvider(cameraID)
	var extractedSources map[string][]model.Recording
	if recordingEnabled {
		videoSegs, dirs, sources, err := m.extractRecordingFrames(ctx, cameraID, startTime, endTime)
		if err != nil {
			slog.Warn("periodic merge: recording frame extraction failed",
				"camera_id", cameraID, "error", err)
		}
		tmpDirs = append(tmpDirs, dirs...)
		segments = append(segments, videoSegs...)
		extractedSources = sources
	}

	// 2. Handle no segments.
	if len(segments) == 0 {
		slog.Warn(
			"periodic merge: no segments found for window",
			"camera_id", cameraID,
			"window", windowLabel,
		)
		return nil
	}

	if recordingEnabled {
		// 3b. Per-codec merge: group segments by codec type and run separate
		// pipelines to avoid mixing incompatible codecs (e.g. H264+H265)
		// in a single merge output. Temporary directories are cleaned up
		// via the deferred function above. extractedSources feeds the opt-in
		// delete_recordings_after_merge cleanup per group.
		return m.runPerCodecMerge(ctx, segments, extractedSources, cameraID, windowLabel)
	}

	// 3. Build output path.
	outputFilename := fmt.Sprintf("periodic_%s.mp4", windowLabel)
	outputPath := filepath.Join(m.dataDir, cameraID, outputFilename)

	// 4. Run the merge pipeline.
	return m.runMergePipeline(ctx, segments, outputPath)
}

// runMergePipeline runs the core merge logic on the given segments.

// runMergePipeline runs the core merge logic on the given segments.
func (m *PeriodicMergeManager) runMergePipeline(ctx context.Context, segments []model.Recording, outputPath string) error {
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return fmt.Errorf("periodic merge: create output dir: %w", err)
	}
	// Set initial merge progress to 0 for all segments.
	m.updateProgressBatch(ctx, segments, 0)

	// Check if any segment is an unmerged raw frame directory (no .mp4 from
	// rolling merge). These must go through Go keyframe merge (Tier 4) directly,
	// since they're directories, not MP4 files.
	if hasUnmergedRawSegments(segments) {
		slog.Info("periodic merge: detected unmerged raw segments, using Go keyframe merge")
		err := m.goMergeSegments(ctx, segments, outputPath)
		if err != nil {
			_ = m.markMergeFailed(ctx, segments, err)
			return fmt.Errorf("periodic merge: Go merge failed: %w", err)
		}
		return m.finalizeMerge(ctx, segments, outputPath)
	}

	// Handle single segment — just copy.
	if len(segments) == 1 {
		return m.handleSingleSegment(ctx, segments[0], outputPath)
	}

	// Check segment compatibility.
	compatible, err := checkSegmentCompatibility(ctx, segments)
	if err != nil {
		slog.Warn(
			"periodic merge: compatibility check failed, using Go fallback",
			"error", err,
		)
	}

	// Attempt Go concat merge (pure-Go, lossless -c copy equivalent) if compatible.
	// Falls back to FFmpeg concat, then to Go keyframe merge.
	if compatible {
		// Prefer pure-Go concat (merge.MergeMP4Segments) — no external process.
		if err := m.goConcatMerge(ctx, segments, outputPath); err == nil {
			return m.finalizeMerge(ctx, segments, outputPath)
		} else if m.merger != nil && m.merger.CanMerge() {
			// Go concat failed (e.g. SPS/PPS mismatch that merge rejects) — try FFmpeg concat.
			slog.Warn("periodic merge: Go concat failed, trying FFmpeg concat",
				"error", err)
			_ = os.Remove(outputPath)
			if err := m.ffmpegConcatMerge(ctx, segments, outputPath); err == nil {
				return m.finalizeMerge(ctx, segments, outputPath)
			} else {
				slog.Warn("periodic merge: FFmpeg concat failed, falling back to Go merge",
					"error", err)
				_ = os.Remove(outputPath)
				_ = m.markMergeFailed(ctx, segments, err)
				return err
			}
		} else {
			_ = m.markMergeFailed(ctx, segments, err)
			return err
		}
	}

	// Fall back to Go merge.
	err = m.goMergeSegments(ctx, segments, outputPath)
	if err != nil {
		_ = m.markMergeFailed(ctx, segments, err)
		return fmt.Errorf("periodic merge: Go merge failed: %w", err)
	}

	return m.finalizeMerge(ctx, segments, outputPath)
}

// parseMergeRange returns the start and end of the merge window containing t,
// aligned to the given duration boundary in the provided timezone.
//
// Supported durations and their alignment rules:
//   - 8h:  aligned to 00:00, 08:00, 16:00 local time
//   - 12h: aligned to 00:00, 12:00 local time
//   - 24h: aligned to 00:00 local time
//   - 7d:  aligned to Monday 00:00 local time
//   - 30d: aligned to 1st of month 00:00 local time

// parseMergeRange returns the start and end of the merge window containing t,
// aligned to the given duration boundary in the provided timezone.
//
// Supported durations and their alignment rules:
//   - 8h:  aligned to 00:00, 08:00, 16:00 local time
//   - 12h: aligned to 00:00, 12:00 local time
//   - 24h: aligned to 00:00 local time
//   - 7d:  aligned to Monday 00:00 local time
//   - 30d: aligned to 1st of month 00:00 local time
//
// MergeWindowFor returns the [start, end) periodic-merge window containing t
// for the given duration, aligned per parseMergeRange's rules (natural-day →
// local midnight, 8h → 00/08/16 local, 7d → Monday 00:00, 30d → 1st of month,
// …). Exported so the timelapse-merge CLI can enumerate windows across a date
// range without re-implementing the alignment table.
func MergeWindowFor(t time.Time, dur time.Duration, loc *time.Location) (time.Time, time.Time) {
	return parseMergeRange(t, dur, loc)
}

func parseMergeRange(t time.Time, dur time.Duration, loc *time.Location) (time.Time, time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	t = t.In(loc)
	year, month, day := t.Date()

	// Calendar-month alignment for 30d duration.
	if dur == 30*24*time.Hour {
		start := time.Date(year, month, 1, 0, 0, 0, 0, loc)
		end := time.Date(year, month+1, 1, 0, 0, 0, 0, loc)
		return start, end
	}

	// Weekly alignment (7d): align to Monday 00:00 local time.
	if dur == 7*24*time.Hour {
		weekday := t.Weekday()
		// weekday: Sunday=0, Monday=1, ..., Saturday=6
		// days since last Monday: (weekday - 1 + 7) % 7
		daysSinceMonday := (int(weekday) - 1 + 7) % 7
		monday := t.AddDate(0, 0, -daysSinceMonday)
		y, m, d := monday.Date()
		start := time.Date(y, m, d, 0, 0, 0, 0, loc)
		end := start.Add(dur)
		return start, end
	}

	// Duration-based alignment: align time-of-day to the largest multiple of
	// dur that is ≤ the time-of-day, starting from midnight local.
	//   - 24h: midnight local
	//   - 12h: midnight or noon local
	//   - 8h:  00:00, 08:00, 16:00 local
	//   - sub-hour (e.g. 45m, 30m): aligned by wall-clock seconds, supports
	//     fractional-hour durations that don't divide 24 evenly.
	durHours := int(dur.Hours())
	if durHours > 0 && 24%durHours == 0 {
		// Whole-hour duration that divides 24: integer-hour alignment.
		hour := t.Hour()
		alignedHour := (hour / durHours) * durHours
		start := time.Date(year, month, day, alignedHour, 0, 0, 0, loc)
		end := start.Add(dur)
		return start, end
	}
	// General case: align by wall-clock nanoseconds since midnight. Works for
	// any positive duration (sub-hour, non-divisor-of-24, etc.). The window
	// may straddle midnight if dur does not divide 24h evenly.
	secOfDay := t.Hour()*3600 + t.Minute()*60 + t.Second()
	durSec := int(dur / time.Second)
	if durSec <= 0 {
		durSec = 1
	}
	alignedSec := (secOfDay / durSec) * durSec
	start := time.Date(year, month, day, 0, 0, 0, 0, loc).Add(time.Duration(alignedSec) * time.Second)
	end := start.Add(dur)
	return start, end
}

// handleSingleSegment copies a single segment to the output path.

// handleSingleSegment copies a single segment to the output path.
func (m *PeriodicMergeManager) handleSingleSegment(ctx context.Context, seg model.Recording, outputPath string) error {
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return fmt.Errorf("periodic merge: create output dir: %w", err)
	}

	src, err := os.Open(seg.FilePath)
	if err != nil {
		return fmt.Errorf("periodic merge: open segment %s: %w", seg.ID, err)
	}
	defer src.Close()

	dst, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("periodic merge: create output file: %w", err)
	}
	defer dst.Close()

	if _, err := io.Copy(dst, src); err != nil {
		return fmt.Errorf("periodic merge: copy segment %s: %w", seg.ID, err)
	}

	// Set progress to 100 for completed single segment merge.
	if m.updater != nil {
		if err := m.updater.UpdateMergeProgress(ctx, seg.ID, 100); err != nil {
			slog.Warn(
				"periodic merge: failed to update merge progress",
				"recording_id", seg.ID,
				"error", err,
			)
		}
	}

	if m.updater != nil {
		if err := m.updater.SetMergeStatus(ctx, []string{seg.ID}, "daily_merged"); err != nil {
			slog.Warn(
				"periodic merge: failed to update merge status",
				"recording_id", seg.ID,
				"error", err,
			)
		}
	}

	slog.Info(
		"periodic merge: single segment processed",
		"camera_id", seg.CameraID,
		"segment_id", seg.ID,
		"output_path", outputPath,
	)
	return nil
}

// goConcatMerge merges MP4 segments losslessly using the pure-Go merge package
// (equivalent to `ffmpeg -f concat -c copy`). Requires all segments to share
// the same codec and SPS/PPS (H.264) or VPS/SPS/PPS (H.265) — enforced by
// merge.MergeMP4Segments. No external process, no pixel decoding.
//
// Returns an error (caller falls back to FFmpeg concat or Go keyframe merge)
// if segments are not MP4, fail to parse, or have mismatched params.
