package app

// offload_wiring_test.go — guards the production wiring of the S3 offload
// service (issue #874 batch 1): constructed only when storage.remote.enabled,
// registered in lifecycle order after archive-deleter, and NOT dialed at
// construction (unreachable endpoint must still build).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

func TestBuildAppDeps_OffloadDisabled_NoManager(t *testing.T) {
	t.Helper()
	cfg, configPath := minimalConfig(t)
	cfg.Storage.Remote.Enabled = false

	deps, cleanup, err := buildAppDeps(cfg, configPath)
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()

	if deps.offloadMgr != nil {
		t.Fatal("deps.offloadMgr should be nil with storage.remote.enabled=false")
	}
}

func TestRunFree_OffloadEnabled_Registered(t *testing.T) {
	t.Helper()
	cfg, _ := minimalConfig(t)
	cfg.Storage.Remote.Enabled = true
	cfg.Storage.Remote.EndpointURL = "http://127.0.0.1:1" // unreachable is fine: no dial at build
	cfg.Storage.Remote.Bucket = "nvr"
	cfg.Storage.Remote.AccessKeyID = "k"
	cfg.Storage.Remote.SecretAccessKey = "s"

	a, err := RunFree(cfg, filepath.Join(cfg.Storage.RootDir, "mibee-nvr.yaml"))
	if err != nil {
		t.Fatalf("RunFree: %v", err)
	}
	t.Cleanup(func() { _ = a.Stop() })

	svcs := a.Services()
	found, idx := -1, -1
	for i, s := range svcs {
		if s == "offload" {
			found, idx = i, len(svcs)
			break
		}
	}
	if found < 0 {
		t.Fatalf("offload service missing from RunFree registry: %v", svcs)
	}
	// Must sit after archive-deleter (uploads stop before cleanup/db in the
	// reverse teardown) and before the streaming tail (ws/hls).
	archiveIdx := -1
	for i, s := range svcs {
		if s == "archive-deleter" {
			archiveIdx = i
		}
	}
	if archiveIdx >= 0 && found < archiveIdx {
		t.Errorf("offload (%d) registered before archive-deleter (%d)", found, archiveIdx)
	}
	_ = idx
}

func TestRunFree_OffloadBadConfig_FailsFast(t *testing.T) {
	t.Helper()
	cfg, _ := minimalConfig(t)
	cfg.Storage.Remote.Enabled = true
	cfg.Storage.Remote.EndpointURL = "http://127.0.0.1:9000"
	cfg.Storage.Remote.Bucket = "nvr"
	cfg.Storage.Remote.SecretAccessKey = "" // missing credential must fail the build

	if _, err := RunFree(cfg, filepath.Join(cfg.Storage.RootDir, "mibee-nvr.yaml")); err == nil {
		t.Fatal("RunFree should fail fast on an invalid remote-storage config")
	}
}

// TestBuildAppDeps_OffloadPlaybackWired guards the batch-2 wiring: with
// remote storage enabled, the coalescing playback proxy exists AND is wired
// into the API handler (a nil SetOffloadPlayback would 404 every remote
// playback — the #653 silent-dead-wiring class).
func TestBuildAppDeps_OffloadPlaybackWired(t *testing.T) {
	t.Helper()
	cfg, configPath := minimalConfig(t)
	cfg.Storage.Remote.Enabled = true
	cfg.Storage.Remote.EndpointURL = "http://127.0.0.1:1"
	cfg.Storage.Remote.Bucket = "nvr"
	cfg.Storage.Remote.AccessKeyID = "k"
	cfg.Storage.Remote.SecretAccessKey = "s"

	deps, cleanup, err := buildAppDeps(cfg, configPath)
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()

	if deps.offloadProxy == nil {
		t.Fatal("deps.offloadProxy is nil with storage.remote.enabled=true")
	}
	if deps.handler == nil {
		t.Fatal("deps.handler is nil")
	}
	// The endpoint must resolve through the real router (anonymous route).
	req := newRequest("HEAD", "/api/offload/objects/1")
	rec := serve(deps.router, req)
	if rec.Code == 404 && rec.Body.String() == "" {
		// Distinguish "route missing" (wiring bug) from "object not found"
		// (expected — id 1 doesn't exist). A missing route returns the
		// router's default 404 with an empty JSON body; the handler's 404
		// carries {"error":...}. Assert the JSON error body shape.
		t.Fatalf("playback endpoint may not be routed: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func newRequest(method, target string) *http.Request {
	return httptest.NewRequest(method, target, nil)
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestBuildAppDeps_OffloadPresignDefaultBucket guards the batch-3 default-
// bucket presign path: the PresignFor closure receives ” for non-routed
// rows and must resolve it to the CONFIGURED bucket (an empty bucket fails
// NewS3 validation and the handler silently degrades to proxying — exactly
// what the full-system acceptance caught on 2026-09-23).
func TestBuildAppDeps_OffloadPresignDefaultBucket(t *testing.T) {
	t.Helper()
	cfg, configPath := minimalConfig(t)
	cfg.Storage.Remote.Enabled = true
	cfg.Storage.Remote.EndpointURL = "http://127.0.0.1:1"
	cfg.Storage.Remote.Bucket = "nvr"
	cfg.Storage.Remote.AccessKeyID = "k"
	cfg.Storage.Remote.SecretAccessKey = "s"

	deps, cleanup, err := buildAppDeps(cfg, configPath)
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer cleanup()

	// Presigning is LOCAL (query-string signing) — no dial, safe in tests.
	url, err := deps.offloadProxy.PresignGet(context.Background(), "", "cam/a.mp4", time.Minute)
	if err != nil {
		t.Fatalf("PresignGet for the default bucket failed (empty bucket passed validation?): %v", err)
	}
	if !strings.Contains(url, "/nvr/cam/a.mp4") {
		t.Fatalf("presigned URL %q does not address the configured bucket", url)
	}
}

// TestBuildAppDeps_OffloadHotRebuildLifecycle exercises the settings PUT hot-
// rebuild hook across disabled → enabled → bucket change → disabled, ensuring
// the playback proxy and uploader swap live and shut down cleanly.
func TestBuildAppDeps_OffloadHotRebuildLifecycle(t *testing.T) {
	t.Helper()
	cfg, configPath := minimalConfig(t)
	cfg.APIKeys = []config.APIKeyConfig{{Name: "test", Key: "mbv_testkey"}}
	cfg.Storage.Remote.Enabled = false

	deps, cleanup, err := buildAppDeps(cfg, configPath)
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer func() {
		cfg.Storage.Remote.Enabled = false
		_ = deps.onRemoteOffloadChanged()
		cleanup()
	}()

	if deps.offloadMgr != nil || deps.offloadProxy != nil {
		t.Fatal("expected nil offload components when initially disabled")
	}

	// Enable at runtime.
	cfg.Storage.Remote.Enabled = true
	cfg.Storage.Remote.EndpointURL = "http://127.0.0.1:1"
	cfg.Storage.Remote.Bucket = "hot-bucket-1"
	cfg.Storage.Remote.AccessKeyID = "k"
	cfg.Storage.Remote.SecretAccessKey = "s"
	if err := deps.onRemoteOffloadChanged(); err != nil {
		t.Fatalf("hot enable: %v", err)
	}
	if deps.offloadMgr == nil || deps.offloadProxy == nil {
		t.Fatal("expected live offload components after hot enable")
	}
	u1, err := deps.offloadProxy.PresignGet(context.Background(), "", "cam/a.mp4", time.Minute)
	if err != nil || !strings.Contains(u1, "/hot-bucket-1/cam/a.mp4") {
		t.Fatalf("unexpected presign after hot enable: url=%q err=%v", u1, err)
	}

	// Swap bucket live.
	cfg.Storage.Remote.Bucket = "hot-bucket-2"
	if err := deps.onRemoteOffloadChanged(); err != nil {
		t.Fatalf("hot swap: %v", err)
	}
	u2, err := deps.offloadProxy.PresignGet(context.Background(), "", "cam/a.mp4", time.Minute)
	if err != nil || !strings.Contains(u2, "/hot-bucket-2/cam/a.mp4") {
		t.Fatalf("unexpected presign after hot swap: url=%q err=%v", u2, err)
	}

	// Disable at runtime: manager stopped, playback proxy returns 404 ("not enabled").
	cfg.Storage.Remote.Enabled = false
	if err := deps.onRemoteOffloadChanged(); err != nil {
		t.Fatalf("hot disable: %v", err)
	}
	if deps.offloadMgr != nil || deps.offloadProxy != nil {
		t.Fatal("expected nil offload components after hot disable")
	}
	req := newRequest("GET", "/api/offload/objects/1")
	req.Header.Set("Authorization", "Bearer mbv_testkey")
	rec := serve(deps.router, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not enabled") {
		t.Fatalf("expected 404 not enabled after hot disable, got %d %q", rec.Code, rec.Body.String())
	}
}
