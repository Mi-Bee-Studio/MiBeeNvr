package camerasapi

// Second-channel cloning (#1454): one-click "add this profile as a second
// camera" for dual-spectrum / multi-lens ONVIF devices. The request carries
// only the target profile token and optional labels — credentials are copied
// server-side from the source camera so the device password never
// round-trips through the browser. Pairing rides spectrum_group: the clone
// inherits the source's key (or mints one) and the source is linked too,
// which lights the switch chip and the side-by-side panes immediately.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// spectrumKeySuffixLen is how many trailing characters of the source camera
// ID a minted pairing key keeps — enough to stay unique, short enough to be
// readable in the form.
const spectrumKeySuffixLen = 6

// cameraConfigByID finds a camera's live config entry (config-injected
// blocks like imaging_type/spectrum_group only exist there — DB rows never
// carry them).
func (s *server) cameraConfigByID(cameraID string) *config.CameraConfig {
	if s.deps.Config == nil {
		return nil
	}
	for i := range s.deps.Config.Cameras {
		if s.deps.Config.Cameras[i].ID == cameraID {
			return &s.deps.Config.Cameras[i]
		}
	}
	return nil
}

func (s *server) handleCloneChannel(w http.ResponseWriter, r *http.Request) {
	sourceID := chi.URLParam(r, "id")
	var body struct {
		ProfileToken string `json:"profile_token"`
		Name         string `json:"name"`
		ImagingType  string `json:"imaging_type"`
		SpectrumGrp  string `json:"spectrum_group"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid clone payload")
		return
	}
	body.ProfileToken = strings.TrimSpace(body.ProfileToken)
	if body.ProfileToken == "" {
		WriteError(w, http.StatusBadRequest, "profile_token is required")
		return
	}
	switch body.ImagingType {
	case "", "visible", "thermal":
	default:
		WriteError(w, http.StatusBadRequest, "imaging_type must be \"visible\" or \"thermal\"")
		return
	}

	src := s.cameraConfigByID(sourceID)
	if src == nil {
		WriteError(w, http.StatusNotFound, "camera not found")
		return
	}
	if src.Protocol != "onvif" {
		WriteError(w, http.StatusBadRequest, "second-channel clone supports ONVIF cameras only")
		return
	}
	if body.ProfileToken == src.ProfileToken {
		WriteError(w, http.StatusBadRequest, "the chosen profile is the one this camera already records — pick the other channel's profile")
	}

	// Pairing key: explicit → source's → minted from the source ID.
	key := strings.TrimSpace(body.SpectrumGrp)
	if key == "" {
		key = src.SpectrumGroup
	}
	if key == "" {
		suffix := sourceID
		if len(suffix) > spectrumKeySuffixLen {
			suffix = suffix[len(suffix)-spectrumKeySuffixLen:]
		}
		key = "spec-" + suffix
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = src.Name + " · " + body.ProfileToken
	}

	clone := config.CameraConfig{
		Name:          name,
		Protocol:      "onvif",
		URL:           src.URL,
		Username:      src.Username,
		Password:      src.Password,
		ONVIFEndpoint: src.ONVIFEndpoint,
		ProfileToken:  body.ProfileToken,
		ImagingType:   body.ImagingType,
		SpectrumGroup: key,
		// Dual-spectrum thermal channels: apply the default policy up front
		// (AI push skip) the same way the imaging_type update path does.
		RecordingEnabled: src.RecordingEnabled,
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	cloneID, err := s.deps.Cam.AddCamera(r.Context(), clone)
	if err != nil {
		var cae *model.CameraAlreadyExistsError
		if errors.As(err, &cae) {
			WriteError(w, http.StatusConflict, err.Error())
			return
		}
		WriteError(w, http.StatusInternalServerError, "add second channel failed")
		return
	}

	// Link the source into the same pair when it was ungrouped — one click
	// yields a matched pair, not two orphan channels.
	if src.SpectrumGroup == "" {
		if _, err := s.deps.Cam.UpdateCamera(r.Context(), sourceID, camera.CameraUpdate{SpectrumGroup: &key}); err != nil {
			// The clone exists and records; the chip/panes just stay dark for
			// the source until the operator sets the key. Surface, don't fail.
			writeJSON(w, http.StatusOK, map[string]any{
				"id":             cloneID,
				"spectrum_group": key,
				"source_link":    "failed",
			})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":             cloneID,
		"spectrum_group": key,
	})
}
