package camerasapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestXiaomiONVIFPTZSOAPProxy(t *testing.T) {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(t.Context()))
	require.NoError(t, db.UpsertCamera(t.Context(), "cam-x", "Xiaomi", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))

	var lastDir string
	s := &server{deps: Deps{
		DB:                db,
		Config:            &config.Config{Cameras: []config.CameraConfig{{ID: "cam-x", DID: "12345"}}},
		XiaomiPTZMotor:    func(_ string, dir string, _ int) error { lastDir = dir; return nil },
		XiaomiPTZStatusFn: func(string) (float64, float64, bool, error) { return 12.5, 34.5, false, nil },
		XiaomiPTZPresetsFn: func(string) ([]onvif.PTZPreset, error) {
			return []onvif.PTZPreset{{Token: "1", Name: "Door"}}, nil
		},
	}}
	r := chi.NewRouter()
	r.Post("/api/cameras/{id}/xiaomi/onvif/ptz", s.handleXiaomiONVIFPTZ)

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/cameras/cam-x/xiaomi/onvif/ptz", strings.NewReader(body)))
		return w
	}

	w := post(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><ContinuousMove><Velocity><x>0.5</x><y>0</y></Velocity></ContinuousMove></s:Body></s:Envelope>`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "right", lastDir)

	w = post(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><Stop/></s:Body></s:Envelope>`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "stop", lastDir)

	w = post(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><GetStatus/></s:Body></s:Envelope>`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "<Pan>12.5000</Pan>")
	require.Contains(t, w.Body.String(), "<Tilt>34.5000</Tilt>")

	w = post(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><GetPresets/></s:Body></s:Envelope>`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "<Token>1</Token>")

	w = post(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><Foo/></s:Body></s:Envelope>`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	_ = xiaomi.ErrNotConnected
}
