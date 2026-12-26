package camerasapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
	"github.com/go-chi/chi/v5"
)

const xiaomiRDTTimeout = 4 * time.Second

func (s *server) xiaomiPlaybackRecorder(w http.ResponseWriter, r *http.Request) (*xiaomi.XiaomiRecorder, bool) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireXiaomiCamera(w, r) {
		return nil, false
	}
	rec := s.getXiaomiRecorder(cameraID)
	if rec == nil {
		WriteError(w, http.StatusServiceUnavailable, "camera is not connected")
		return nil, false
	}
	return rec, true
}

// handleXiaomiSDFiles exposes the CS2 channel-1 RDT SD card file list.
func (s *server) handleXiaomiSDFiles(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.xiaomiPlaybackRecorder(w, r)
	if !ok {
		return
	}
	files, err := rec.SDFiles(xiaomiRDTTimeout)
	if err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	if files == nil {
		files = []xiaomi.SDFile{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

// handleXiaomiSDEvents exposes event types of SD card recordings (day=YYYYMMDD).
func (s *server) handleXiaomiSDEvents(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.xiaomiPlaybackRecorder(w, r)
	if !ok {
		return
	}
	day := r.URL.Query().Get("day")
	if day != "" {
		if len(day) != 8 {
			WriteError(w, http.StatusBadRequest, "day must be YYYYMMDD")
			return
		}
		for _, c := range day {
			if c < '0' || c > '9' {
				WriteError(w, http.StatusBadRequest, "day must be YYYYMMDD")
				return
			}
		}
	}
	events, err := rec.SDEvents(day, xiaomiRDTTimeout)
	if err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	if events == nil {
		events = []xiaomi.SDEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// handleXiaomiPlaybackStart switches the active MISS session to SD playback.
// Note: Xiaomi cameras accept one P2P session, so playback briefly interrupts live view.
func (s *server) handleXiaomiPlaybackStart(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.xiaomiPlaybackRecorder(w, r)
	if !ok {
		return
	}
	var req struct {
		Start   int64  `json:"start"`
		Speed   int    `json:"speed"`
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Start <= 0 {
		WriteError(w, http.StatusBadRequest, "start must be a positive unix timestamp")
		return
	}
	if req.Speed < 1 || req.Speed > 16 {
		WriteError(w, http.StatusBadRequest, "speed must be 1..16")
		return
	}
	resp, err := rec.StartPlayback(req.Start, req.Speed, req.Channel, 5*time.Second)
	if err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleXiaomiPlaybackLive switches the active MISS session back to live video.
func (s *server) handleXiaomiPlaybackLive(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.xiaomiPlaybackRecorder(w, r)
	if !ok {
		return
	}
	if err := rec.ReturnToLive(); err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
