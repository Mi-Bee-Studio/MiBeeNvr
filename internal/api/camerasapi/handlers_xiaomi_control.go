package camerasapi

import (
	"encoding/json"
	"net/http"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
	"github.com/go-chi/chi/v5"
)

// handleXiaomiControl exposes whitelisted Xiaomi cloud MIoT controls
// (spotlight, siren, spotlight_brightness) for supported models.
func (s *server) handleXiaomiControl(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireXiaomiCamera(w, r) {
		return
	}
	var req struct {
		Action     string `json:"action"`
		Enabled    *bool  `json:"enabled"`
		Brightness *int   `json:"brightness"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	cfg, did, model, err := xiaomiCameraConfig(s.deps, cameraID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	var value any
	switch req.Action {
	case "spotlight", "siren":
		if req.Enabled == nil {
			WriteError(w, http.StatusBadRequest, "enabled is required")
			return
		}
		value = *req.Enabled
	case "spotlight_brightness":
		if req.Brightness == nil {
			WriteError(w, http.StatusBadRequest, "brightness is required")
			return
		}
		value = *req.Brightness
	default:
		WriteError(w, http.StatusBadRequest, "unsupported action")
		return
	}
	if err := xiaomi.SetXiaomiControl(*cfg, did, model, req.Action, value); err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
