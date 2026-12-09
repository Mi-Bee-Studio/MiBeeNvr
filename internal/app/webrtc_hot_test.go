package app

import (
	"path/filepath"
	"testing"
)

// TestBuildAppDeps_WebRTCAlwaysRegistered pins the live-toggle contract for
// WebRTC: the manager is constructed even when streaming.webrtc.enabled is
// false at boot, so the Settings toggle can turn WHEP on without a restart
// (the handler gates each request on the live config). Before the fix the
// manager only existed when enabled in the YAML and enabling it from the UI
// silently did nothing until the next NVR restart.
func TestBuildAppDeps_WebRTCAlwaysRegistered(t *testing.T) {
	cfg, dir := minimalConfig(t) // minimalConfig explicitly disables WebRTC
	deps, cleanup, err := buildAppDeps(cfg, filepath.Join(dir, "mibee-nvr.yaml"))
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()

	if deps.webrtcMgr == nil {
		t.Fatal("WebRTC manager must exist even when disabled at boot")
	}
	a := New()
	if err := registerServices(a, deps); err != nil {
		t.Fatalf("registerServices: %v", err)
	}
	found := false
	for _, name := range a.Services() {
		if name == "webrtc" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("webrtc service must be registered even when disabled at boot")
	}
}
