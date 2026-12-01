package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetupGuideAndComplete(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })

	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Storage.RootDir = dir
	cfg.Storage.DBPath = filepath.Join(dir, "mibee-nvr.db")
	cfg.Cameras = []config.CameraConfig{{ID: "cam-a", Encoding: "h264"}, {ID: "cam-b", Encoding: "h265"}}
	cfgPath := filepath.Join(dir, "mibee-nvr.yaml")
	h := NewHandler(db, store, noopAuthMW(), cfg, nil, nil, cfgPath, nil, nil, nil, nil, nil, nil)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/setup/guide", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	body := rr.Body.String()
	assert.Contains(t, body, `"completed":false`)
	assert.Contains(t, body, `"count":2`)
	assert.Contains(t, body, `"protocol":"flv"`, "http page prefers flv for h264")
	assert.Contains(t, body, `"recording":true`)
	assert.Contains(t, body, `"https_enabled":false`)

	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/setup/complete", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.True(t, cfg.Setup.Completed)

	raw, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "completed: true")

	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/setup/guide", nil, "", "")
	assert.Contains(t, rr.Body.String(), `"completed":true`)
}

func TestSetupGuideSecurityRecommendation(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Storage.RootDir = dir
	cfg.Server.TLSListen = ":9443"
	cfg.Cameras = []config.CameraConfig{{ID: "cam-a", Encoding: "h264"}}
	h := NewHandler(db, store, noopAuthMW(), cfg, nil, nil, filepath.Join(dir, "mibee-nvr.yaml"), nil, nil, nil, nil, nil, nil)
	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/setup/guide", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), `"https_enabled":true`)
	assert.True(t, strings.Contains(rr.Body.String(), `"protocol":"webrtc"`), "https unlocks webrtc for h264")
}
