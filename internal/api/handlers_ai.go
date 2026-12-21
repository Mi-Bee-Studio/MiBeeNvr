package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/event"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/go-chi/chi/v5"
)

// apiMetricsPtr holds the optional metrics instance for AI event tracking.
// Atomic: tests swap it via SetAPIMetrics from a parallel test's cleanup while
// other parallel tests are still serving requests that read it — a plain
// pointer write raced those readers under -race.
var apiMetricsPtr atomic.Pointer[metrics.Metrics]

// SetAPIMetrics injects the Prometheus metrics instance into the API package.
func SetAPIMetrics(m *metrics.Metrics) {
	apiMetricsPtr.Store(m)
}

// currentAPIMetrics snapshots the metrics instance for a single request's
// instrumentation — readers must not touch the global repeatedly (each Load
// may observe a different instance mid-test).
func currentAPIMetrics() *metrics.Metrics {
	return apiMetricsPtr.Load()
}

// handleCreateAIEvent accepts AI detection events from MiBeeVision (POST /api/ai/events).
// Requires API Key authentication (Authorization: Bearer mbv_*).
func (h *Handler) handleCreateAIEvent(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	// Verify API Key authentication
	if !middleware.IsAPIKeyAuthenticated(r.Context()) {
		WriteError(w, http.StatusUnauthorized, "API key required for AI event submission")
		return
	}

	var body struct {
		CameraID       string          `json:"camera_id"`
		RecordingID    string          `json:"recording_id"`
		EventType      string          `json:"event_type"`
		Severity       string          `json:"severity"`
		ZoneName       string          `json:"zone_name"`
		ClassName      string          `json:"class_name"`
		Confidence     float64         `json:"confidence"`
		FrameIdx       int             `json:"frame_idx"`
		FrameTimestamp string          `json:"frame_timestamp"`
		BBox           []float64       `json:"bbox"`
		SnapshotPath   string          `json:"snapshot_path"`
		Metadata       json.RawMessage `json:"metadata"`
		// Optional duration-event bounds (RFC3339). started_at overrides the
		// server receive time stored in created_at; ended_at closes the event
		// (it can also be set later via POST /api/ai/events/{id}/end).
		StartedAt string `json:"started_at"`
		EndedAt   string `json:"ended_at"`
	}

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if body.CameraID == "" || body.EventType == "" {
		WriteError(w, http.StatusBadRequest, "camera_id and event_type are required")
		return
	}

	var startedAt *time.Time
	if body.StartedAt != "" {
		t, err := time.Parse(time.RFC3339Nano, body.StartedAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "started_at must be RFC3339")
			return
		}
		startedAt = &t
	}
	var endedAt string
	if body.EndedAt != "" {
		t, err := time.Parse(time.RFC3339Nano, body.EndedAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "ended_at must be RFC3339")
			return
		}
		// A complete event needs both bounds: comparing against the server's
		// receive time would make the check depend on writer clock skew.
		if startedAt == nil {
			WriteError(w, http.StatusBadRequest, "ended_at requires started_at")
			return
		}
		if t.Before(*startedAt) {
			WriteError(w, http.StatusBadRequest, "ended_at must not be before the event start")
			return
		}
		endedAt = storage.FormatAIEventTime(t)
	}

	severity := body.Severity
	if severity == "" {
		severity = "info"
	}

	// Sub-layer pushes (#514) identify as "<mainRecordingID>#<subStartNano>"
	// so the consumer can dedup every sub segment; events reported against
	// them map back onto the main recording row.
	if i := strings.IndexByte(body.RecordingID, '#'); i >= 0 {
		body.RecordingID = body.RecordingID[:i]
	}

	// Convert bbox to JSON string for storage
	var bboxStr string
	if len(body.BBox) == 4 {
		bboxStr = storage.MarshalBBox([4]float64{body.BBox[0], body.BBox[1], body.BBox[2], body.BBox[3]})
	}

	var metadataStr string
	if len(body.Metadata) > 0 && string(body.Metadata) != "null" {
		metadataStr = string(body.Metadata)
	}

	aiEvent := &storage.AIEvent{
		CameraID:       body.CameraID,
		RecordingID:    body.RecordingID,
		EventType:      body.EventType,
		Severity:       severity,
		ZoneName:       body.ZoneName,
		ClassName:      body.ClassName,
		Confidence:     body.Confidence,
		FrameIdx:       body.FrameIdx,
		FrameTimestamp: body.FrameTimestamp,
		BBox:           bboxStr,
		SnapshotPath:   body.SnapshotPath,
		Metadata:       metadataStr,
		// 写入方实例归因(多 Vision 接入):API Key 名落库,列表按 source 过滤。
		Source:    middleware.APIKeyNameFromContext(r.Context()),
		StartedAt: startedAt,
		EndedAt:   endedAt,
	}

	id, err := h.db.InsertAIEvent(r.Context(), aiEvent)
	if err != nil {
		if m := currentAPIMetrics(); m != nil {
			m.AIEventsErrorsTotal.Inc()
		}
		logger.Error("failed to store AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to store AI event")
		return
	}

	if m := currentAPIMetrics(); m != nil {
		m.AIEventsReceivedTotal.WithLabelValues(body.CameraID, body.EventType).Inc()
	}

	// Publish ai.event.created event for SSE subscribers
	if h.eventBus != nil {
		h.eventBus.Publish(r.Context(), event.TopicAIEventCreated, map[string]interface{}{
			"event_id":   id,
			"camera_id":  body.CameraID,
			"event_type": body.EventType,
			"severity":   severity,
		})
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"status": "stored",
	})
}

// Browser-side AI feedback limits. The in-browser ONNX detector reports one
// event per object appearance (aggregated in the SPA), so these are generous
// guards against a misbehaving tab rather than a throughput budget.
const (
	browserAIEventType        = "object_detected"
	browserAIEventMaxBody     = 16 << 10
	browserAIEventsPerMinute  = 60
	browserAIEventMaxDuration = 5 * time.Minute
	browserAIEventDedupWindow = 2 * time.Second
)

// handleCreateBrowserAIEvent accepts detection events from the in-browser ONNX
// detector running in the monitoring wall (POST /api/ai/events/browser).
//
// Unlike POST /api/ai/events (external MiBeeVision backends authenticated by API
// key), this endpoint serves the SPA's own session-authenticated player. It
// never trusts the writer's identity: the source is forced to
// storage.AIEventSourceBrowser so a browser event can never masquerade as a
// Vision instance, and API-key callers are rejected. Events land as closed
// duration events in the same ai_events table, so list/timeline/stats keep
// working; the UI distinguishes them by the reserved source value.
func (h *Handler) handleCreateBrowserAIEvent(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}
	if middleware.IsAPIKeyAuthenticated(r.Context()) {
		WriteError(w, http.StatusForbidden, "browser endpoint requires a browser session, not an API key")
		return
	}

	var body struct {
		CameraID   string    `json:"camera_id"`
		EventType  string    `json:"event_type"`
		ClassName  string    `json:"class_name"`
		Confidence float64   `json:"confidence"`
		BBox       []float64 `json:"bbox"`
		ZoneName   string    `json:"zone_name"`
		StartedAt  string    `json:"started_at"`
		EndedAt    string    `json:"ended_at"`
		ClientID   string    `json:"client_id"`
		Model      string    `json:"model"`
		Backend    string    `json:"backend"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, browserAIEventMaxBody)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	body.CameraID = strings.TrimSpace(body.CameraID)
	body.ClassName = strings.TrimSpace(body.ClassName)
	body.ZoneName = strings.TrimSpace(body.ZoneName)
	if body.CameraID == "" || body.ClassName == "" {
		WriteError(w, http.StatusBadRequest, "camera_id and class_name are required")
		return
	}
	if len(body.ClassName) > 64 || len(body.ZoneName) > 128 {
		WriteError(w, http.StatusBadRequest, "class_name or zone_name too long")
		return
	}
	// Only object detections come from the browser model; semantic event types
	// (zone_intrusion, line_crossing, …) belong to MiBeeVision's analysis.
	if body.EventType != "" && body.EventType != browserAIEventType {
		WriteError(w, http.StatusBadRequest, "event_type must be "+browserAIEventType)
		return
	}
	if body.Confidence < 0 || body.Confidence > 1 || math.IsNaN(body.Confidence) {
		WriteError(w, http.StatusBadRequest, "confidence must be within [0,1]")
		return
	}

	var bboxStr string
	if len(body.BBox) > 0 {
		if len(body.BBox) != 4 {
			WriteError(w, http.StatusBadRequest, "bbox must have 4 values")
			return
		}
		for _, v := range body.BBox {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				WriteError(w, http.StatusBadRequest, "bbox values must be normalized to [0,1]")
				return
			}
		}
		bboxStr = storage.MarshalBBox([4]float64{body.BBox[0], body.BBox[1], body.BBox[2], body.BBox[3]})
	}

	now := time.Now().UTC()
	startedAt := now
	if body.StartedAt != "" {
		t, err := time.Parse(time.RFC3339Nano, body.StartedAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "started_at must be RFC3339")
			return
		}
		startedAt = t.UTC()
	}
	endedAt := startedAt
	if body.EndedAt != "" {
		t, err := time.Parse(time.RFC3339Nano, body.EndedAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "ended_at must be RFC3339")
			return
		}
		endedAt = t.UTC()
	}
	// Validate the reported span BEFORE clamping: a negative or absurd
	// duration is a client bug, not clock skew.
	if endedAt.Before(startedAt) {
		WriteError(w, http.StatusBadRequest, "ended_at must not be before started_at")
		return
	}
	if endedAt.Sub(startedAt) > browserAIEventMaxDuration {
		WriteError(w, http.StatusBadRequest, "event duration too long")
		return
	}
	// Clamp browser clock skew instead of discarding the event: a future start
	// would hide the row from lists until that time arrives.
	if startedAt.After(now) {
		startedAt = now
	}
	if endedAt.After(now) {
		endedAt = now
	}
	if endedAt.Before(startedAt) {
		endedAt = startedAt
	}

	// Per-camera rate limit: fail open on a DB error (the write below reports
	// the real failure), but stop a runaway tab from flooding the writer.
	if n, err := h.db.CountAIEventsSince(r.Context(), body.CameraID, storage.AIEventSourceBrowser, now.Add(-time.Minute)); err == nil && n >= browserAIEventsPerMinute {
		WriteError(w, http.StatusTooManyRequests, "browser AI event rate limit exceeded")
		return
	}

	meta := map[string]string{}
	for k, v := range map[string]string{"client_id": body.ClientID, "model": body.Model, "backend": body.Backend} {
		if v = strings.TrimSpace(v); v != "" {
			if len(v) > 128 {
				v = v[:128]
			}
			meta[k] = v
		}
	}
	if identity, ok := middleware.IdentityFrom(r.Context()); ok && identity.Username != "" {
		meta["username"] = identity.Username
	}
	var metadataStr string
	if len(meta) > 0 {
		if b, err := json.Marshal(meta); err == nil {
			metadataStr = string(b)
		}
	}

	aiEvent := &storage.AIEvent{
		CameraID:   body.CameraID,
		EventType:  browserAIEventType,
		Severity:   "info",
		ZoneName:   body.ZoneName,
		ClassName:  body.ClassName,
		Confidence: body.Confidence,
		BBox:       bboxStr,
		Metadata:   metadataStr,
		Source:     storage.AIEventSourceBrowser,
		StartedAt:  &startedAt,
		EndedAt:    storage.FormatAIEventTime(endedAt),
	}
	// Atomic multi-tab / multi-wall idempotency: the same appearance inferred by
	// several tabs collapses into one row (end extended, confidence raised)
	// inside the writer transaction, so concurrent reports cannot both insert.
	id, deduped, err := h.db.InsertBrowserAIEventDeduped(r.Context(), aiEvent, browserAIEventDedupWindow)
	if err != nil {
		if m := currentAPIMetrics(); m != nil {
			m.AIEventsErrorsTotal.Inc()
		}
		logger.Error("failed to store browser AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to store AI event")
		return
	}
	if !deduped {
		if m := currentAPIMetrics(); m != nil {
			m.AIEventsReceivedTotal.WithLabelValues(body.CameraID, browserAIEventType).Inc()
		}
	}
	// Deliberately no ai.event.created publish: that topic drives outbound
	// notifications, and per-appearance browser detections would spam them.

	status, code := "stored", http.StatusCreated
	if deduped {
		status, code = "deduped", http.StatusOK
	}
	writeJSON(w, code, map[string]interface{}{
		"id":     id,
		"status": status,
	})
}

// handleEndAIEvent closes a duration event (POST /api/ai/events/{id}/end).
// Body is optional: {"ended_at": "<RFC3339>"}; omitted = now. Calling it again
// overwrites the end, so a writer can extend an ongoing event. Requires API Key
// authentication, like event creation.
func (h *Handler) handleEndAIEvent(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}
	if !middleware.IsAPIKeyAuthenticated(r.Context()) {
		WriteError(w, http.StatusUnauthorized, "API key required for AI event submission")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid event ID")
		return
	}

	var body struct {
		EndedAt string `json:"ended_at"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	endedAt := time.Now()
	if body.EndedAt != "" {
		t, err := time.Parse(time.RFC3339Nano, body.EndedAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "ended_at must be RFC3339")
			return
		}
		endedAt = t
	}

	evt, err := h.db.GetAIEvent(r.Context(), id)
	if err != nil {
		logger.Error("failed to get AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to get AI event")
		return
	}
	if evt == nil {
		WriteError(w, http.StatusNotFound, "AI event not found")
		return
	}
	if start, err := time.Parse(time.RFC3339Nano, evt.CreatedAt); err == nil && endedAt.Before(start) {
		WriteError(w, http.StatusBadRequest, "ended_at must not be before the event start")
		return
	}

	if err := h.db.EndAIEvent(r.Context(), id, endedAt); err != nil {
		if errors.Is(err, storage.ErrAIEventNotFound) {
			WriteError(w, http.StatusNotFound, "AI event not found")
			return
		}
		logger.Error("failed to end AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to end AI event")
		return
	}
	evt.EndedAt = storage.FormatAIEventTimeRFC3339(endedAt)
	writeJSON(w, http.StatusOK, evt)
}

// handleListAIEvents returns AI events with optional filtering (GET /api/ai/events).
func (h *Handler) handleListAIEvents(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	f := storage.AIEventFilter{
		CameraID:  r.URL.Query().Get("camera_id"),
		EventType: r.URL.Query().Get("event_type"),
		Source:    r.URL.Query().Get("source"),
	}
	f.Limit, f.Offset = parsePagination(r, 0, 0) // no default/cap; ListAIEvents clamps to 50 internally
	// Time-range filtering for timeline overlay support.
	if startStr := r.URL.Query().Get("start"); startStr != "" {
		if t, err := time.Parse(time.RFC3339Nano, startStr); err == nil {
			f.StartTime = &t
		}
	}
	if endStr := r.URL.Query().Get("end"); endStr != "" {
		if t, err := time.Parse(time.RFC3339Nano, endStr); err == nil {
			f.EndTime = &t
		}
	}
	if r.URL.Query().Get("asc") == "true" {
		f.AscOrder = true
	}

	events, total, err := h.db.ListAIEvents(r.Context(), f)
	if err != nil {
		logger.Error("failed to list AI events", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to list AI events")
		return
	}
	if events == nil {
		events = []storage.AIEvent{}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"events": events,
		"total":  total,
		"limit":  f.Limit,
		"offset": f.Offset,
	})
}

// handleGetAIEvent returns a single AI event by ID (GET /api/ai/events/{id}).
func (h *Handler) handleGetAIEvent(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid event ID")
		return
	}

	evt, err := h.db.GetAIEvent(r.Context(), id)
	if err != nil {
		logger.Error("failed to get AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to get AI event")
		return
	}
	if evt == nil {
		WriteError(w, http.StatusNotFound, "AI event not found")
		return
	}

	writeJSON(w, http.StatusOK, evt)
}

// handleGetAIEventStats returns aggregated statistics (GET /api/ai/stats).
func (h *Handler) handleGetAIEventStats(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	// camera_id is optional: when omitted, stats aggregate across ALL cameras
	// (global view). When present, stats are scoped to that camera (#213).
	cameraID := r.URL.Query().Get("camera_id")

	period := r.URL.Query().Get("period")
	since := getDefaultStatsSince(period)

	stats, err := h.db.GetAIEventStats(r.Context(), cameraID, since)
	if err != nil {
		logger.Error("failed to get AI stats", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to get AI stats")
		return
	}
	if stats == nil {
		stats = []storage.AIEventStats{}
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"camera_id": cameraID,
		"period":    period,
		"stats":     stats,
	})
}

// getDefaultStatsSince returns a time.Time for common period strings.
func getDefaultStatsSince(period string) (t time.Time) {
	now := time.Now()
	switch period {
	case "1h":
		return now.Add(-1 * time.Hour)
	case "24h", "":
		return now.Add(-24 * time.Hour)
	case "7d":
		return now.Add(-7 * 24 * time.Hour)
	case "30d":
		return now.Add(-30 * 24 * time.Hour)
	default:
		return now.Add(-24 * time.Hour)
	}
}

// handleGetAIEventSnapshot serves the event's snapshot image
// (GET /api/ai/events/{id}/snapshot). Sidecar MiBeeVision deployments write
// JPEGs under <storage root>/ai-snapshots/ and report the storage-root-
// relative path in snapshot_path; remote deployments leave it empty. Every
// "no image available" case (empty path, missing file, invalid/escaping
// path, unknown event) is a plain 404 so clients can fall back to a
// placeholder without parsing the error body.
func (h *Handler) handleGetAIEventSnapshot(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid event ID")
		return
	}

	evt, err := h.db.GetAIEvent(r.Context(), id)
	if err != nil {
		logger.Error("failed to get AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to get AI event")
		return
	}
	if evt == nil || evt.SnapshotPath == "" {
		WriteError(w, http.StatusNotFound, "snapshot not available")
		return
	}
	if h.config == nil {
		WriteError(w, http.StatusInternalServerError, "storage not configured")
		return
	}

	path, ok := resolveWithinStorageRoot(h.config.Storage.RootDir, evt.SnapshotPath)
	if !ok {
		// Vision-supplied path resolving outside the storage root is invalid
		// — never serve files from outside the configured tree.
		WriteError(w, http.StatusNotFound, "snapshot not available")
		return
	}
	if _, err := os.Stat(path); err != nil {
		WriteError(w, http.StatusNotFound, "snapshot not available")
		return
	}

	// Snapshots are immutable once written; list views fetch them in bursts,
	// so let clients cache for a day (ServeFile still honors range requests
	// and conditional GETs via Last-Modified).
	w.Header().Set("Cache-Control", "private, max-age=86400")
	h.serveFileBudgeted(w, r, path)
}

// maxAIEventSnapshotBytes caps a single snapshot upload (sanity guard
// against misbehaving clients; a 1080p event JPEG is well under 1MB).
const maxAIEventSnapshotBytes = 4 << 20

// handleUploadAIEventSnapshot accepts the event's snapshot JPEG bytes from
// an external AI backend (POST /api/ai/events/{id}/snapshot, API-key auth).
// Remote deployments cannot write the NVR storage tree directly, so they
// upload bytes here; the handler persists the file under
// <storage root>/ai-snapshots/ and backfills the event's snapshot_path.
func (h *Handler) handleUploadAIEventSnapshot(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}
	if !middleware.IsAPIKeyAuthenticated(r.Context()) {
		WriteError(w, http.StatusUnauthorized, "API key required for snapshot upload")
		return
	}

	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid event ID")
		return
	}
	evt, err := h.db.GetAIEvent(r.Context(), id)
	if err != nil {
		logger.Error("failed to get AI event", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to get AI event")
		return
	}
	if evt == nil {
		WriteError(w, http.StatusNotFound, "AI event not found")
		return
	}
	if h.config == nil {
		WriteError(w, http.StatusInternalServerError, "storage not configured")
		return
	}

	data, err := io.ReadAll(io.LimitReader(r.Body, maxAIEventSnapshotBytes+1))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	if len(data) > maxAIEventSnapshotBytes {
		WriteError(w, http.StatusRequestEntityTooLarge, "snapshot too large")
		return
	}
	// JPEG 魔数嗅探（FF D8）：挡住误发的 JSON/文本体。
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		WriteError(w, http.StatusBadRequest, "invalid JPEG data")
		return
	}

	rel := filepath.ToSlash(filepath.Join("ai-snapshots",
		fmt.Sprintf("%s_%d.jpg", sanitizeFileToken(evt.CameraID), id)))
	root := h.config.Storage.RootDir
	dir := filepath.Join(root, "ai-snapshots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logger.Error("failed to create snapshot dir", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to store snapshot")
		return
	}
	target := filepath.Join(root, filepath.FromSlash(rel))
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		logger.Error("failed to write snapshot", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to store snapshot")
		return
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		logger.Error("failed to finalize snapshot", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to store snapshot")
		return
	}

	if err := h.db.UpdateAIEventSnapshotPath(r.Context(), id, rel); err != nil {
		logger.Error("failed to backfill snapshot path", "error", err, "id", id)
		WriteError(w, http.StatusInternalServerError, "failed to record snapshot path")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"id":            id,
		"snapshot_path": rel,
		"bytes":         len(data),
	})
}

// sanitizeFileToken keeps a free-form camera id usable as a filename chunk.
func sanitizeFileToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := b.String()
	if out == "" {
		return "camera"
	}
	return out
}

// resolveWithinStorageRoot resolves relOrAbs under root, accepting both
// storage-root-relative paths (the documented contract) and absolute paths
// that already point inside the root (lenient for same-host integrators).
// It returns false when the resolved path leaves the root.
func resolveWithinStorageRoot(root, relOrAbs string) (string, bool) {
	cleanRoot := filepath.Clean(root)
	var p string
	if filepath.IsAbs(relOrAbs) {
		p = filepath.Clean(relOrAbs)
	} else {
		p = filepath.Clean(filepath.Join(cleanRoot, relOrAbs))
	}
	if p != cleanRoot && !strings.HasPrefix(p, cleanRoot+string(filepath.Separator)) {
		return "", false
	}
	return p, true
}

// registerAIRoutes registers AI config/status/zones and MiBeeVision event routes.
func (h *Handler) registerAIRoutes(r chi.Router) {
	r.Get("/api/ai/status", h.aiHandler.handleAIStatus)
	r.Put("/api/ai/config", h.aiHandler.handleAIUpdateConfig)
	r.Get("/api/ai/models", h.aiHandler.handleAIModels)
	// On-demand ONNX Runtime wasm (#1220): status + verified fetch.
	r.Get("/api/ai/runtime", h.handleAIRuntimeStatus)
	r.Post("/api/ai/runtime/download", h.handleAIRuntimeDownload)
	r.Get("/api/ai/zones", h.aiHandler.handleAIZones)
	r.Post("/api/ai/zones", h.aiHandler.handleAICreateZone)
	r.Put("/api/ai/zones/{id}", h.aiHandler.handleAIUpdateZone)
	r.Delete("/api/ai/zones/{id}", h.aiHandler.handleAIDeleteZone)
	// AI event endpoints (MiBeeVision collaboration)
	// POST /api/ai/events requires API Key auth (checked inside handler)
	r.Post("/api/ai/events", h.handleCreateAIEvent)
	// Browser-side ONNX feedback from the monitoring wall: session auth only;
	// the handler forces source="browser" so it cannot impersonate Vision.
	r.Post("/api/ai/events/browser", h.handleCreateBrowserAIEvent)
	// Close a duration event (API key, like creation).
	r.Post("/api/ai/events/{id}/end", h.handleEndAIEvent)
	// GET endpoints are user-authenticated (behind the group's authMW)
	r.Get("/api/ai/events", h.handleListAIEvents)
	r.Get("/api/ai/events/{id}", h.handleGetAIEvent)
	r.Get("/api/ai/events/{id}/snapshot", h.handleGetAIEventSnapshot)
	// 上传与读取同一资源路径（POST 写、GET 读）：远程部署的 Vision 推字节。
	r.Post("/api/ai/events/{id}/snapshot", h.handleUploadAIEventSnapshot)
	r.Get("/api/ai/stats", h.handleGetAIEventStats)
}
