package api

// Preset patrol endpoint tests (#1443): config round-trip, validation and
// the start/stop lifecycle against a wired engine.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/patrol"
	"github.com/stretchr/testify/require"
)

// newPatrolTestHandler builds a handler with one ONVIF camera carrying a
// patrol block plus a wired engine whose presets/goTo are in-memory fakes.
func newPatrolTestHandler(t *testing.T) (*Handler, *patrol.Manager, *[]string) {
	t.Helper()
	db, store := setupTestDB(t)
	ctx := t.Context()
	require.NoError(t, db.UpsertCamera(ctx, "onvif-cam", "ONVIF Camera", "onvif", "", "onvif://sn-1", "", "", "", "", "", ""))
	cfg := &config.Config{
		Storage: config.StorageConfig{RootDir: store.RootDir(), SegmentDuration: "30s"},
		Cleanup: config.CleanupConfig{RetentionDays: 30, CheckInterval: "1h"},
		Cameras: []config.CameraConfig{
			{ID: "onvif-cam", Name: "ONVIF Camera", Protocol: "onvif", URL: "onvif://sn-1"},
		},
	}
	camMgr := camera.NewCameraManager(cfg, store, db, "")
	h := NewHandler(db, store, noopAuthMW(), cfg, camMgr, nil, "", nil, nil, nil, nil, nil, nil)

	var gotoCalls []string
	pm := patrol.New(nil)
	pm.Config = func(string) *config.PatrolConfig {
		for i := range cfg.Cameras {
			if cfg.Cameras[i].ID == "onvif-cam" {
				return cfg.Cameras[i].Patrol
			}
		}
		return nil
	}
	pm.Presets = func(context.Context, string) ([]onvif.PTZPreset, error) {
		return []onvif.PTZPreset{{Token: "1", Name: "door"}, {Token: "2", Name: "yard"}}, nil
	}
	pm.GoTo = func(_ context.Context, _ string, token string) error {
		gotoCalls = append(gotoCalls, token)
		return nil
	}
	h.SetPatrolManager(pm)
	return h, pm, &gotoCalls
}

func patrolRequest(t *testing.T, h *Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.Routes().ServeHTTP(w, req)
	return w
}

func TestPatrolGetReportsConfigAndCapability(t *testing.T) {
	h, _, _ := newPatrolTestHandler(t)
	h.config.Cameras[0].Patrol = &config.PatrolConfig{
		Enabled: true,
		Steps:   []config.PatrolStep{{PresetToken: "1"}},
	}
	w := patrolRequest(t, h, http.MethodGet, "/api/cameras/onvif-cam/patrol", "")
	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Config *config.PatrolConfig `json:"config"`
		Status patrol.Status        `json:"status"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotNil(t, resp.Config)
	require.True(t, resp.Config.Enabled)
	require.Equal(t, patrol.StateStopped, resp.Status.State)
}

func TestPatrolPutRejectsBadMode(t *testing.T) {
	h, _, _ := newPatrolTestHandler(t)
	w := patrolRequest(t, h, http.MethodPut, "/api/cameras/onvif-cam/patrol",
		`{"enabled":true,"mode":"sometimes","steps":[{"preset":"1"}]}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPatrolPutRoundTrip(t *testing.T) {
	h, _, _ := newPatrolTestHandler(t)
	w := patrolRequest(t, h, http.MethodPut, "/api/cameras/onvif-cam/patrol",
		`{"enabled":true,"steps":[{"preset":"1","dwell":15},{"preset":"2"}],"return_home":true}`)
	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Config *config.PatrolConfig `json:"config"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotNil(t, resp.Config)
	require.Len(t, resp.Config.Steps, 2)
	require.Equal(t, 15, resp.Config.Steps[0].DwellSec)
	require.True(t, resp.Config.ReturnHome)
}

func TestPatrolStartStopLifecycle(t *testing.T) {
	h, pm, gotoCalls := newPatrolTestHandler(t)
	h.config.Cameras[0].Patrol = &config.PatrolConfig{
		Enabled:    true,
		Mode:       "nvr",
		Steps:      []config.PatrolStep{{PresetToken: "1"}, {PresetToken: "2"}},
		ReturnHome: true,
	}

	w := patrolRequest(t, h, http.MethodPost, "/api/cameras/onvif-cam/patrol/start", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, patrol.StateRunning, pm.Status("onvif-cam").State)

	// Starting again conflicts.
	w = patrolRequest(t, h, http.MethodPost, "/api/cameras/onvif-cam/patrol/start", "")
	require.Equal(t, http.StatusConflict, w.Code)

	// Stop recalls home (return_home=true) and reports stopped.
	w = patrolRequest(t, h, http.MethodPost, "/api/cameras/onvif-cam/patrol/stop", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, patrol.StateStopped, pm.Status("onvif-cam").State)
	require.Equal(t, []string{"1"}, *gotoCalls)
}

func TestPatrolStartWithoutConfigConflicts(t *testing.T) {
	h, _, _ := newPatrolTestHandler(t)
	w := patrolRequest(t, h, http.MethodPost, "/api/cameras/onvif-cam/patrol/start", "")
	require.Equal(t, http.StatusConflict, w.Code)
}
