package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/go-chi/chi/v5"
)

func (h *Handler) clipServiceReady(w http.ResponseWriter) bool {
	if h.clipSvc == nil {
		WriteError(w, http.StatusServiceUnavailable, "clip service not available")
		return false
	}
	return true
}

// handleCreateClip queues a pure-Go cut of one recording (#1218).
func (h *Handler) handleCreateClip(w http.ResponseWriter, r *http.Request) {
	if !h.clipServiceReady(w) {
		return
	}
	var req struct {
		RecordingID string `json:"recording_id"`
		CameraID    string `json:"camera_id"`
		StartMS     int64  `json:"start_ms"`
		EndMS       int64  `json:"end_ms"`
		StartAt     string `json:"start_at"`
		EndAt       string `json:"end_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// Cross-recording range form (#1277): camera + RFC3339 wall clock.
	if strings.TrimSpace(req.RecordingID) == "" {
		if strings.TrimSpace(req.CameraID) == "" || req.StartAt == "" || req.EndAt == "" {
			WriteError(w, http.StatusBadRequest, "recording_id or (camera_id + start_at + end_at) is required")
			return
		}
		start, err := time.Parse(time.RFC3339, req.StartAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "start_at must be RFC3339")
			return
		}
		end, err := time.Parse(time.RFC3339, req.EndAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "end_at must be RFC3339")
			return
		}
		row, err := h.clipSvc.CreateRange(r.Context(), req.CameraID, start, end)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"clip_id": row.ID, "status": row.Status})
		return
	}
	if req.StartMS < 0 || req.EndMS <= req.StartMS {
		WriteError(w, http.StatusBadRequest, "end_ms must be greater than start_ms")
		return
	}
	row, err := h.clipSvc.Create(r.Context(), req.RecordingID, req.StartMS, req.EndMS)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"clip_id": row.ID, "status": row.Status})
}

func (h *Handler) handleGetClip(w http.ResponseWriter, r *http.Request) {
	if !h.clipServiceReady(w) {
		return
	}
	row, err := h.clipSvc.db.GetClip(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, http.StatusNotFound, "clip not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": row.ID, "recording_id": row.RecordingID, "status": row.Status,
		"start_ms": row.StartMS, "end_ms": row.EndMS, "actual_start_ms": row.ActualMS,
		"duration_ms": row.DurationMS, "size_bytes": row.SizeBytes, "error": row.Error,
	})
}

// handleShareClip mints a limited/expiring short link for a finished clip.
func (h *Handler) handleShareClip(w http.ResponseWriter, r *http.Request) {
	if !h.clipServiceReady(w) {
		return
	}
	var req struct {
		TTLSeconds   int `json:"ttl_seconds"`
		MaxDownloads int `json:"max_downloads"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	token, expires, err := h.clipSvc.Share(r.Context(), chi.URLParam(r, "id"), time.Duration(req.TTLSeconds)*time.Second, req.MaxDownloads)
	if err != nil {
		WriteError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token, "url": h.clipSvc.ShortLinkURL(token),
		"expires_at": expires.Format(time.RFC3339), "max_downloads": req.MaxDownloads,
	})
}

// handleClipDownload is public: the token IS the credential.
func (h *Handler) handleClipDownload(w http.ResponseWriter, r *http.Request) {
	if !h.clipServiceReady(w) {
		return
	}
	token := r.URL.Query().Get("token")
	path, err := h.clipSvc.ConsumeDownload(r.Context(), token)
	if err != nil {
		if errors.Is(err, storage.ErrClipTokenInvalid) {
			WriteError(w, http.StatusGone, "share link expired or already used")
			return
		}
		WriteError(w, http.StatusInternalServerError, "failed to resolve clip")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="mibee-clip.mp4"`)
	http.ServeFile(w, r, path)
}

// handleClipShortLink resolves /c/{token} and redirects to the download.
func (h *Handler) handleClipShortLink(w http.ResponseWriter, r *http.Request) {
	if !h.clipServiceReady(w) {
		return
	}
	token := chi.URLParam(r, "token")
	if _, err := h.clipSvc.PeekToken(r.Context(), token); err != nil {
		WriteError(w, http.StatusGone, "share link expired or already used")
		return
	}
	http.Redirect(w, r, "/api/clips/download?token="+token, http.StatusFound)
}
