package camerasapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timesync"
	"github.com/go-chi/chi/v5"
)

// TimeSyncOps is the camera time-sync surface consumed by the API layer
// (satisfied by *timesync.Service; faked in tests).
type TimeSyncOps interface {
	Status(ctx context.Context, cameraID string) (*timesync.CameraTimeStatus, error)
	CorrectCameraTime(ctx context.Context, cameraID, tz string) (*timesync.CorrectResult, error)
	PointCameraAtNTP(ctx context.Context, cameraID, server string) (string, error)
	// SNTPEnabled reports whether the NVR's built-in SNTP server is running —
	// the GB observation payload surfaces it as the remedy hint.
	SNTPEnabled() bool
}

// --- Camera time-sync endpoints (#time-sync) ---

// handleCameraTimeStatus GET /api/cameras/{id}/time
// Reports the camera's clock vs the NVR's. Never 500s on device trouble —
// an unreadable clock is a status (available:false + error), not a server
// failure, so the UI can render it.
//
// GB cameras get an OBSERVATION payload instead of the old flat 400: GB/T 28181
// has no platform→device time control, so the clock is device-managed — the
// honest answer is "not correctable, here's the observed health" (the recorder
// counts RTP clock-domain discontinuities per camera; a chronic jumper is a
// device-side clock problem) plus the remedy hint.
func (s *server) handleCameraTimeStatus(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireTimeSyncSurface(w, r, cameraID) {
		return
	}
	if s.deps.Cam.GetCameraConfig(cameraID).Protocol == "gb28181" {
		jumps := int64(0)
		if s.deps.RTPClockJumps != nil {
			jumps = s.deps.RTPClockJumps(cameraID)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"camera_id":       cameraID,
			"available":       false,
			"gb_camera":       true,
			"reason":          "device_managed_time",
			"rtp_clock_jumps": jumps,
			"sntp_enabled":    s.deps.TimeSync.SNTPEnabled(),
			// The device points its own NTP; the NVR cannot write the clock.
			"hint": "GB cameras keep their own time (the GB spec has no platform time control). Configure the device NTP at the NVR, or adopt via zero-touch onboarding to auto-configure.",
		})
		return
	}
	st, err := s.deps.TimeSync.Status(r.Context(), cameraID)
	if err != nil {
		if errors.Is(err, onvif.ErrNoCredentials) {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		handleCameraTimeError(w, cameraID, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleCameraTimeSync POST /api/cameras/{id}/time/sync
// Measures and (when the skew ≥ 1s) writes the NVR time to the camera.
// Body: {"timezone": "CST-8"} (optional POSIX TZ override).
func (s *server) handleCameraTimeSync(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireTimeSyncCamera(w, r, cameraID) {
		return
	}
	var req struct {
		Timezone string `json:"timezone"`
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
	}
	res, err := s.deps.TimeSync.CorrectCameraTime(r.Context(), cameraID, req.Timezone)
	if err != nil {
		if errors.Is(err, onvif.ErrNoCredentials) {
			WriteError(w, http.StatusBadRequest, "camera credentials required to set its clock (configure the camera's ONVIF account first)")
			return
		}
		handleCameraTimeError(w, cameraID, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleCameraTimeNTP POST /api/cameras/{id}/time/ntp
// Points the camera at an NTP server (default: the NVR's own address as
// routable from the camera) and flips it to NTP mode — the long-term
// self-healing path. Body: {"server": "192.168.1.10"} (optional override).
func (s *server) handleCameraTimeNTP(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireTimeSyncCamera(w, r, cameraID) {
		return
	}
	var req struct {
		Server string `json:"server"`
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
	}
	server, err := s.deps.TimeSync.PointCameraAtNTP(r.Context(), cameraID, req.Server)
	if err != nil {
		if errors.Is(err, onvif.ErrNoCredentials) {
			WriteError(w, http.StatusBadRequest, "camera credentials required to set its NTP server (configure the camera's ONVIF account first)")
			return
		}
		handleCameraTimeError(w, cameraID, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "server": server})
}

// requireTimeSyncCamera validates handler-level preconditions shared by the
// three endpoints: service wired, camera manager present, camera exists and
// is ONVIF. Writes the error response and returns false on failure.
func (s *server) requireTimeSyncCamera(w http.ResponseWriter, r *http.Request, cameraID string) bool {
	if !s.requireTimeSyncSurface(w, r, cameraID) {
		return false
	}
	if s.deps.Cam.GetCameraConfig(cameraID).Protocol != "onvif" {
		WriteError(w, http.StatusBadRequest, "time sync is only available for ONVIF cameras")
		return false
	}
	return true
}

// requireTimeSyncSurface checks the same wiring WITHOUT the ONVIF-only gate —
// the status endpoint additionally serves GB cameras an observation payload.
func (s *server) requireTimeSyncSurface(w http.ResponseWriter, r *http.Request, cameraID string) bool {
	if s.deps.TimeSync == nil {
		WriteError(w, http.StatusServiceUnavailable, "time sync service not available")
		return false
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return false
	}
	if s.deps.Cam.GetCameraConfig(cameraID) == nil {
		WriteError(w, http.StatusNotFound, "camera not found")
		return false
	}
	return true
}

func handleCameraTimeError(w http.ResponseWriter, cameraID string, err error) {
	logger.Error("camera time operation failed", "camera_id", cameraID, "error", err)
	WriteError(w, http.StatusBadGateway, "camera time operation failed: "+err.Error())
}
