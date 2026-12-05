package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/recorder"
)

// GB cameras get the observation payload on GET /time (not the old flat 400):
// device-managed clock, recorder jump counter, remedy hint (#GB-time-sync).
func TestCameraTimeStatus_GBObservation(t *testing.T) {
	t.Helper()
	db, store := setupTestDB(t)
	cfg := &config.Config{
		Storage: config.StorageConfig{RootDir: store.RootDir(), SegmentDuration: "30s"},
		Cleanup: config.CleanupConfig{RetentionDays: 30, CheckInterval: "1h", DiskThresholdPercent: 95},
		Cameras: []config.CameraConfig{
			{ID: "cam-1", Name: "Cam 1", Protocol: "onvif"},
			{ID: "gb-ch1", Name: "GB cam", Protocol: "gb28181"},
		},
	}
	camMgr := camera.NewCameraManager(cfg, store, db, "")
	fake := &fakeTimeSync{}
	h := NewHandler(db, store, noopAuthMW(), cfg, camMgr, nil, "", nil, nil, nil, nil, nil, fake)

	// The recorder counter feeds the payload: bump it 3 times for the GB id.
	for range 3 {
		recorder.RecordRTPClockJump("gb-ch1")
	}

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/cameras/gb-ch1/time", nil, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("gb status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{
		`"gb_camera":true`,
		`"available":false`,
		`"reason":"device_managed_time"`,
		`"rtp_clock_jumps":3`,
		`"sntp_enabled":true`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("payload missing %s in %s", want, body)
		}
	}

	// ONVIF camera keeps the live status flow (fake returns cam-1 status).
	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/cameras/cam-1/time", nil, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("onvif status = %d: %s", rr.Code, rr.Body.String())
	}

	// Writes stay ONVIF-only for GB cameras.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/cameras/gb-ch1/time/sync", nil, "", "")
	if rr.Code != http.StatusBadRequest {
		t.Errorf("gb write = %d, want 400", rr.Code)
	}
}
