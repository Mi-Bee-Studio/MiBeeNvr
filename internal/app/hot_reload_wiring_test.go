package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

// TestBuildAppDeps_SettingsHotWiring pins the production wiring behind the
// Settings hot paths: the cleanup sweeper and the WebDAV server must be handed
// to the API handler BEFORE the router is built (systemapi snapshots its Deps
// at route registration). Both setters existed but were never called, so
// WebDAV edits answered restart_required=true and cleanup edits silently did
// nothing until the next NVR restart.
func TestBuildAppDeps_SettingsHotWiring(t *testing.T) {
	cfg, dir := minimalConfig(t)
	cfg.APIKeys = []config.APIKeyConfig{{Name: "test", Key: "mbv_hotwire"}}

	deps, cleanup, err := buildAppDeps(cfg, filepath.Join(dir, "mibee-nvr.yaml"))
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()

	put := func(body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer mbv_hotwire")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		deps.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s = %d %q", body, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode PUT %s: %v", body, err)
		}
		return out
	}

	if out := put(`{"webdav":{"read_write":true}}`); out["restart_required"] != false {
		t.Fatalf("webdav read_write must apply live, got restart_required=%v", out["restart_required"])
	}
	if out := put(`{"cleanup":{"retention_days":14}}`); out["restart_required"] != false {
		t.Fatalf("cleanup must apply live, got restart_required=%v", out["restart_required"])
	}
}

// TestMergeSchedulerLazilyBuildsTimelapseManager pins the runtime-enable path:
// a camera with no timelapse config at boot gets a scheduler entry when the
// user enables timelapse in Settings, and the scheduled pass must build the
// manager from the live config. Before the fix the boot-time map was the only
// source, so the pass failed with "no manager for camera".
func TestMergeSchedulerLazilyBuildsTimelapseManager(t *testing.T) {
	cfg, dir := minimalConfig(t)
	cfg.Cameras = []config.CameraConfig{{
		ID: "cam-tl-hot", Name: "TL hot", Protocol: "rtsp",
		URL: "rtsp://127.0.0.1:1/stream", Encoding: "h264",
	}}
	deps, cleanup, err := buildAppDeps(cfg, filepath.Join(dir, "mibee-nvr.yaml"))
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()
	if deps.mergeRunFunc == nil {
		t.Fatal("merge run function not wired")
	}

	// Simulate PUT /api/cameras/{id}/timelapse enabling it after boot (the
	// camera manager reads the same cfg pointer).
	cfg.Cameras[0].Timelapse = &config.CameraTimelapseConfig{
		Interval:       "5s",
		MergeDuration:  "1h",
		MergeOutputFPS: 10,
	}
	if err := deps.mergeRunFunc(context.Background(), "cam-tl-hot", time.Now()); err != nil {
		t.Fatalf("scheduled merge after runtime enable: %v", err)
	}
}
