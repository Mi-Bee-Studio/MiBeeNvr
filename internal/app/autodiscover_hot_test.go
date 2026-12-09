package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

// TestBuildAppDeps_AutoDiscoverAlwaysRegistered pins the hot-reload contract:
// the auto-discover service is registered even when disabled at boot, and the
// settings PUT applies the toggle through the live hook instead of answering
// restart_required. Before the fix the service only existed when enabled in
// the YAML, so turning it on from the UI silently did nothing until the next
// NVR restart.
func TestBuildAppDeps_AutoDiscoverAlwaysRegistered(t *testing.T) {
	t.Helper()
	cfg, dir := minimalConfig(t)
	// The settings PUT persists config, so this must be a real file path (the
	// minimalConfig second return is the storage root directory).
	configPath := filepath.Join(dir, "mibee-nvr.yaml")
	cfg.AutoDiscover.Enabled = nil // default OFF
	cfg.APIKeys = []config.APIKeyConfig{{Name: "test", Key: "mbv_adh"}}

	deps, cleanup, err := buildAppDeps(cfg, configPath)
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()

	a := New()
	if err := registerServices(a, deps); err != nil {
		t.Fatalf("registerServices: %v", err)
	}

	found := false
	for _, name := range a.Services() {
		if name == "autodiscover" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("autodiscover service must be registered even when disabled at boot")
	}
	if deps.onAutoDiscoverChanged == nil {
		t.Fatal("auto-discover apply hook is not wired")
	}
	if !deps.handler.HasOnAutoDiscoverChanged() {
		t.Fatal("api handler has no auto-discover hot-reload hook")
	}

	// End-to-end through the real router: the PUT applies live.
	put := func(body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/settings/auto-discover", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer mbv_adh")
		rec := serve(deps.router, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT auto-discover = %d %q", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response: %v (%q)", err, rec.Body.String())
		}
		return out
	}
	if out := put(`{"enabled":true}`); out["restart_required"] != false {
		t.Fatalf("enabling auto-discover must apply live, got restart_required=%v", out["restart_required"])
	}
	if !cfg.AutoDiscover.AutoDiscoverEnabled() {
		t.Fatal("config not updated after enabling")
	}
	if out := put(`{"enabled":false}`); out["restart_required"] != false {
		t.Fatalf("disabling auto-discover must apply live, got restart_required=%v", out["restart_required"])
	}
	if cfg.AutoDiscover.AutoDiscoverEnabled() {
		t.Fatal("config not updated after disabling")
	}
}
