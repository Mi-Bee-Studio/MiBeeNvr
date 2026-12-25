package gbapi

// PTZ vector translation shared by the GB28181 / Xiaomi / ONVIF PTZ paths:
// converting a normalized (pan, tilt, zoom) instruction into each protocol's
// direction+speed encoding. Split out of handlers_onvif.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/httpx"

	"github.com/go-chi/chi/v5"
	"github.com/mickeyzzc/gb28181-go/platform"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
)

// PTZSuppressWindow* are how long the pixgate pixel gate stays blind after a
// camera movement command (moved/short variants). Exported for the api root's
// PTZ suppressor tests.
const (
	PTZSuppressWindowMove  = 30 * time.Second
	PTZSuppressWindowShort = 8 * time.Second
)

// ptzContext detaches an ONVIF PTZ call from the browser request (#1256).
// Rapid button presses abort the previous fetch; without WithoutCancel the
// abort would cancel the in-flight SOAP call and surface as
// "context canceled / HTTP 500" while the camera never moved. The timeout
// still bounds a dead camera.
func ptzContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
}

// gbPTZFromVector maps an ONVIF-style continuous-move vector onto the GB/T
// 28181 PTZ direction bits (one axis at a time, zoom > tilt > pan priority,
// matching the direction pad semantics) with a speed byte proportional to
// the dominant axis magnitude (|axis|*255, so the UI's 0.5 default maps to
// the protocol's mid speed 128).
func GBPTZFromVector(pan, tilt, zoom float64) (direction string, speed byte) {
	switch {
	case zoom > 0:
		return platform.DirZoomIn, gbSpeedFromMagnitude(zoom)
	case zoom < 0:
		return platform.DirZoomOut, gbSpeedFromMagnitude(zoom)
	case tilt > 0:
		return platform.DirUp, gbSpeedFromMagnitude(tilt)
	case tilt < 0:
		return platform.DirDown, gbSpeedFromMagnitude(tilt)
	case pan > 0:
		return platform.DirRight, gbSpeedFromMagnitude(pan)
	case pan < 0:
		return platform.DirLeft, gbSpeedFromMagnitude(pan)
	default:
		return platform.DirStop, 0
	}
}

func gbSpeedFromMagnitude(v float64) byte {
	s := int(math.Abs(v)*255 + 0.5)
	if s < 1 {
		s = 1
	}
	if s > 255 {
		s = 255
	}
	return byte(s)
}

// handleGB28181PTZMove maps an ONVIF-style continuous-move vector onto the
// GB/T 28181 PTZ direction bits (one axis at a time, matching the direction
// pad semantics) and sends it via the channel PTZ controller.
func (s *server) handleGB28181PTZMove(w http.ResponseWriter, r *http.Request, cameraID string, pan, tilt, zoom float64) {
	channelID := s.gb28181ChannelID(cameraID)
	if channelID == "" {
		WriteError(w, http.StatusBadRequest, "camera is not bound to a GB28181 channel")
		return
	}
	if s.deps.PTZ == nil {
		WriteError(w, http.StatusServiceUnavailable, "GB28181 PTZ controller not available")
		return
	}
	direction, speed := GBPTZFromVector(pan, tilt, zoom)
	s.sendGB28181PTZ(w, channelID, direction, speed)
}

// handleGB28181PTZStop sends the GB/T 28181 PTZ stop command.
func (s *server) handleGB28181PTZStop(w http.ResponseWriter, r *http.Request, cameraID string) {
	channelID := s.gb28181ChannelID(cameraID)
	if channelID == "" {
		WriteError(w, http.StatusBadRequest, "camera is not bound to a GB28181 channel")
		return
	}
	if s.deps.PTZ == nil {
		WriteError(w, http.StatusServiceUnavailable, "GB28181 PTZ controller not available")
		return
	}
	s.sendGB28181PTZ(w, channelID, platform.DirStop, 0)
}

// gb28181ChannelID resolves the camera's configured GB28181 channel binding.
func (s *server) gb28181ChannelID(cameraID string) string {
	if s.deps.Cam == nil {
		return ""
	}
	cam := s.deps.Cam.GetCameraConfig(cameraID)
	if cam == nil || cam.Protocol != "gb28181" {
		return ""
	}
	return cam.GB28181.ChannelID
}

func (s *server) sendGB28181PTZ(w http.ResponseWriter, channelID, direction string, speed byte) {
	if s.rejectUnsupportedPTZ(w, channelID, direction) {
		return
	}
	if err := s.deps.PTZ.SendPTZ(channelID, direction, speed); err != nil {
		switch {
		case errors.Is(err, platform.ErrChannelNotFound):
			WriteError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, platform.ErrDeviceOffline):
			WriteError(w, http.StatusConflict, err.Error())
		case errors.Is(err, platform.ErrPTZUnsupported), errors.Is(err, platform.ErrZoomUnsupported):
			WriteError(w, http.StatusNotFound, "PTZ not supported")
		default:
			logger.Error("failed to send GB28181 PTZ command", "channel_id", channelID, "error", err)
			WriteError(w, http.StatusInternalServerError, "failed to send PTZ command")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- PTZ control endpoints ---

func (s *server) handlePTZMove(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	s.deps.PTZSuppress(cameraID, PTZSuppressWindowMove)
	if s.deps.Patrol != nil {
		s.deps.Patrol.NotifyManualPTZ(cameraID)
	}
	var req struct {
		Mode string  `json:"mode"`
		Pan  float64 `json:"pan"`
		Tilt float64 `json:"tilt"`
		Zoom float64 `json:"zoom"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Mode != "continuous" && req.Mode != "absolute" && req.Mode != "relative" {
		WriteError(w, http.StatusBadRequest, "mode must be continuous, absolute, or relative")
		return
	}
	// GB28181 cameras: translate the continuous-move vector into a GB/T 28181
	// DeviceControl PTZ command via the SIP MESSAGE transport.
	if s.cameraProtocol(r, cameraID) == "gb28181" {
		s.handleGB28181PTZMove(w, r, cameraID, req.Pan, req.Tilt, req.Zoom)
		return
	}
	// Xiaomi cameras: translate the vector into the motor wire command so
	// every surface (App / surveillance grid) drives PT cams through the same
	// unified endpoint as ONVIF/GB cameras.
	if s.cameraProtocol(r, cameraID) == "xiaomi" {
		s.deps.XiaomiVectorMove(w, cameraID, req.Pan, req.Tilt, req.Zoom)
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ctx, cancel := ptzContext(r)
	defer cancel()
	ptz, err := s.deps.Cam.GetONVIFPTZController(ctx, cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	vec := onvif.PTZVector{Pan: req.Pan, Tilt: req.Tilt, Zoom: req.Zoom}
	switch req.Mode {
	case "continuous":
		err = ptz.ContinuousMove(ctx, vec)
	case "absolute":
		err = ptz.AbsoluteMove(ctx, vec)
	case "relative":
		err = ptz.RelativeMove(ctx, vec)
	}
	if err != nil {
		logger.Error("PTZ command failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "PTZ command failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) handlePTZStop(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	s.deps.PTZSuppress(cameraID, PTZSuppressWindowShort)
	if s.cameraProtocol(r, cameraID) == "gb28181" {
		s.handleGB28181PTZStop(w, r, cameraID)
		return
	}
	if s.cameraProtocol(r, cameraID) == "xiaomi" {
		if err := s.deps.XiaomiMotorCommand(cameraID, "stop", 0); err != nil {
			logger.Error("Xiaomi PTZ stop failed", "camera_id", cameraID, "error", err)
			WriteError(w, s.deps.XiaomiPTZStatusCode(err), fmt.Sprintf("PTZ stop failed: %v", err))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ctx, cancel := ptzContext(r)
	defer cancel()
	ptz, err := s.deps.Cam.GetONVIFPTZController(ctx, cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	if err := ptz.Stop(ctx, true, true); err != nil {
		logger.Error("PTZ stop failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "PTZ stop failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

func (s *server) handlePTZStatus(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if s.cameraProtocol(r, cameraID) == "xiaomi" && s.deps.XiaomiPTZStatus != nil {
		pan, tilt, moving, err := s.deps.XiaomiPTZStatus(cameraID)
		if err != nil {
			status := http.StatusInternalServerError
			if s.deps.XiaomiPTZStatusCode != nil {
				status = s.deps.XiaomiPTZStatusCode(err)
			}
			WriteError(w, status, fmt.Sprintf("get PTZ status failed: %v", err))
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"pan": pan, "tilt": tilt, "zoom": 0.0, "moving": moving,
		})
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ptz, err := s.deps.Cam.GetONVIFPTZController(r.Context(), cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	pos, moving, err := ptz.GetStatus(r.Context())
	if err != nil {
		// Some devices (NVR/encoders, fixed-lens cameras) advertise PTZ in
		// GetCapabilities but have no PTZ node — GetStatus returns a SOAP Fault
		// (HTTP 400 + Envelope) or "not supported". Return a default idle status
		// instead of 500 so the UI doesn't error out; the PTZ panel is already
		// gated by capabilities upstream.
		msg := err.Error()
		if strings.Contains(msg, "not supported") || strings.Contains(msg, "<Fault>") ||
			strings.Contains(msg, "Fault>") || IsSOAPFaultStatus(msg) {
			slog.Debug("PTZ GetStatus rejected by device, returning default status",
				"camera_id", cameraID, "error", err)
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"pan": 0.0, "tilt": 0.0, "zoom": 0.0, "moving": false,
			})
			return
		}
		logger.Error("get PTZ status failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "get PTZ status failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"pan":    pos.Pan,
		"tilt":   pos.Tilt,
		"zoom":   pos.Zoom,
		"moving": moving,
	})
}

// --- PTZ preset endpoints ---

func (s *server) handlePTZGetPresets(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if s.cameraProtocol(r, cameraID) == "gb28181" {
		s.handleGB28181PTZGetPresets(w, r, cameraID)
		return
	}
	if s.cameraProtocol(r, cameraID) == "xiaomi" && s.deps.XiaomiPTZPresets != nil {
		presets, err := s.deps.XiaomiPTZPresets(cameraID)
		if err != nil {
			WriteError(w, http.StatusBadGateway, fmt.Sprintf("get Xiaomi presets failed: %v", err))
			return
		}
		if presets == nil {
			presets = []onvif.PTZPreset{}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"presets": presets})
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ptz, err := s.deps.Cam.GetONVIFPTZController(r.Context(), cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	presets, err := ptz.GetPresets(r.Context())
	if err != nil {
		// Limited ONVIF devices (e.g. ESP32 MiBeeCam) don't implement PTZ.
		// Return empty list instead of 500.
		msg := err.Error()
		if strings.Contains(msg, "not supported") || strings.Contains(msg, "<Fault>") {
			slog.Debug("PTZ not supported by device, returning empty presets", "camera_id", cameraID, "error", err)
			writeJSON(w, http.StatusOK, map[string]interface{}{"presets": []onvif.PTZPreset{}})
			return
		}
		logger.Error("get PTZ presets failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "get PTZ presets failed")
		return
	}
	if presets == nil {
		presets = []onvif.PTZPreset{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"presets": presets,
	})
}

func (s *server) handlePTZCreatePreset(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if s.cameraProtocol(r, cameraID) == "gb28181" {
		s.handleGB28181PTZCreatePreset(w, r, cameraID)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" {
		WriteError(w, http.StatusBadRequest, "name is required")
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ctx, cancel := ptzContext(r)
	defer cancel()
	ptz, err := s.deps.Cam.GetONVIFPTZController(ctx, cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	token, err := ptz.SetPreset(ctx, req.Name)
	if err != nil {
		logger.Error("create PTZ preset failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "create PTZ preset failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

func (s *server) handlePTZGoToPreset(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	s.deps.PTZSuppress(cameraID, PTZSuppressWindowMove)
	if s.deps.Patrol != nil {
		s.deps.Patrol.NotifyManualPTZ(cameraID)
	}
	token := chi.URLParam(r, "token")
	if s.cameraProtocol(r, cameraID) == "gb28181" {
		s.handleGB28181PTZGoToPreset(w, r, cameraID, token)
		return
	}
	if s.cameraProtocol(r, cameraID) == "xiaomi" && s.deps.XiaomiPTZGotoPreset != nil {
		if err := s.deps.XiaomiPTZGotoPreset(cameraID, token); err != nil {
			WriteError(w, http.StatusBadGateway, fmt.Sprintf("go to Xiaomi preset failed: %v", err))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ctx, cancel := ptzContext(r)
	defer cancel()
	ptz, err := s.deps.Cam.GetONVIFPTZController(ctx, cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	if err := ptz.GoToPreset(ctx, token); err != nil {
		logger.Error("go to PTZ preset failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "go to PTZ preset failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) handlePTZDeletePreset(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	token := chi.URLParam(r, "token")
	if s.cameraProtocol(r, cameraID) == "gb28181" {
		s.handleGB28181PTZDeletePreset(w, r, cameraID, token)
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	ctx, cancel := ptzContext(r)
	defer cancel()
	ptz, err := s.deps.Cam.GetONVIFPTZController(ctx, cameraID)
	if err != nil {
		handleONVIFPTZError(w, cameraID, err)
		return
	}
	if err := ptz.RemovePreset(ctx, token); err != nil {
		logger.Error("delete PTZ preset failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "delete PTZ preset failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// isSOAPFaultStatus reports whether err represents a SOAP Fault returned with an
// HTTP error status (400/500/501). Such responses indicate the device received
// the request but rejected the operation (e.g. a PTZ GetStatus on a device that
// advertises PTZ in capabilities but has no PTZ node). Distinguished from
// isAuthError (which also matches status 400) by requiring a SOAP envelope/Fault
// body — pure auth rejections carry no envelope.
func IsSOAPFaultStatus(errStr string) bool {
	hasStatus := strings.Contains(errStr, "status 400") ||
		strings.Contains(errStr, "status 500") ||
		strings.Contains(errStr, "status 501")
	hasBody := strings.Contains(errStr, "Envelope") ||
		strings.Contains(errStr, "Fault") ||
		strings.Contains(errStr, "SOAP-ENV")
	return hasStatus && hasBody
}

// handleONVIFPTZError maps ONVIF PTZ controller errors to appropriate HTTP responses.
func handleONVIFPTZError(w http.ResponseWriter, cameraID string, err error) {
	switch {
	case errors.As(err, new(*model.CameraNotFoundError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	case errors.As(err, new(*model.ONVIFNotCameraError)):
		httpx.WriteAPIError(w, http.StatusBadRequest, err)
	case errors.As(err, new(*model.ONVIFConnectionError)):
		httpx.WriteAPIError(w, http.StatusBadGateway, err)
	case errors.As(err, new(*model.ONVIFNoProfilesError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	default:
		logger.Error("PTZ operation failed", "camera_id", cameraID, "error", err)
		WriteError(w, http.StatusInternalServerError, "PTZ operation failed")
	}
}

// --- Snapshot URI endpoint ---

// handleSnapshotGetUri returns the ONVIF snapshot URI for a camera.
func (s *server) handleSnapshotGetUri(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	provider, err := s.deps.Cam.GetSnapshotProvider(r.Context(), cameraID)
	if err != nil {
		handleONVIFSnapshotError(w, cameraID, err)
		return
	}
	uri, err := provider.GetSnapshotUri(r.Context())
	if err != nil {
		// Limited ONVIF devices (e.g. ESP32 MiBeeCam) don't implement GetSnapshotUri.
		msg := err.Error()
		if strings.Contains(msg, "not supported") || strings.Contains(msg, "<Fault>") {
			slog.Debug("snapshot URI not supported by device", "camera_id", cameraID, "error", err)
			WriteError(w, http.StatusNotFound, "snapshot not supported by this camera")
			return
		}
		logger.Error("get snapshot URI failed", "camera_id", cameraID, "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "get snapshot URI failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"uri": uri})
}

// --- Imaging endpoints ---

// handleImagingGetSettings returns current imaging settings for a camera.
func (s *server) handleImagingGetSettings(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	img, err := s.deps.Cam.GetImagingController(r.Context(), cameraID)
	if err != nil {
		handleONVIFImagingError(w, cameraID, err)
		return
	}
	settings, err := img.GetImagingSettings(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("get imaging settings failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

// handleImagingSetSettings applies imaging parameter changes for a camera.
func (s *server) handleImagingSetSettings(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	var req onvif.ImagingSettings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	img, err := s.deps.Cam.GetImagingController(r.Context(), cameraID)
	if err != nil {
		handleONVIFImagingError(w, cameraID, err)
		return
	}
	if err := img.SetImagingSettings(r.Context(), req); err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("set imaging settings failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleImagingGetOptions returns supported imaging parameter ranges for a camera.
func (s *server) handleImagingGetOptions(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	img, err := s.deps.Cam.GetImagingController(r.Context(), cameraID)
	if err != nil {
		handleONVIFImagingError(w, cameraID, err)
		return
	}
	options, err := img.GetImagingOptions(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("get imaging options failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, options)
}

// handleONVIFImagingError maps ONVIF imaging controller errors to appropriate HTTP responses.
func handleONVIFImagingError(w http.ResponseWriter, cameraID string, err error) {
	switch {
	case errors.As(err, new(*model.CameraNotFoundError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	case errors.As(err, new(*model.ONVIFNotCameraError)):
		httpx.WriteAPIError(w, http.StatusBadRequest, err)
	case errors.As(err, new(*model.ONVIFConnectionError)):
		httpx.WriteAPIError(w, http.StatusBadGateway, err)
	case errors.As(err, new(*model.ONVIFNoProfilesError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	default:
		logger.Error("imaging operation failed", "camera_id", cameraID, "error", err)
		WriteError(w, http.StatusInternalServerError, "imaging operation failed")
	}
}

// handleONVIFSnapshotError maps ONVIF snapshot provider errors to appropriate HTTP responses.
// Mirrors handleONVIFPTZError/handleONVIFImagingError but reports "snapshot operation failed"
// (not the misleading "PTZ operation failed") so the client sees an accurate context.
func handleONVIFSnapshotError(w http.ResponseWriter, cameraID string, err error) {
	switch {
	case errors.As(err, new(*model.CameraNotFoundError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	case errors.As(err, new(*model.ONVIFNotCameraError)):
		httpx.WriteAPIError(w, http.StatusBadRequest, err)
	case errors.As(err, new(*model.ONVIFConnectionError)):
		httpx.WriteAPIError(w, http.StatusBadGateway, err)
	case errors.As(err, new(*model.ONVIFNoProfilesError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	default:
		logger.Error("snapshot operation failed", "camera_id", cameraID, "error", err)
		WriteError(w, http.StatusInternalServerError, "snapshot operation failed")
	}
}

// --- Device Management endpoints ---

// handleONVIFReboot reboots the target ONVIF camera.
func (s *server) handleONVIFReboot(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	if err := dm.SystemReboot(r.Context()); err != nil {
		if errors.Is(err, onvif.ErrUnsupported) {
			WriteError(w, http.StatusNotImplemented, "reboot not supported by device")
			return
		}
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("reboot failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleONVIFGetNetwork returns network interface configuration.
func (s *server) handleONVIFGetNetwork(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	ifaces, err := dm.GetNetworkInterfaces(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("get network interfaces failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"interfaces": ifaces})
}

// handleONVIFSetNetwork configures network interfaces on the target camera.
func (s *server) handleONVIFSetNetwork(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	var req struct {
		Interfaces []onvif.NetworkInterface `json:"interfaces"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	if err := dm.SetNetworkInterfaces(r.Context(), req.Interfaces); err != nil {
		if errors.Is(err, onvif.ErrUnsupported) {
			WriteError(w, http.StatusNotImplemented, "set network interfaces not supported by device")
			return
		}
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("set network interfaces failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleONVIFGetUsers returns user accounts on the target camera.
func (s *server) handleONVIFGetUsers(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	users, err := dm.GetUsers(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("get users failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"users": users})
}

// handleONVIFCreateUsers creates user accounts on the target camera.
func (s *server) handleONVIFCreateUsers(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	var req struct {
		Users []onvif.ONVIFUser `json:"users"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	if err := dm.CreateUsers(r.Context(), req.Users); err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("create users failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleONVIFDeleteUsers deletes user accounts from the target camera.
func (s *server) handleONVIFDeleteUsers(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	var req struct {
		Usernames []string `json:"usernames"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	if err := dm.DeleteUsers(r.Context(), req.Usernames); err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("delete users failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleONVIFSetUser modifies a user account on the target camera.
func (s *server) handleONVIFSetUser(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	username := chi.URLParam(r, "username")
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !s.requireONVIF(w, r) {
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	dm, err := s.deps.Cam.GetDeviceManager(r.Context(), cameraID)
	if err != nil {
		handleONVIFDeviceMgmtError(w, cameraID, err)
		return
	}
	if err := dm.SetUser(r.Context(), username, req.Password); err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("set user failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleONVIFDeviceMgmtError maps ONVIF device management errors to appropriate HTTP responses.
func handleONVIFDeviceMgmtError(w http.ResponseWriter, cameraID string, err error) {
	switch {
	case errors.As(err, new(*model.CameraNotFoundError)):
		httpx.WriteAPIError(w, http.StatusNotFound, err)
	case errors.As(err, new(*model.ONVIFNotCameraError)):
		httpx.WriteAPIError(w, http.StatusBadRequest, err)
	case errors.As(err, new(*model.ONVIFConnectionError)):
		httpx.WriteAPIError(w, http.StatusBadGateway, err)
	default:
		logger.Error("device management operation failed", "camera_id", cameraID, "error", err)
		WriteError(w, http.StatusInternalServerError, "device management operation failed")
	}
}

// registerONVIFRoutes registers ONVIF discovery and probe routes.
