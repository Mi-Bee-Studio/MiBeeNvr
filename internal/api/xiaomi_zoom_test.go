package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

func TestXiaomiUnifiedPTZZoomRoutesToCommand530(t *testing.T) {
	t.Parallel()
	db, store := setupTestDB(t)
	defer db.Close()
	ctx := t.Context()
	require.NoError(t, db.UpsertCamera(ctx, "xiaomi-cam", "Xiaomi Camera", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))
	cfg := &config.Config{
		Storage: config.StorageConfig{RootDir: store.RootDir(), SegmentDuration: "30s"},
		Cleanup: config.CleanupConfig{RetentionDays: 30, CheckInterval: "1h", DiskThresholdPercent: 95},
		Cameras: []config.CameraConfig{},
	}
	h := NewHandler(db, store, noopAuthMW(), cfg, nil, nil, "", nil, nil, nil, nil, nil, nil)

	var gotZoom float64
	SetXiaomiZoomForTest(h, func(cameraID string, zoom float64) error {
		require.Equal(t, "xiaomi-cam", cameraID)
		gotZoom = zoom
		return nil
	})

	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/cameras/xiaomi-cam/ptz/move",
		strings.NewReader(`{"mode":"continuous","pan":0,"tilt":0,"zoom":0.5}`), "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.InDelta(t, 5.0, gotZoom, 0.01)

	// Zoom without a capable camera hook returns an explicit error.
	h2 := NewHandler(db, store, noopAuthMW(), cfg, nil, nil, "", nil, nil, nil, nil, nil, nil)
	rr = doRequest(t, h2.Routes(), http.MethodPost, "/api/cameras/xiaomi-cam/ptz/move",
		strings.NewReader(`{"mode":"continuous","pan":0,"tilt":0,"zoom":0.5}`), "", "")
	require.Equal(t, http.StatusServiceUnavailable, rr.Code)
	require.Contains(t, rr.Body.String(), "not connected")
}
