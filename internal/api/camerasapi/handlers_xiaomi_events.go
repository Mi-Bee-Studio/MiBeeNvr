package camerasapi

import (
	"net/http"
	"strconv"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
	"github.com/go-chi/chi/v5"
)

func (s *server) handleXiaomiEvents(w http.ResponseWriter, r *http.Request) {
	if !s.requireXiaomiCamera(w, r) {
		return
	}
	cameraID := chi.URLParam(r, "id")
	cfg, did, model, err := xiaomiCameraConfig(s.deps, cameraID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	minutes, _ := strconv.Atoi(r.URL.Query().Get("minutes"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	region := cfg.Region
	if region == "" && s.deps.Config != nil {
		region = s.deps.Config.Xiaomi.Region
	}
	data, err := xiaomi.GetXiaomiEvents(*cfg, did, model, region, minutes, limit)
	if err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *server) handleXiaomiEventImage(w http.ResponseWriter, r *http.Request) {
	if !s.requireXiaomiCamera(w, r) {
		return
	}
	cameraID := chi.URLParam(r, "id")
	fileID, storeID := r.URL.Query().Get("fileId"), r.URL.Query().Get("stoId")
	if fileID == "" || storeID == "" {
		WriteError(w, http.StatusBadRequest, "fileId and stoId are required")
		return
	}
	cfg, did, _, err := xiaomiCameraConfig(s.deps, cameraID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	region := cfg.Region
	if region == "" && s.deps.Config != nil {
		region = s.deps.Config.Xiaomi.Region
	}
	jpeg, err := xiaomi.GetXiaomiEventImage(*cfg, did, fileID, storeID, region)
	if err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jpeg)
}
