package transcoding

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/procctl"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// CompletionFunc is called after a transcode task finishes (success or failure).
// Implementations handle post-processing like DB registration or file cleanup.
type CompletionFunc func(task *storage.TranscodeTask, success bool)

var queueLogger = slogx.Component("transcode-queue")

// progressUpdateInterval controls how often progress is written to the database.
// FFmpeg emits progress lines multiple times per second; writing every line
// causes SQLITE_BUSY contention under concurrent load.
const progressUpdateInterval = 2 * time.Second

// TranscodeQueue manages async transcoding tasks with a bounded worker pool.
// Tasks are dequeued from the database (FIFO) and dispatched to worker goroutines.
type TranscodeQueue struct {
	store      *storage.DB
	caps       *HardwareCapabilities
	downloader *Downloader
	config     QueueConfig
	m          *metrics.Metrics

	mu           sync.Mutex
	cancel       context.CancelFunc
	activeJobs   map[int64]context.CancelFunc // task ID → cancel function
	wg           sync.WaitGroup
	stopped      bool
	completionFn CompletionFunc // optional post-completion callback
}

// defaultMaxPendingTasks bounds the pending backlog (#848): flapping-camera
// fragment storms (~7s segments, one task each) can otherwise pile up tasks
// faster than a single ARM worker drains them, monopolizing I/O and CPU for
// content that is mostly debris. Negative config values disable the cap.
const defaultMaxPendingTasks = 200

// QueueConfig holds configuration for the transcode queue.
type QueueConfig struct {
	DataDir         string // root data directory for orphan cleanup
	MaxWorkers      int
	FFmpegPath      string
	FFprobePath     string
	ReplaceOriginal bool
	JobTimeout      time.Duration // per-job timeout, 0 means no timeout

	// MaxPendingTasks rejects new Enqueue calls once this many tasks are
	// pending (#848). 0 = default (defaultMaxPendingTasks), negative =
	// unlimited.
	MaxPendingTasks int
}

// NewTranscodeQueue creates a TranscodeQueue.
func NewTranscodeQueue(store *storage.DB, caps *HardwareCapabilities, dl *Downloader, cfg QueueConfig, m *metrics.Metrics) *TranscodeQueue {
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = 1
	}
	if cfg.MaxPendingTasks == 0 {
		cfg.MaxPendingTasks = defaultMaxPendingTasks
	}
	return &TranscodeQueue{
		store:      store,
		caps:       caps,
		downloader: dl,
		config:     cfg,
		m:          m,
		activeJobs: make(map[int64]context.CancelFunc),
	}
}

// Run starts the queue's main polling loop. It blocks until ctx is cancelled.
// On each tick it checks for pending tasks and dispatches up to MaxWorkers concurrently.
func (q *TranscodeQueue) Run(ctx context.Context) error {
	q.mu.Lock()
	ctx, q.cancel = context.WithCancel(ctx)
	q.mu.Unlock()
	defer q.cancel()

	// Recover tasks stuck in 'running' from a previous crash
	n, err := q.store.RecoverStuckTasks(ctx, 5*time.Minute)
	if err != nil {
		queueLogger.Warn("failed to recover stuck tasks", "error", err)
	} else if n > 0 {
		queueLogger.Info("recovered stuck transcoding tasks", "count", n)
	}

	// Clean up orphaned transcoded files (crash recovery)
	if q.config.DataDir != "" {
		if err := CleanOrphanedTranscodes(ctx, q.config.DataDir, q.store); err != nil {
			queueLogger.Warn("failed to clean orphaned transcoded files", "error", err)
		}
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	queueLogger.Info("transcode queue started", "max_workers", q.config.MaxWorkers)

	for {
		select {
		case <-ctx.Done():
			queueLogger.Info("transcode queue stopping, waiting for active workers")
			q.wg.Wait()
			queueLogger.Info("all workers finished")
			return nil
		case <-ticker.C:
			q.dispatchPending(ctx)
		}
	}
}

// Stop gracefully drains the queue. Active workers are allowed to finish.
// New tasks will not be dequeued after this call.
func (q *TranscodeQueue) Stop() {
	q.mu.Lock()
	q.stopped = true
	if q.cancel != nil {
		q.cancel()
	}
	q.mu.Unlock()
}

// Enqueue inserts a new pending task into the database.
// Rejects tasks while the pending backlog is at capacity (#848).
// Rejects tasks that would require software encoding on ARM architecture.
// Rejects tasks with input codecs that lack hardware decoders on ARM.
// Rejects tasks where input resolution exceeds encoder limits.
func (q *TranscodeQueue) Enqueue(ctx context.Context, task *storage.TranscodeTask) error {
	// Backlog cap first — it is the cheapest check (one COUNT) and also
	// skips the ffprobe subprocess spawn below when the queue is full.
	if q.config.MaxPendingTasks > 0 {
		var pending int64
		err := storage.RetryOnBusy(ctx, func() error {
			var e error
			pending, e = q.store.CountTasksByStatus(ctx, "pending")
			return e
		})
		if err != nil {
			// Counting is advisory — fail open rather than dropping
			// tasks on a transient SQLITE_BUSY.
			queueLogger.Warn("failed to count pending transcode tasks", "error", err)
		} else if pending >= int64(q.config.MaxPendingTasks) {
			return fmt.Errorf("transcode queue full: %d pending tasks >= cap %d", pending, q.config.MaxPendingTasks)
		}
	}

	if q.caps != nil && isARMArch(q.caps.Arch) {
		// Log warning when software encoding is selected on ARM — it's slow but
		// may be the only option when v4l2m2m is listed but device lacks encode capability.
		if !isMJPEGInputTask(task.InputFormat) {
			switch task.OutputFormat {
			case "h264":
				if q.caps.H264EncoderType == EncoderSoftware {
					warnSoftwareEncoderOnce("libx264:"+q.caps.Arch,
						"software H.264 encoding on ARM — transcoding will be slow", "arch", q.caps.Arch)
				}
			case "h265":
				if q.caps.H265EncoderType == EncoderSoftware {
					warnSoftwareEncoderOnce("libx265:"+q.caps.Arch,
						"software H.265 encoding on ARM — transcoding will be slow", "arch", q.caps.Arch)
				}
			}
		}

		// Log warning when hardware decoder is not available on ARM.
		// Software decoding works but is slower; still allow the task to proceed.
		switch task.InputFormat {
		case "h264":
			if q.caps.H264DecoderType != EncoderV4L2M2M && q.caps.H264DecoderType != EncoderVAAPI && q.caps.H264DecoderType != EncoderNVENC {
				slog.Warn("no hardware H.264 decoder on ARM — using software decode", "arch", q.caps.Arch)
			}
		case "h265":
			if q.caps.H265DecoderType != EncoderV4L2M2M && q.caps.H265DecoderType != EncoderVAAPI && q.caps.H265DecoderType != EncoderNVENC {
				slog.Warn("no hardware H.265 decoder on ARM — using software decode", "arch", q.caps.Arch)
			}

		}
		// MJPEG→H265 uses libx265 software encode (v4l2m2m cannot handle MJPEG input).
		// On RPi 3B (1GB RAM) this can be memory-intensive — warn but allow (user-initiated, has timeout).
		if isMJPEGInputTask(task.InputFormat) &&
			task.OutputFormat == "h265" &&
			q.caps.H265EncoderType == EncoderSoftware {
			slog.Warn("MJPEG→H.265 software transcoding on ARM — libx265 is memory-intensive on 1GB devices; task may be slow or trigger OOM",
				"arch", q.caps.Arch, "task_id", task.ID)
		}

	}

	// Check input resolution against encoder limits (all architectures)
	if q.caps != nil && (q.caps.MaxEncodeWidth > 0 || q.caps.MaxEncodeHeight > 0) {
		if info, err := GetMediaInfo(q.config.FFprobePath, task.InputPath); err == nil && info != nil {
			if q.caps.MaxEncodeWidth > 0 && info.Width > q.caps.MaxEncodeWidth {
				return fmt.Errorf("input width %d exceeds encoder maximum %d", info.Width, q.caps.MaxEncodeWidth)
			}
			if q.caps.MaxEncodeHeight > 0 && info.Height > q.caps.MaxEncodeHeight {
				return fmt.Errorf("input height %d exceeds encoder maximum %d", info.Height, q.caps.MaxEncodeHeight)
			}
		}
		// If ffprobe fails (file doesn't exist yet), skip check — let it fail at transcode time
	}

	return q.store.EnqueueTask(ctx, task)
}

// CancelTask cancels a running or pending task.
// For running tasks, it kills the FFmpeg process via the stored cancel function.
func (q *TranscodeQueue) CancelTask(ctx context.Context, id int64) error {
	// Cancel the in-process FFmpeg if running
	q.mu.Lock()
	if cancelFn, ok := q.activeJobs[id]; ok {
		cancelFn()
	}
	q.mu.Unlock()

	// Update DB status
	return q.store.CancelTask(ctx, id)
}

// ActiveCount returns the number of currently running tasks.
func (q *TranscodeQueue) ActiveCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.activeJobs)
}

// GetStatus returns the current queue status for the API.
func (q *TranscodeQueue) GetStatus() ManagerStatus {
	q.mu.Lock()
	activeCount := len(q.activeJobs)
	q.mu.Unlock()

	// Get pending count from DB
	pendingTasks, err := q.store.GetTasksByStatus(context.Background(), "pending")
	if err != nil {
		queueLogger.Warn("failed to get pending tasks", "error", err)
	}

	return ManagerStatus{
		Enabled:       true,
		Hardware:      q.caps,
		QueueLength:   len(pendingTasks),
		ActiveJobs:    activeCount,
		RecentResults: nil, // populated by API layer if needed
	}
}

// SetCompletionFunc registers a callback invoked after each task completes.
// The callback receives the task and whether it succeeded.
func (q *TranscodeQueue) SetCompletionFunc(fn CompletionFunc) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.completionFn = fn
}

// SetRuntimeConfig hot-swaps the per-dispatch/per-job parameters (settings
// PUT hook). MaxWorkers takes effect on the next dispatch tick — running
// workers are untouched; JobTimeout/ReplaceOriginal apply to the next job.
// Structural fields (paths) stay boot-fixed.
func (q *TranscodeQueue) SetRuntimeConfig(maxWorkers int, jobTimeout time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if maxWorkers > 0 {
		q.config.MaxWorkers = maxWorkers
	}
	q.config.JobTimeout = jobTimeout
}

// dispatchPending polls the DB for pending tasks and starts workers up to MaxWorkers.
func (q *TranscodeQueue) dispatchPending(ctx context.Context) {
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return
	}
	activeCount := len(q.activeJobs)
	slotsAvailable := q.config.MaxWorkers - activeCount
	q.mu.Unlock()

	for range slotsAvailable {
		var task *storage.TranscodeTask
		err := storage.RetryOnBusy(ctx, func() error {
			var err error
			task, err = q.store.DequeueTask(ctx)
			return err
		})
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				queueLogger.Warn("failed to dequeue task", "error", err)
			}
			return // no more pending tasks
		}

		q.startWorker(ctx, task)
	}
}

// startWorker launches a goroutine to transcode a single task.
// If JobTimeout is configured, the worker context wraps with a timeout.
func (q *TranscodeQueue) startWorker(ctx context.Context, task *storage.TranscodeTask) {
	var workerCtx context.Context
	var workerCancel context.CancelFunc
	if q.config.JobTimeout > 0 {
		workerCtx, workerCancel = context.WithTimeout(ctx, q.config.JobTimeout)
	} else {
		workerCtx, workerCancel = context.WithCancel(ctx)
	}

	q.mu.Lock()
	q.activeJobs[task.ID] = workerCancel
	q.mu.Unlock()

	if q.m != nil {
		q.m.TranscodingActiveJobs.Inc()
	}

	q.wg.Add(1)
	go func() {
		defer q.wg.Done()
		defer workerCancel()

		q.runWorker(workerCtx, task)

		q.mu.Lock()
		delete(q.activeJobs, task.ID)
		q.mu.Unlock()

		if q.m != nil {
			q.m.TranscodingActiveJobs.Dec()
		}
	}()
}

// runWorker executes the FFmpeg transcoding process for a single task.
// It handles progress parsing, priority setting, process group management,
// and updates the task status in the database on completion/failure/cancellation.
func (q *TranscodeQueue) runWorker(ctx context.Context, task *storage.TranscodeTask) {
	startTime := time.Now()
	success := false
	defer func() {
		if q.completionFn != nil {
			q.completionFn(task, success)
		}
	}()

	// #810: a vanished input means the segment was merged away (or reclaimed)
	// before this sequential-queue task ran — spawning ffmpeg into an instant
	// failure produced a 254-storm on flapping cameras. A missing input is a
	// precondition change, not a job failure: cancel quietly.
	if _, err := os.Stat(task.InputPath); os.IsNotExist(err) {
		q.finishTask(ctx, task, "cancelled", 0, "input vanished before task ran (merged away?)")
		queueLogger.Info("transcode input vanished, cancelling",
			"task_id", task.ID, "input", task.InputPath)
		return
	}

	// #848: pace this task's I/O against the process-wide background budget
	// before spawning ffmpeg. A transcode reads the full input and writes an
	// output of roughly the same order, so bill 2× the input size. Fragment-
	// storm days (7s flapping-camera segments, one task each, ~1:1 CPU/IO
	// overhead per fragment) measured this traffic outside any budget
	// pushing USB-HDD boxes to ~60% PSI io-some. The wait shares the job
	// context, so a JobTimeout expiry mid-wait cancels the task.
	if fi, err := os.Stat(task.InputPath); err == nil && fi.Size() > 0 {
		if werr := waitTranscodeIOBudget(ctx, fi.Size()*2); werr != nil {
			// The worker ctx died (shutdown or job timeout) mid-wait — use a
			// live context for the final status write, matching the ffmpeg
			// error paths below.
			q.finishTask(context.Background(), task, "cancelled", 0, fmt.Sprintf("I/O budget wait interrupted: %v", werr))
			queueLogger.Info("transcode cancelled while waiting for I/O budget",
				"task_id", task.ID, "input", task.InputPath, "error", werr)
			return
		}
	}

	// Convert storage task to transcoding options with default preset
	opts := q.taskToOptions(task, "")

	// Build FFmpeg command
	args, err := BuildFFmpegCommand(opts, *q.caps)
	if err != nil {
		q.finishTask(ctx, task, "failed", 0, fmt.Sprintf("command build failed: %v", err))
		return
	}

	// Resolve FFmpeg binary path
	ffmpegPath := q.config.FFmpegPath
	if ffmpegPath == "" {
		ffmpegPath = q.caps.FFmpegPath
	}
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}

	cmd := exec.CommandContext(ctx, ffmpegPath, args...)

	// Persist the exact command line BEFORE starting (#1399): a hung or
	// failing task then carries its own command in the task record, and the
	// error column gets the stderr tail on failure — no more hand-gathered
	// diagnostics. Written on a live context: this is a diagnostic, not
	// lifecycle state.
	if err := storage.RetryOnBusy(context.Background(), func() error {
		return q.store.SetTaskCommand(context.Background(), task.ID, ffmpegPath+" "+strings.Join(args, " "))
	}); err != nil {
		queueLogger.Warn("failed to persist task command", "task_id", task.ID, "error", err)
	}

	// Process group for clean kill — prevents orphaned FFmpeg on RPi
	procctl.SetProcessGroup(cmd)

	// Capture stderr for progress parsing
	stderr, err := cmd.StderrPipe()
	if err != nil {
		q.finishTask(ctx, task, "failed", 0, fmt.Sprintf("stderr pipe failed: %v", err))
		return
	}

	if err := cmd.Start(); err != nil {
		q.finishTask(ctx, task, "failed", 0, fmt.Sprintf("ffmpeg start failed: %v", err))
		return
	}

	// Set low priority (nice 10) — don't starve recording pipeline
	pid := cmd.Process.Pid
	if err := procctl.LowerPriority(pid); err != nil {
		queueLogger.Warn("failed to set process priority", "pid", pid, "error", err)
	}

	// Parse progress from stderr; the ring keeps the last lines so a failure
	// can persist the real FFmpeg error instead of a bare "exit status 1".
	tail := newStderrRing(16, 240)
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		q.parseProgress(ctx, task.ID, stderr, opts, tail)
	}()

	// Wait for FFmpeg to finish
	waitErr := cmd.Wait()

	// Wait for progress parser to finish
	<-progressDone

	// Determine final status
	select {
	case <-ctx.Done():
		// Context cancelled or timed out — kill process group
		killProcessGroup(cmd)
		if ctx.Err() == context.DeadlineExceeded {
			timeoutMsg := fmt.Sprintf("transcode job timed out after %s", q.config.JobTimeout)
			q.finishTask(context.Background(), task, "failed", 0, timeoutMsg)
			queueLogger.Warn("task timed out", "task_id", task.ID, "timeout", q.config.JobTimeout)
		} else {
			q.finishTask(context.Background(), task, "cancelled", 0, "")
			queueLogger.Info("task cancelled", "task_id", task.ID)
		}
		q.removeOutput(task.OutputPath)
		return
	default:
	}
	if waitErr != nil {
		// Check if it was cancelled/timed out (context error vs ffmpeg error)
		if ctx.Err() == context.DeadlineExceeded {
			timeoutMsg := fmt.Sprintf("transcode job timed out after %s", q.config.JobTimeout)
			q.finishTask(context.Background(), task, "failed", 0, timeoutMsg)
			q.removeOutput(task.OutputPath)
			return
		}
		if ctx.Err() != nil {
			q.finishTask(context.Background(), task, "cancelled", 0, "")
			q.removeOutput(task.OutputPath)
			return
		}
		errMsg := waitErr.Error()
		if t := tail.Tail(); t != "" {
			// Surface the real FFmpeg error (#1399): "exit status 1" alone
			// made every failure undiagnosable — the JSL user's tasks failed
			// at encoder init and the only visible clue was the exit code.
			errMsg += "\nffmpeg stderr (tail):\n" + t
		}
		if len(errMsg) > 2000 {
			errMsg = errMsg[:2000]
		}
		q.finishTask(context.Background(), task, "failed", 0, errMsg)
		queueLogger.Warn("task failed", "task_id", task.ID, "error", waitErr)
		q.removeOutput(task.OutputPath)
		return
	}

	success = true
	// Success
	duration := time.Since(startTime)
	q.finishTask(context.Background(), task, "completed", 1.0, "")
	queueLogger.Info(
		"task completed",
		"task_id", task.ID,
		"duration", duration,
	)

	// Update metrics
	if q.m != nil {
		codecFrom := task.InputFormat
		codecTo := task.OutputFormat
		encoderName, crfLabel := q.resolveMetricLabels(task)
		q.m.TranscodingJobsTotal.WithLabelValues(codecFrom, codecTo, encoderName, crfLabel, "completed").Inc()
		q.m.TranscodingDurationSeconds.WithLabelValues(codecFrom, codecTo, encoderName).Observe(duration.Seconds())

		// Track bytes processed (input file size)
		if info, err := os.Stat(task.InputPath); err == nil {
			q.m.TranscodingBytesProcessed.Add(float64(info.Size()))
		}
	}

	// Optionally replace original with transcoded file
	if q.config.ReplaceOriginal {
		q.replaceOriginal(task)
	}
}

// finishTask updates the task status in the database.
// Uses a separate context (typically Background) so cancelled tasks still get their final status written.
func (q *TranscodeQueue) finishTask(ctx context.Context, task *storage.TranscodeTask, status string, progress float64, errMsg string) {
	if err := storage.RetryOnBusy(ctx, func() error {
		return q.store.UpdateTaskStatus(ctx, task.ID, status, progress, errMsg)
	}); err != nil {
		queueLogger.Warn("failed to update task status", "task_id", task.ID, "error", err)
	}

	// Record failed metrics
	if q.m != nil && status == "failed" {
		codecFrom := task.InputFormat
		codecTo := task.OutputFormat
		encoderName, crfLabel := q.resolveMetricLabels(task)
		q.m.TranscodingJobsTotal.WithLabelValues(codecFrom, codecTo, encoderName, crfLabel, "failed").Inc()
	} else if q.m != nil && status == "cancelled" {
		codecFrom := task.InputFormat
		codecTo := task.OutputFormat
		encoderName, crfLabel := q.resolveMetricLabels(task)
		q.m.TranscodingJobsTotal.WithLabelValues(codecFrom, codecTo, encoderName, crfLabel, "cancelled").Inc()
	}
}

// resolveMetricLabels returns the encoder name and CRF label for Prometheus metrics.
func (q *TranscodeQueue) resolveMetricLabels(task *storage.TranscodeTask) (encoder string, crf string) {
	var caps HardwareCapabilities
	if q.caps != nil {
		caps = *q.caps
	}
	opts := TranscodeOptions{
		InputCodec:  task.InputFormat,
		OutputCodec: task.OutputFormat,
		CRF:         task.CRF,
	}
	encoder = resolveEncoder(opts, caps)
	crfVal := resolveEffectiveCRF(opts, caps)
	if crfVal < 0 {
		crf = "hw"
	} else {
		crf = strconv.Itoa(crfVal)
	}
	return encoder, crf
}

// removeOutput removes a partial FFmpeg output file when a task fails or is cancelled.
// Non-existent files are silently ignored.
func (q *TranscodeQueue) removeOutput(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		queueLogger.Warn("failed to remove partial transcode output",
			"path", path, "error", err)
	}
}

// parseProgress reads FFmpeg stderr line by line and updates task progress.
// Every line is also fed to tail so a failed task can persist the real error.
func (q *TranscodeQueue) parseProgress(ctx context.Context, taskID int64, stderr interface{ Read([]byte) (int, error) }, opts TranscodeOptions, tail *stderrRing) {
	// Estimate total duration from input — if unknown, skip progress
	totalDuration := 0.0
	if info, err := GetMediaInfo(q.config.FFprobePath, opts.InputPath); err == nil {
		totalDuration = info.Duration
	}

	var lastProgressUpdate time.Time

	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
		}

		line := scanner.Text()
		tail.Add(line)
		matches := progressRegex.FindStringSubmatch(line)
		if len(matches) < 4 {
			continue
		}

		hours, _ := strconv.ParseFloat(matches[1], 64)
		minutes, _ := strconv.ParseFloat(matches[2], 64)
		seconds, _ := strconv.ParseFloat(matches[3], 64)
		elapsed := hours*3600 + minutes*60 + seconds

		var progress float64
		if totalDuration > 0 {
			progress = elapsed / totalDuration
			if progress > 0.99 {
				progress = 0.99
			}
		} else {
			progress = 0 // unknown duration
		}

		// Throttle DB writes — only update if enough time has passed
		if time.Since(lastProgressUpdate) < progressUpdateInterval {
			continue
		}

		if err := storage.RetryOnBusy(ctx, func() error {
			return q.store.UpdateTaskStatus(ctx, taskID, "running", progress, "")
		}); err != nil {
			queueLogger.Warn("failed to update progress", "task_id", taskID, "error", err)
		}
		lastProgressUpdate = time.Now()
	}
}

// taskToOptions converts a storage.TranscodeTask to TranscodeOptions for FFmpeg command building.
// preset specifies the encoding preset ("ultrafast", "faster", "medium", etc.);
// if empty, defaults to "ultrafast" (best performance on low-power devices like RPi).
func (q *TranscodeQueue) taskToOptions(task *storage.TranscodeTask, preset string) TranscodeOptions {
	if preset == "" {
		preset = "ultrafast"
	}
	framerate := task.Framerate
	if framerate <= 0 {
		framerate = 25
	}
	return TranscodeOptions{
		InputPath:  task.InputPath,
		OutputPath: task.OutputPath,
		InputCodec: task.InputFormat,
		OutputCodec: func() string {
			switch task.OutputFormat {
			case "h264", "h265":
				return task.OutputFormat
			default:
				return "h264" // safe default
			}
		}(),
		Framerate: framerate,
		Preset:    preset,
		Bitrate:   task.Bitrate,
		CRF:       task.CRF,
	}
}

// replaceOriginal replaces the source file with the transcoded output using
// an atomic temp-rename pattern that never loses data on crash.
// After successful file replacement, updates the recording format in the DB.
// Errors are logged but not propagated — this is best-effort.
func (q *TranscodeQueue) replaceOriginal(task *storage.TranscodeTask) {
	if task.OutputPath == "" || task.InputPath == "" {
		return
	}

	// Verify output exists
	if _, err := os.Stat(task.OutputPath); err != nil {
		queueLogger.Warn("cannot replace original: output file missing", "task_id", task.ID, "error", err)
		return
	}

	// Step 1: Move output to temp (same dir as input for same-filesystem rename)
	inputDir := filepath.Dir(task.InputPath)
	tmpPath := filepath.Join(inputDir, ".mibee-replace-tmp-"+filepath.Base(task.OutputPath))
	if err := atomicRename(task.OutputPath, tmpPath); err != nil {
		queueLogger.Warn("failed to move output to temp", "task_id", task.ID, "error", err)
		return
	}

	// Step 2: Move original to backup
	// Clear any stale backup from a prior failed attempt first (rename to an
	// existing target fails with "file exists" on most filesystems).
	backupPath := filepath.Join(inputDir, ".mibee-replace-bak-"+filepath.Base(task.InputPath))
	_ = os.RemoveAll(backupPath) // best-effort; ignore errors (may not exist)
	if err := atomicRename(task.InputPath, backupPath); err != nil {
		// Restore: move temp back to output
		if restoreErr := atomicRename(tmpPath, task.OutputPath); restoreErr != nil {
			queueLogger.Error("failed to restore output after backup failure", "task_id", task.ID, "error", restoreErr)
		}
		queueLogger.Warn("failed to move original to backup", "task_id", task.ID, "error", err)
		return
	}

	// Step 3: Move temp to input path (final position — the commit point)
	if err := atomicRename(tmpPath, task.InputPath); err != nil {
		// Critical: either restore original or restore temp
		if restoreErr := atomicRename(backupPath, task.InputPath); restoreErr != nil {
			queueLogger.Error("CRITICAL: failed to restore original after commit failure", "task_id", task.ID, "backup", backupPath, "temp", tmpPath, "error", restoreErr)
		} else if restoreErr := atomicRename(tmpPath, task.OutputPath); restoreErr != nil {
			// Original restored, but temp is orphaned — log for manual cleanup
			queueLogger.Warn("orphaned temp file after restore", "task_id", task.ID, "path", tmpPath, "error", restoreErr)
		}
		queueLogger.Warn("failed to move transcoded to input path", "task_id", task.ID, "error", err)
		return
	}

	// Step 4: Remove backup (original is gone, new file is in place).
	// Use RemoveAll because MJPEG recordings are directories (JPEG frame
	// sequences) — os.Remove only handles empty dirs or single files.
	if err := os.RemoveAll(backupPath); err != nil && !os.IsNotExist(err) {
		queueLogger.Warn("failed to remove backup file", "task_id", task.ID, "path", backupPath, "error", err)
	}

	// Step 5: Update recording format in DB
	if task.RecordingID != "" && task.OutputFormat != "" {
		if err := q.store.UpdateRecordingFormat(context.Background(), task.RecordingID, task.OutputFormat); err != nil {
			queueLogger.Warn("failed to update recording format in DB", "task_id", task.ID, "recording_id", task.RecordingID, "error", err)
		}
	}

	queueLogger.Info("replaced original with transcoded file", "task_id", task.ID, "path", task.InputPath, "format", task.OutputFormat)
}

// atomicRename renames src to dst. If the rename fails with EXDEV (cross-device),
// falls back to io.Copy with a 1MB buffer followed by os.Remove of src.
func atomicRename(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}

	// Cross-device link — fall back to copy + remove
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}

	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("exdev fallback: open src: %w", err)
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("exdev fallback: create dst: %w", err)
	}
	defer dstFile.Close()

	buf := make([]byte, 1024*1024) // 1MB buffer per AGENTS.md
	if _, err := io.CopyBuffer(dstFile, srcFile, buf); err != nil {
		os.Remove(dst)
		return fmt.Errorf("exdev fallback: copy: %w", err)
	}

	// Sync to ensure data is on disk before we remove the source
	if err := dstFile.Sync(); err != nil {
		queueLogger.Warn("exdev fallback: sync failed", "dst", dst, "error", err)
	}

	// Close before remove (Windows compat)
	srcFile.Close()
	dstFile.Close()

	if err := os.Remove(src); err != nil {
		queueLogger.Warn("exdev fallback: failed to remove src after copy", "src", src, "error", err)
	}

	return nil
}

// isMJPEGInputTask returns true if the input format is MJPEG or JPEG.
func isMJPEGInputTask(format string) bool {
	return format == "mjpeg" || format == "jpeg"
}

var progressRegex = regexp.MustCompile(`time=(\d+):(\d+):(\d+\.\d+)`)

// killProcessGroup terminates FFmpeg and any child processes it spawned.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if err := procctl.KillProcessGroup(cmd); err != nil {
		queueLogger.Warn("failed to kill ffmpeg process group", "pid", cmd.Process.Pid, "error", err)
	}
}

// stderrRing keeps the last N stderr lines (each length-capped) so a failed
// task can persist the actual FFmpeg error instead of a bare "exit status 1"
// (#1399 — every VAAPI failure on JSL showed nothing but the exit code).
type stderrRing struct {
	mu    sync.Mutex
	lines []string
	cap   int
	maxLn int
}

func newStderrRing(n, maxLineLen int) *stderrRing {
	return &stderrRing{cap: n, maxLn: maxLineLen}
}

// Add retains one line; empty lines are dropped, long ones truncated.
func (r *stderrRing) Add(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if len(line) > r.maxLn {
		line = line[:r.maxLn]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) >= r.cap {
		r.lines = r.lines[1:]
	}
	r.lines = append(r.lines, line)
}

// Tail returns the retained lines joined by newline; "" when nothing was captured.
func (r *stderrRing) Tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n")
}
