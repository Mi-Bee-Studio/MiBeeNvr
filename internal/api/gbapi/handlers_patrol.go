package gbapi

// Preset patrol endpoints (#1443): configure, start/stop/pause/resume and
// inspect the per-camera patrol. ONVIF cameras only in this iteration — the
// native tier drives the device's own PresetTour facility and the NVR tier
// recalls ONVIF presets; GB/SIP patrol stays a follow-up.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/patrol"
)

// patrolProbeTimeout bounds the capability probe in GET /patrol — a dead
// camera must not hang the status read.
const patrolProbeTimeout = 8 * time.Second

// patrolGetResponse is the GET /api/cameras/{id}/patrol payload: the saved
// config, the runtime state and (ONVIF cameras) the device's native-tour
// capability so the UI can explain which executor will run.
type patrolGetResponse struct {
	Config  *config.PatrolConfig `json:"config"`
	Status  patrol.Status        `json:"status"`
	Capable *bool                `json:"native_tour_capable"`
	// CapabilityReason explains a nil/false Capable (probe failed, GB/SIP
	// camera, no PTZ client).
	CapabilityReason string `json:"capability_reason,omitempty"`
}

func (s *server) handlePatrolGet(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if s.cameraProtocol(r, cameraID) != "onvif" {
		writeJSON(w, http.StatusOK, patrolGetResponse{
			Status:           patrol.Status{State: patrol.StateStopped},
			CapabilityReason: "patrol supports ONVIF cameras only",
		})
		return
	}
	resp := patrolGetResponse{}
	if s.deps.Config != nil {
		for _, cam := range s.deps.Config.Cameras {
			if cam.ID == cameraID {
				resp.Config = cam.Patrol
				break
			}
		}
	}
	if s.deps.Patrol != nil {
		resp.Status = s.deps.Patrol.Status(cameraID)
	} else {
		resp.Status = patrol.Status{State: patrol.StateStopped}
	}
	if s.deps.Cam != nil {
		ctx, cancel := context.WithTimeout(r.Context(), patrolProbeTimeout)
		defer cancel()
		if tour, err := s.deps.Cam.GetONVIFTourController(ctx, cameraID); err == nil && tour != nil {
			supported, serr := tour.Supported(ctx)
			capable := serr == nil && supported
			resp.Capable = &capable
			if errors.Is(serr, onvif.ErrNoTourSupport) {
				resp.CapabilityReason = "device does not advertise PresetTour support"
			} else if serr != nil {
				resp.CapabilityReason = "capability probe failed: " + serr.Error()
			}
		} else if err != nil {
			resp.CapabilityReason = "no PTZ client: " + err.Error()
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// patrolPutBody wraps the config so the shape mirrors the other camera
// sub-resource PUTs ({...block...} directly is also accepted).
type patrolPutBody = config.PatrolConfig

func (s *server) handlePatrolPut(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if s.cameraProtocol(r, cameraID) != "onvif" {
		WriteError(w, http.StatusBadRequest, "patrol supports ONVIF cameras only")
		return
	}
	var body patrolPutBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid patrol payload")
		return
	}
	if err := config.ValidatePatrolConfig(cameraID, &body); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}
	updated, err := s.deps.Cam.UpdateCamera(r.Context(), cameraID, camera.CameraUpdate{Patrol: &body})
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "save patrol config failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "config": updated.Patrol})
}

func (s *server) handlePatrolStart(w http.ResponseWriter, r *http.Request) {
	s.patrolAction(w, r, func(ctx context.Context, cameraID string) (patrol.Status, error) {
		return s.deps.Patrol.Start(ctx, cameraID)
	})
}

func (s *server) handlePatrolStop(w http.ResponseWriter, r *http.Request) {
	s.patrolAction(w, r, func(ctx context.Context, cameraID string) (patrol.Status, error) {
		err := s.deps.Patrol.Stop(ctx, cameraID)
		return s.deps.Patrol.Status(cameraID), err
	})
}

func (s *server) handlePatrolPause(w http.ResponseWriter, r *http.Request) {
	s.patrolAction(w, r, func(ctx context.Context, cameraID string) (patrol.Status, error) {
		err := s.deps.Patrol.Pause(cameraID)
		return s.deps.Patrol.Status(cameraID), err
	})
}

func (s *server) handlePatrolResume(w http.ResponseWriter, r *http.Request) {
	s.patrolAction(w, r, func(ctx context.Context, cameraID string) (patrol.Status, error) {
		err := s.deps.Patrol.Resume(ctx, cameraID)
		return s.deps.Patrol.Status(cameraID), err
	})
}

// patrolAction wraps the start/stop/pause/resume handlers with the shared
// availability checks.
func (s *server) patrolAction(w http.ResponseWriter, r *http.Request, run func(ctx context.Context, cameraID string) (patrol.Status, error)) {
	cameraID := chi.URLParam(r, "id")
	if s.cameraProtocol(r, cameraID) != "onvif" {
		WriteError(w, http.StatusBadRequest, "patrol supports ONVIF cameras only")
		return
	}
	if s.deps.Patrol == nil {
		WriteError(w, http.StatusInternalServerError, "patrol engine not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	status, err := run(ctx, cameraID)
	if err != nil {
		WriteError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "patrol": status})
}
