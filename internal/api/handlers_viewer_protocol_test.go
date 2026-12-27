package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/viewer"
	"github.com/stretchr/testify/require"
)

// 2026-12-27：远程 viewer 路径下 /api/viewer/cameras 缺 protocol 字段，
// 导致 App 的 _resolvePtz() 把 xiaomi / gb28181 相机判成无云台，全屏不显示 PTZ。
func TestViewerCamerasIncludesProtocol(t *testing.T) {
	h, _, _ := setupP2PTestHandler(t)
	require.NoError(t, h.db.UpsertCamera(
		t.Context(), "cam-xiaomi", "7-8楼转角", "xiaomi", "h264",
		"xiaomi://cam-xiaomi", "", "", "", "", "", "",
	))

	req := httptest.NewRequest(http.MethodGet, "/api/viewer/cameras", nil)
	req = req.WithContext(middleware.WithViewer(req.Context(), &viewer.Session{}))
	rr := httptest.NewRecorder()
	h.handleViewerCameras(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	var body struct {
		Cameras []map[string]any `json:"cameras"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Len(t, body.Cameras, 1)
	require.Equal(t, "xiaomi", body.Cameras[0]["protocol"],
		"viewer 相机列表必须带 protocol 供 App 判定 PTZ 能力")
}
