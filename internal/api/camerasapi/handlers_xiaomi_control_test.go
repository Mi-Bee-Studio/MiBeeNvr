package camerasapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestXiaomiControlHandlerValidation(t *testing.T) {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(t.Context()))
	require.NoError(t, db.UpsertCamera(t.Context(), "cam-x", "Xiaomi", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))

	s := &server{deps: Deps{DB: db, Config: &config.Config{
		Cameras: []config.CameraConfig{{ID: "cam-x", DID: "12345"}},
		Xiaomi:  config.XiaomiConfig{UserID: "u", Token: "t"},
	}}}
	r := chi.NewRouter()
	r.Post("/api/cameras/{id}/xiaomi/control", s.handleXiaomiControl)
	// Unsupported model must be rejected before any network call.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/cameras/cam-x/xiaomi/control",
		strings.NewReader(`{"action":"spotlight","enabled":true}`)))
	require.Equal(t, http.StatusBadGateway, w.Code)
	require.Contains(t, w.Body.String(), "not supported")

	// Unknown action returns 400.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/cameras/cam-x/xiaomi/control",
		strings.NewReader(`{"action":"delete_camera"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
}
