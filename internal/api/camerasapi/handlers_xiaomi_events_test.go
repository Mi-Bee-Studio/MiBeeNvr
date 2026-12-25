package camerasapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestXiaomiEventsHandlerValidation(t *testing.T) {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(t.Context()))
	require.NoError(t, db.UpsertCamera(t.Context(), "cam-x", "Xiaomi", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))
	s := &server{deps: Deps{
		DB:     db,
		Config: &config.Config{Cameras: []config.CameraConfig{{ID: "cam-x", DID: "12345"}}},
	}}
	r := chi.NewRouter()
	r.Get("/api/cameras/{id}/xiaomi/events", s.handleXiaomiEvents)
	r.Get("/api/cameras/{id}/xiaomi/events/image", s.handleXiaomiEventImage)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/cameras/cam-x/xiaomi/events/image", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "fileId")
}
