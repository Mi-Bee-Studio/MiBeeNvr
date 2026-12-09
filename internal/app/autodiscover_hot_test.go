package app

import "testing"

// TestBuildAppDeps_AutoDiscoverAlwaysRegistered pins the hot-reload contract:
// the auto-discover service is registered even when disabled at boot (so the
// settings PUT can start it later) and the handler carries the apply hook.
// Before the fix the service only existed when enabled in the YAML, so turning
// it on from the UI silently did nothing until the next NVR restart.
func TestBuildAppDeps_AutoDiscoverAlwaysRegistered(t *testing.T) {
	t.Helper()
	cfg, configPath := minimalConfig(t)
	cfg.AutoDiscover.Enabled = nil // default OFF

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
}
