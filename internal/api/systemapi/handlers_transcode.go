package systemapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/httpx"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/transcoding"
	"github.com/go-chi/chi/v5"
)

// TranscodeDownloader is the interface the API layer uses to interact with
// the FFmpeg downloader. This decouples handlers from the concrete type
// and makes testing straightforward.
type TranscodeDownloader interface {
	FFmpegPath() string
	GetFFmpegStatus() transcoding.DownloadStatus
	DownloadFFmpeg(ctx context.Context) error
}

// TranscodeManagerAPI is the interface the API layer uses to interact with
// the transcoding manager. This decouples handlers from the concrete type.
type TranscodeManagerAPI interface {
	GetStatus() transcoding.ManagerStatus
	Queue() transcoding.QueueAPI
	// ApplyRuntimeConfig hot-applies the worker budget / per-job timeout
	// (settings PUT hook). Nil-safe at the call site.
	ApplyRuntimeConfig(maxWorkers int, jobTimeout time.Duration)
	// Reprobe re-runs the hardware probe and hot-swaps the fresh result into
	// the running queue (#85 Phase 2 — the settings "re-probe" button).
	Reprobe() *transcoding.HardwareCapabilities
}

// --- Self-check endpoint ---

// handleTranscodingCheck handles GET /api/transcoding/check.
// Returns hardware probe data and FFmpeg availability.
// When FFmpeg was downloaded after startup (probe cached "not installed"),
// re-probes with the downloader's FFmpeg path to get fresh results.
func (s *server) handleTranscodingCheck(w http.ResponseWriter, r *http.Request) {
	// Let probe auto-detect FFmpeg via PATH — do NOT pass downloader's custom path
	// because probeHardware() only does LookPath when ffmpegPath is empty.
	ffmpegPath := ""
	if s.deps.Config != nil && s.deps.Config.Transcoding.FFmpegPath != "" {
		ffmpegPath = s.deps.Config.Transcoding.FFmpegPath
	}

	caps := transcoding.ProbeHardwareCapabilities(ffmpegPath)

	var ffmpegStatus string
	if s.deps.Downloader != nil {
		status := s.deps.Downloader.GetFFmpegStatus()
		ffmpegStatus = status.Status

		// If downloader reports FFmpeg available but cached probe says no,
		// the binary was downloaded after startup. Re-probe with the downloader's path.
		if status.Status == "available" && !caps.FFmpegAvailable {
			caps = transcoding.ProbeHardwareCapabilitiesExplicit(s.deps.Downloader.FFmpegPath())
		}
	} else if caps.FFmpegAvailable {
		ffmpegStatus = "available"
	} else {
		ffmpegStatus = "not_installed"
	}

	// Build response — omit sensitive fields (FFmpegPath)
	resp := s.transcodeCheckPayload(caps, ffmpegStatus)

	writeJSON(w, http.StatusOK, resp)
}

// transcodeCheckPayload builds the shared self-check response shape used by
// GET /api/transcoding/check and POST /api/transcoding/reprobe.
func (s *server) transcodeCheckPayload(caps *transcoding.HardwareCapabilities, ffmpegStatus string) map[string]any {
	return map[string]any{
		"supported":     caps.FFmpegAvailable,
		"ffmpeg_status": ffmpegStatus,
		"encoders": map[string]string{
			"h264": caps.H264Encoder,
			"h265": caps.H265Encoder,
		},
		"decoders": map[string]string{
			"h264": caps.H264Decoder,
			"h265": caps.H265Decoder,
		},
		"warnings":          s.transcodeWarnings(caps),
		"max_concurrent":    caps.MaxConcurrentStreams,
		"estimated_fps":     caps.EstimatedFPS,
		"total_cores":       caps.TotalCores,
		"total_memory_mb":   caps.TotalMemoryMB,
		"h264_encoder_type": string(caps.H264EncoderType),
		"h265_encoder_type": string(caps.H265EncoderType),
		"h264_decoder_type": string(caps.H264DecoderType),
		"h265_decoder_type": string(caps.H265DecoderType),
		"max_encode_width":  caps.MaxEncodeWidth,
		"max_encode_height": caps.MaxEncodeHeight,
		"devices":           caps.Devices,
		// Probe-validated pipeline detail (#1399): the settings card shows the
		// selected combination instead of a bare green check, and `notes`
		// explains any fallback (e.g. "VAAPI listed but both entrypoints
		// failed a real encode test — falling back").
		"h264_pipeline":  string(caps.H264Pipeline),
		"h265_pipeline":  string(caps.H265Pipeline),
		"h264_low_power": caps.H264LowPower,
		"h265_low_power": caps.H265LowPower,
		"notes":          caps.Notes,
	}
}

// handleTranscodingReprobe handles POST /api/transcoding/reprobe.
// Re-runs the hardware capability probe and hot-swaps the fresh result into
// the running manager/queue (#85 Phase 2) — subsequent tasks build commands
// from the new capabilities without a restart; the queue's runtime hw→sw
// fallback markers are cleared (the operator re-probing changed something on
// purpose). Returns the same payload shape as GET /api/transcoding/check.
func (s *server) handleTranscodingReprobe(w http.ResponseWriter, r *http.Request) {
	tm := s.transcodeMgr()
	if tm == nil {
		WriteError(w, http.StatusServiceUnavailable, "transcoding is not enabled")
		return
	}

	caps := tm.Reprobe()

	ffmpegStatus := "available"
	if caps != nil && !caps.FFmpegAvailable {
		ffmpegStatus = "not_installed"
	}

	writeJSON(w, http.StatusOK, s.transcodeCheckPayload(caps, ffmpegStatus))
}

// transcodeWarnings returns human-readable warnings about transcoding limitations.
func (s *server) transcodeWarnings(caps *transcoding.HardwareCapabilities) []string {
	var warnings []string

	if !caps.FFmpegAvailable {
		warnings = append(warnings, "FFmpeg is not installed — transcoding unavailable")
	}
	if caps.EstimatedFPS < 5.0 && caps.FFmpegAvailable {
		warnings = append(warnings, "Low estimated FPS — transcoding may be too slow for real-time use")
	}
	if caps.TotalMemoryMB > 0 && caps.TotalMemoryMB < 512 {
		warnings = append(warnings, "Low memory (<512 MB) — transcoding may cause system instability")
	}

	// ARM decoder warnings
	if caps.Arch == "arm64" || caps.Arch == "arm" {
		if caps.H265Decoder == "" {
			warnings = append(warnings, "No hardware H.265 decoder — H.265 input transcoding will be unavailable")
		}
		if caps.H264Decoder == "" {
			warnings = append(warnings, "No hardware H.264 decoder — H.264 input transcoding will be unavailable")
		}
	}

	return warnings
}

// --- FFmpeg status endpoint ---

// handleFFmpegStatus handles GET /api/transcoding/ffmpeg/status.
// Returns the current FFmpeg download/availability status.
// Does NOT expose the binary path (security).
func (s *server) handleFFmpegStatus(w http.ResponseWriter, r *http.Request) {
	if s.deps.Downloader == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":            "not_installed",
			"version":           "",
			"download_progress": 0,
		})
		return
	}

	status := s.deps.Downloader.GetFFmpegStatus()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            status.Status,
		"version":           status.Version,
		"download_progress": status.Progress,
	})
}

// --- FFmpeg download endpoint ---

// handleFFmpegDownload handles POST /api/transcoding/ffmpeg/download.
// Idempotent: if already downloading → returns current status; if available → returns 200.
// Starts download in background goroutine, returns 202 Accepted.
func (s *server) handleFFmpegDownload(w http.ResponseWriter, r *http.Request) {
	if s.deps.Downloader == nil {
		WriteError(w, http.StatusServiceUnavailable, "FFmpeg downloader not available")
		return
	}

	status := s.deps.Downloader.GetFFmpegStatus()

	switch status.Status {
	case "available":
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "available",
			"version": status.Version,
		})
		return
	case "downloading":
		writeJSON(w, http.StatusOK, map[string]any{
			"status":            "downloading",
			"download_progress": status.Progress,
		})
		return
	}

	go func() {
		if err := s.deps.Downloader.DownloadFFmpeg(context.Background()); err != nil {
			logger.Warn("FFmpeg download failed", "error", err)
		}
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":            "downloading",
		"download_progress": 0,
	})
}

// --- FFmpeg download retry endpoint ---

// handleFFmpegDownloadRetry handles POST /api/transcoding/ffmpeg/download/retry.
// Only works if status is "failed". Returns 409 Conflict otherwise.
func (s *server) handleFFmpegDownloadRetry(w http.ResponseWriter, r *http.Request) {
	if s.deps.Downloader == nil {
		WriteError(w, http.StatusServiceUnavailable, "FFmpeg downloader not available")
		return
	}

	status := s.deps.Downloader.GetFFmpegStatus()

	switch status.Status {
	case "available":
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "available",
			"version": status.Version,
		})
		return
	case "downloading":
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "download already in progress",
			"status": "downloading",
		})
		return
	case "failed":
		// Allowed to retry
	default:
		// "not_installed" or unknown — also allow retry
	}

	go func() {
		if err := s.deps.Downloader.DownloadFFmpeg(context.Background()); err != nil {
			logger.Warn("FFmpeg download retry failed", "error", err)
		}
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":            "downloading",
		"download_progress": 0,
	})
}

// --- Transcoding status endpoint ---

// handleTranscodingStatus handles GET /api/transcoding/status.
// Returns the overall transcoding subsystem status: enabled, hardware, queue state.
func (s *server) handleTranscodingStatus(w http.ResponseWriter, r *http.Request) {
	tm := s.transcodeMgr()
	if tm == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":         false,
			"disabled_reason": transcoding.GetDisabledReason(),
			"hardware":        nil,
			"queue_length":    0,
			"active_jobs":     0,
			"recent_results":  []any{},
		})
		return
	}

	status := tm.GetStatus()
	writeJSON(w, http.StatusOK, status)
}

// --- Transcoding tasks list endpoint ---

// handleTranscodingTasksList handles GET /api/transcoding/tasks.
// Returns paginated transcode tasks with optional filters.
func (s *server) handleTranscodingTasksList(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	filter := storage.TranscodeTaskFilter{
		Status:   r.URL.Query().Get("status"),
		CameraID: r.URL.Query().Get("camera_id"),
	}

	filter.Limit, filter.Offset = httpx.ParsePagination(r, 0, 0)
	// When offset is not supplied, support page-based pagination (1-indexed):
	// offset = (page - 1) * limit, with a default limit of 50.
	if r.URL.Query().Get("offset") == "" {
		if pageStr := r.URL.Query().Get("page"); pageStr != "" {
			if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
				if filter.Limit <= 0 {
					filter.Limit = 50
				}
				filter.Offset = (p - 1) * filter.Limit
			}
		}
	}

	tasks, total, err := s.deps.DB.ListTranscodeTasks(r.Context(), filter)
	if err != nil {
		logger.Warn("failed to list transcode tasks", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to list tasks")
		return
	}

	if tasks == nil {
		tasks = []storage.TranscodeTask{}
	}

	page := 1
	if filter.Limit > 0 {
		page = (filter.Offset / filter.Limit) + 1
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":  tasks,
		"total":  total,
		"limit":  filter.Limit,
		"offset": filter.Offset,
		"page":   page,
	})
}

// --- Transcoding task create endpoint ---

// handleTranscodingTaskCreate handles POST /api/transcoding/tasks.
// Manually enqueue a transcode task. Validates recording exists and camera has transcoding enabled.
func (s *server) handleTranscodingTaskCreate(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	var body struct {
		CameraID    string `json:"camera_id"`
		RecordingID string `json:"recording_id"`
		TargetCodec string `json:"target_codec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if body.CameraID == "" {
		WriteError(w, http.StatusBadRequest, "camera_id is required")
		return
	}
	if body.RecordingID == "" {
		WriteError(w, http.StatusBadRequest, "recording_id is required")
		return
	}
	if body.TargetCodec == "" {
		body.TargetCodec = "h264"
	}

	if body.TargetCodec != "h264" && body.TargetCodec != "h265" {
		WriteError(w, http.StatusBadRequest, "target_codec must be h264 or h265")
		return
	}

	// Manual creation is an explicit user action ("transcode this recording
	// so I can watch it") and is NOT gated on the camera's auto-transcode
	// config (#1399 UX decision): the per-camera enabled flag governs which
	// NEW recordings get transcoded automatically, and a resource-preference
	// must not veto a one-off playback request. The global switch still gates
	// — no queue means no tasks at all (503). The bulk backfill endpoint
	// KEEPS its per-camera gate: retroactively transcoding every recording
	// IS the auto-transcode policy applied to history.
	tm := s.transcodeMgr()
	if tm == nil || tm.Queue() == nil {
		WriteError(w, http.StatusServiceUnavailable, "transcoding is not enabled")
		return
	}

	rec, err := s.deps.DB.GetRecording(r.Context(), body.RecordingID)
	if err != nil {
		logger.Warn("failed to get recording", "error", err, "recording_id", body.RecordingID)
		WriteError(w, http.StatusInternalServerError, "failed to get recording")
		return
	}
	if rec == nil {
		WriteError(w, http.StatusNotFound, "recording not found")
		return
	}

	ext := ".mp4"
	outputPath := rec.FilePath + ".transcoded" + ext
	now := time.Now().UTC().Format(storage.TimeLayout)
	task := &storage.TranscodeTask{
		CameraID:     body.CameraID,
		RecordingID:  body.RecordingID,
		InputPath:    rec.FilePath,
		InputFormat:  string(rec.Format),
		OutputPath:   outputPath,
		OutputFormat: body.TargetCodec,
		CreatedAt:    now,
	}

	if err := tm.Queue().Enqueue(r.Context(), task); err != nil {
		logger.Warn("failed to enqueue transcode task", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to enqueue task")
		return
	}

	writeJSON(w, http.StatusCreated, task)
}

// --- Transcoding task cancel endpoint ---

// handleTranscodingTaskCancel handles DELETE /api/transcoding/tasks/{id}.
// Cancels a pending or running task. Returns 409 for completed/failed/cancelled tasks.
func (s *server) handleTranscodingTaskCancel(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	task, err := s.deps.DB.GetTaskByID(r.Context(), id)
	if err != nil {
		logger.Warn("failed to get transcode task", "error", err, "task_id", id)
		WriteError(w, http.StatusInternalServerError, "failed to get task")
		return
	}
	if task == nil {
		WriteError(w, http.StatusNotFound, "task not found")
		return
	}

	// Only pending or running tasks can be cancelled
	switch task.Status {
	case "completed":
		WriteError(w, http.StatusConflict, "cannot cancel completed task")
		return
	case "failed":
		WriteError(w, http.StatusConflict, "cannot cancel failed task")
		return
	case "cancelled":
		WriteError(w, http.StatusConflict, "task already cancelled")
		return
	}

	// Cancel via queue (kills FFmpeg process if running) then update DB
	if tm := s.transcodeMgr(); tm != nil && tm.Queue() != nil {
		if err := tm.Queue().CancelTask(r.Context(), id); err != nil {
			logger.Warn("failed to cancel transcode task", "error", err, "task_id", id)
			WriteError(w, http.StatusInternalServerError, "failed to cancel task")
			return
		}
	} else {
		// No queue manager — cancel in DB directly
		if err := s.deps.DB.CancelTask(r.Context(), id); err != nil {
			logger.Warn("failed to cancel transcode task in DB", "error", err, "task_id", id)
			WriteError(w, http.StatusInternalServerError, "failed to cancel task")
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":     id,
		"status": "cancelled",
	})
}

// handleTranscodingTaskRetry handles POST /api/transcoding/tasks/{id}/retry.
// Creates a new pending transcoding task from a failed task.
func (s *server) handleTranscodingTaskRetry(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}
	tm := s.transcodeMgr()
	if tm == nil || tm.Queue() == nil {
		WriteError(w, http.StatusServiceUnavailable, "transcoding is not enabled")
		return
	}

	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	task, err := s.deps.DB.GetTaskByID(r.Context(), id)
	if err != nil {
		logger.Warn("failed to get transcode task", "error", err, "task_id", id)
		WriteError(w, http.StatusInternalServerError, "failed to get task")
		return
	}
	if task == nil {
		WriteError(w, http.StatusNotFound, "task not found")
		return
	}

	// Only failed tasks can be retried
	if task.Status != "failed" {
		WriteError(w, http.StatusConflict, "can only retry failed tasks")
		return
	}

	// Build new pending task from the failed task's parameters
	now := time.Now().UTC().Format(storage.TimeLayout)
	newTask := &storage.TranscodeTask{
		CameraID:        task.CameraID,
		RecordingID:     task.RecordingID,
		InputPath:       task.InputPath,
		InputFormat:     task.InputFormat,
		OutputPath:      task.OutputPath,
		OutputFormat:    task.OutputFormat,
		OriginalDeleted: true,
		Framerate:       task.Framerate,
		CreatedAt:       now,
	}

	if err := tm.Queue().Enqueue(r.Context(), newTask); err != nil {
		logger.Warn("failed to enqueue retry transcode task", "error", err, "task_id", id)
		WriteError(w, http.StatusInternalServerError, "failed to enqueue retry task")
		return
	}

	writeJSON(w, http.StatusCreated, newTask)
}

// handleTranscodingBackfill handles POST /api/transcoding/backfill.
// Enqueues all untranscoded recordings for a camera into the transcode queue.
func (s *server) handleTranscodingBackfill(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	cameraID := r.URL.Query().Get("camera_id")
	if cameraID == "" {
		WriteError(w, http.StatusBadRequest, "camera_id is required")
		return
	}

	// Same precedence as task create: user-actionable config state (400,
	// naming the setting) before the wiring check (503).
	if s.deps.Config != nil {
		cameraFound := false
		for _, cam := range s.deps.Config.Cameras {
			if cam.ID == cameraID {
				cameraFound = true
				break
			}
		}
		if !cameraFound {
			WriteError(w, http.StatusBadRequest, "camera "+cameraID+" not found")
			return
		}

		camConfig := s.deps.Config.ResolveTranscodingConfig(cameraID)
		if !camConfig.Enabled {
			WriteError(w, http.StatusBadRequest, "transcoding is not enabled for camera "+cameraID+
				" — enable it in Settings → Transcoding, or per-camera in the camera's edit form, then retry")
			return
		}
	}
	if tm := s.transcodeMgr(); tm == nil || tm.Queue() == nil {
		WriteError(w, http.StatusServiceUnavailable, "transcoding is not enabled")
		return
	}

	// Get target codec (default h264)
	targetCodec := "h264"
	if s.deps.Config != nil {
		camConfig := s.deps.Config.ResolveTranscodingConfig(cameraID)
		if camConfig.TargetCodec != "" {
			targetCodec = camConfig.TargetCodec
		}
	}

	allRecordings, err := s.deps.DB.ListRecordings(r.Context(), model.RecordingFilter{
		CameraID: cameraID,
	})
	if err != nil {
		logger.Warn("failed to list recordings", "error", err, "camera_id", cameraID)
		WriteError(w, http.StatusInternalServerError, "failed to list recordings")
		return
	}

	recordings, err := s.deps.DB.ListRecordingsWithoutTranscode(r.Context(), cameraID)
	if err != nil {
		logger.Warn("failed to list recordings without transcode", "error", err, "camera_id", cameraID)
		WriteError(w, http.StatusInternalServerError, "failed to list recordings")
		return
	}

	// Collect all recordings without an existing transcode task
	tasks := make([]storage.TranscodeTask, 0, len(recordings))
	for _, rec := range recordings {
		// Skip formats that are already browser-playable and don't need transcoding.
		// Transcoding AVI/MJPEG/JPEG is unnecessary (WebSocket playback handles them)
		// and harmful (would replace the original and break the playback path).
		if rec.Format == model.FormatAVI || rec.Format == model.FormatMJPEG || string(rec.Format) == "jpeg" {
			continue
		}
		outputPath := rec.FilePath + ".transcoded.mp4"
		now := time.Now().UTC().Format(storage.TimeLayout)
		tasks = append(tasks, storage.TranscodeTask{
			CameraID:        cameraID,
			RecordingID:     rec.ID,
			InputPath:       rec.FilePath,
			InputFormat:     string(rec.Format),
			OutputPath:      outputPath,
			OutputFormat:    targetCodec,
			OriginalDeleted: true,
			Framerate:       0,
			CreatedAt:       now,
		})
	}

	// Batch enqueue all tasks in a single transaction
	if err := s.deps.DB.EnqueueTasksBatch(r.Context(), tasks); err != nil {
		logger.Warn("failed to enqueue backfill tasks", "error", err, "camera_id", cameraID, "count", len(tasks))
		WriteError(w, http.StatusInternalServerError, "failed to enqueue backfill tasks")
		return
	}
	logger.Info("backfill tasks enqueued", "camera_id", cameraID, "count", len(tasks))

	writeJSON(w, http.StatusOK, map[string]any{
		"enqueued": len(tasks),
		"skipped":  len(allRecordings) - len(tasks),
		"total":    len(allRecordings),
	})
}

// --- Per-camera transcoding config endpoint ---

// handleTranscodingCameraConfigs handles GET /api/transcoding/cameras.
// Returns resolved transcoding config for each camera.
func (s *server) handleTranscodingCameraConfigs(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}

	cameras := s.deps.Config.Cameras
	configs := make([]map[string]any, 0, len(cameras))
	for _, cam := range cameras {
		resolved := s.deps.Config.ResolveTranscodingConfig(cam.ID)
		configs = append(configs, map[string]any{
			"camera_id":    cam.ID,
			"camera_name":  cam.Name,
			"enabled":      resolved.Enabled,
			"target_codec": resolved.TargetCodec,
			"preset":       resolved.Preset,
			"bitrate":      resolved.Bitrate,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"global_enabled": s.deps.Config.Transcoding.Enabled,
		"cameras":        configs,
	})
}

// handleTranscodingRecordingsWithoutTranscode handles GET /api/transcoding/recordings-without-transcode.
// Returns the count of recordings that have not been transcoded for a camera.
func (s *server) handleTranscodingRecordingsWithoutTranscode(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	cameraID := r.URL.Query().Get("camera_id")
	if cameraID == "" {
		WriteError(w, http.StatusBadRequest, "camera_id is required")
		return
	}

	recordings, err := s.deps.DB.ListRecordingsWithoutTranscode(r.Context(), cameraID)
	if err != nil {
		logger.Warn("failed to list recordings without transcode", "error", err, "camera_id", cameraID)
		WriteError(w, http.StatusInternalServerError, "failed to list recordings")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(recordings),
	})
}

// handleTranscodingDiagnostics handles GET /api/transcoding/diagnostics.
// One-click support bundle (#85 P3): everything needed to diagnose hardware
// transcoding problems in a single JSON download — build info, ffmpeg build,
// the probe result (pipeline/entrypoint/notes), the DRI device list, a
// best-effort vainfo, and recent task history with exact commands and error
// output. Admin-only (authed router). Nothing here contains credentials.
func (s *server) handleTranscodingDiagnostics(w http.ResponseWriter, r *http.Request) {
	report := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"go_version":   runtime.Version(),
		"goos":         runtime.GOOS,
		"goarch":       runtime.GOARCH,
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		vcs := map[string]string{}
		for _, kv := range bi.Settings {
			switch kv.Key {
			case "vcs.revision":
				vcs["revision"] = kv.Value
			case "vcs.time":
				vcs["time"] = kv.Value
			case "vcs.modified":
				vcs["modified"] = kv.Value
			}
		}
		report["build"] = map[string]any{"go_version": bi.GoVersion, "vcs": vcs}
	}

	ffmpegPath := ""
	if s.deps.Config != nil {
		ffmpegPath = s.deps.Config.Transcoding.FFmpegPath
		report["ffmpeg_path_configured"] = ffmpegPath != ""
	}
	if ffmpegPath == "" {
		if p, err := exec.LookPath("ffmpeg"); err == nil {
			ffmpegPath = p
		}
	}

	if ffmpegPath != "" {
		if v, err := runCapture(ffmpegPath, []string{"-version"}, 5*time.Second); err == nil {
			report["ffmpeg_version"] = tailOf(v, 600)
		} else {
			report["ffmpeg_version_error"] = err.Error()
		}
		if hw, err := runCapture(ffmpegPath, []string{"-hide_banner", "-hwaccels"}, 5*time.Second); err == nil {
			report["ffmpeg_hwaccels"] = tailOf(hw, 600)
		}
	}

	caps := transcoding.ProbeHardwareCapabilities(ffmpegPath)
	report["probe"] = s.transcodeCheckPayload(caps, "available")

	// DRI render nodes (VAAPI's device gate; empty on Windows/non-Linux).
	if matches, _ := filepath.Glob("/dev/dri/*"); len(matches) > 0 {
		report["dri_devices"] = matches
	}

	// Best-effort vainfo — absent binary or driver just becomes a note.
	if out, err := runCapture("vainfo", nil, 5*time.Second); err == nil {
		report["vainfo"] = tailOf(out, 2000)
	} else {
		report["vainfo_error"] = err.Error()
	}

	if s.deps.DB != nil {
		tasks, _, err := s.deps.DB.ListTranscodeTasks(r.Context(), storage.TranscodeTaskFilter{Limit: 20})
		if err == nil {
			sl := make([]map[string]any, 0, len(tasks))
			for i := range tasks {
				t := &tasks[i]
				sl = append(sl, map[string]any{
					"id": t.ID, "camera_id": t.CameraID, "status": t.Status,
					"input_format": t.InputFormat, "output_format": t.OutputFormat,
					"created_at": t.CreatedAt, "command": t.Command, "error": t.Error.String,
				})
			}
			report["recent_tasks"] = sl
		}
	}

	w.Header().Set("Content-Disposition", `attachment; filename="transcoding-diagnostics.json"`)
	writeJSON(w, http.StatusOK, report)
}

// runCapture runs a short-lived diagnostic command and returns its combined
// output ("" on any failure — the report fields explain the absence).
func runCapture(name string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// tailOf keeps the last maxRunes runes of a diagnostic capture.
func tailOf(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return strings.TrimRight(s, " \n\r\t")
	}
	return string(r[len(r)-maxRunes:])
}
