package gbapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func xiaomiPTZTestDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(t.Context()))
	require.NoError(t, db.UpsertCamera(t.Context(), "xiaomi-cam", "Xiaomi", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))
	return db
}

func TestXiaomiUnifiedPTZStatusPresetsAndGoto(t *testing.T) {
	t.Helper()
	db := xiaomiPTZTestDB(t)
	var gotoToken string
	s := &server{deps: Deps{
		DB:          db,
		PTZSuppress: func(string, time.Duration) {},
		XiaomiPTZStatus: func(cameraID string) (float64, float64, bool, error) {
			require.Equal(t, "xiaomi-cam", cameraID)
			return 56.63, 23.09, false, nil
		},
		XiaomiPTZPresets: func(cameraID string) ([]onvif.PTZPreset, error) {
			return []onvif.PTZPreset{{Token: "1", Name: "Front Door"}}, nil
		},
		XiaomiPTZGotoPreset: func(cameraID, token string) error {
			gotoToken = token
			return nil
		},
	}}

	r := chi.NewRouter()
	r.Get("/api/cameras/{id}/ptz/status", s.handlePTZStatus)
	r.Get("/api/cameras/{id}/ptz/presets", s.handlePTZGetPresets)
	r.Post("/api/cameras/{id}/ptz/presets/{token}/goto", s.handlePTZGoToPreset)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/cameras/xiaomi-cam/ptz/status", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var status map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
	require.InDelta(t, 56.63, status["pan"], 0.01)
	require.InDelta(t, 23.09, status["tilt"], 0.01)
	require.Equal(t, false, status["moving"])

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/cameras/xiaomi-cam/ptz/presets", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var presets map[string][]onvif.PTZPreset
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &presets))
	require.Len(t, presets["presets"], 1)
	require.Equal(t, "Front Door", presets["presets"][0].Name)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/cameras/xiaomi-cam/ptz/presets/1/goto", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "1", gotoToken)
}
