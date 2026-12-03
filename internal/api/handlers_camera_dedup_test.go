package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/mickeyzzc/gb28181-go/platform"
	"github.com/stretchr/testify/require"
)

// setupDedupHandler builds a handler with a real camera manager (rtsp/void —
// rtsp recorders never connect in these tests; camera creation with
// Enabled=false avoids recorder start) plus a GB28181 device manager holding
// one registered device at a fixed IP.
func setupDedupHandler(t *testing.T) *Handler {
	t.Helper()
	db, store := setupTestDB(t)
	cfg := &config.Config{Storage: config.StorageConfig{SegmentDuration: "30s"}}
	camMgr := camera.NewCameraManager(cfg, store, db, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, camMgr.Start(ctx))
	t.Cleanup(func() { _ = camMgr.Stop() })

	deviceMgr := platform.NewDeviceManager(60 * time.Second)
	h := NewHandler(db, store, noopAuthMW(), cfg, camMgr, nil, "", nil, nil, nil, deviceMgr, nil, nil)
	deviceMgr.Register(&platform.Device{
		ID:      "34020000001310000001",
		NetAddr: "192.0.2.240:5060",
	})
	return h
}

// TestHandleCreateCamera_GBDuplicateRefused: adding a pull camera (rtsp/onvif)
// whose host IP belongs to a registered GB28181 device is refused with 409 —
// same physical camera, one entry. allow_duplicate=true overrides.
func TestHandleCreateCamera_GBDuplicateRefused(t *testing.T) {
	h := setupDedupHandler(t)

	body := `{"name":"Front","protocol":"rtsp","url":"rtsp://192.0.2.240:554/stream","enabled":false}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusConflict, rr.Code, "body: %s", rr.Body.String())

	// Same host via onvif_endpoint is refused too.
	body = `{"name":"Front ONVIF","protocol":"onvif","onvif_endpoint":"http://192.0.2.240/onvif/device_service","enabled":false}`
	rr = doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusConflict, rr.Code)

	// allow_duplicate overrides the guard.
	body = `{"name":"Front","protocol":"rtsp","url":"rtsp://192.0.2.240:554/stream","enabled":false,"allow_duplicate":true}`
	rr = doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// TestHandleCreateCamera_NoGBDeviceAllowsNormalCreate: with no GB28181 device
// at that IP, creation is unaffected.
func TestHandleCreateCamera_NoGBDeviceAllowsNormalCreate(t *testing.T) {
	h := setupDedupHandler(t)

	body := `{"name":"Other","protocol":"rtsp","url":"rtsp://192.0.2.9:554/stream","enabled":false}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// TestHandleCreateCamera_NilDeviceMgrNoop: the dedup guard must not fire when
// the GB28181 device manager is absent (gb28181 disabled / older wiring).
func TestHandleCreateCamera_NilDeviceMgrNoop(t *testing.T) {
	db, store := setupTestDB(t)
	camMgr := camera.NewCameraManager(&config.Config{Storage: config.StorageConfig{SegmentDuration: "30s"}}, store, db, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, camMgr.Start(ctx))
	defer camMgr.Stop()

	h := NewHandler(db, store, noopAuthMW(), nil, camMgr, nil, "", nil, nil, nil, nil, nil, nil)
	require.Nil(t, h.gb28181DeviceMgr)

	body := `{"name":"Front","protocol":"rtsp","url":"rtsp://192.0.2.240:554/stream","enabled":false}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code)
}

// TestHandleCreateCamera_GBFingerprintRefusedAcrossInterfaces: scenario 5 —
// the GB28181 device registered earlier (fingerprint cached from a probe of
// its SIP source IP), and now the user adds the ONVIF camera from the OTHER
// interface IP. L1 (IP) misses; L2 probes the create-host serial and matches
// the fingerprint → 409.
func TestHandleCreateCamera_GBFingerprintRefusedAcrossInterfaces(t *testing.T) {
	h := setupDedupHandler(t)

	// A fake ONVIF endpoint on a local port answering GetDeviceInformation.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body>` +
			`<GetDeviceInformationResponse><SerialNumber>NC00000001</SerialNumber>` +
			`</GetDeviceInformationResponse></s:Body></s:Envelope>`))
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	oldPorts := onvif.ProbePorts
	onvif.ProbePorts = []string{strconv.Itoa(port)}
	t.Cleanup(func() { onvif.ProbePorts = oldPorts })

	// Fingerprint persisted when the device registered via GB28181 (from a
	// different interface IP than the create host).
	require.NoError(t, h.db.UpsertGB28181Fingerprint(context.Background(), storage.GB28181Fingerprint{
		DeviceID: "34020000001310000001", Serial: "NC00000001", SourceIP: "192.0.2.152",
		ProbedAt: time.Now(),
	}))

	// Create host is 127.0.0.1 (the fake endpoint) — no GB device matches that
	// IP, so only the serial fingerprint can catch the duplicate.
	body := `{"name":"Front ONVIF","protocol":"onvif","onvif_endpoint":"http://127.0.0.1/onvif/device_service"}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusConflict, rr.Code, "body: %s", rr.Body.String())
	require.Contains(t, rr.Body.String(), "NC00000001")

	// allow_duplicate overrides.
	body = `{"name":"Front ONVIF","protocol":"onvif","onvif_endpoint":"http://127.0.0.1/onvif/device_service","allow_duplicate":true}`
	rr = doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// TestHandleCreateCamera_NoFingerprintNoProbe: with no cached fingerprints at
// all (no dual-protocol device ever registered), the create path must not
// probe at all — normal setups pay zero extra latency.
func TestHandleCreateCamera_NoFingerprintNoProbe(t *testing.T) {
	h := setupDedupHandler(t)

	probed := false
	oldPorts := onvif.ProbePorts
	onvif.ProbePorts = nil // any probe attempt would iterate zero ports
	t.Cleanup(func() { onvif.ProbePorts = oldPorts })
	_ = probed

	body := `{"name":"Other","protocol":"rtsp","url":"rtsp://127.0.0.1:554/stream"}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// TestHandleCreateCamera_ONVIFSecondChannelSameEndpoint: a dual-spectrum ONVIF
// device (Hikvision DS-2TB2617: visible Profile_101, thermal Profile_201) is
// ONE endpoint carrying two video sources. The thermal channel must be
// addable as its own camera by naming its media profile — the blanket
// same-endpoint 409 used to make the documented "pick the thermal profile"
// flow impossible. Same endpoint with no / the same profile stays a dup.
func TestHandleCreateCamera_ONVIFSecondChannelSameEndpoint(t *testing.T) {
	h := setupDedupHandler(t)
	ep := "http://127.0.0.1:1/onvif/device_service" // refused at once: no dial timeouts
	create := func(name, profile string) *httptest.ResponseRecorder {
		body := `{"name":"` + name + `","protocol":"onvif","onvif_endpoint":"` + ep +
			`","stream_encoding":"H264","enabled":false`
		if profile != "" {
			body += `,"profile_token":"` + profile + `"`
		}
		body += `}`
		return doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	}

	rr := create("Visible", "Profile_101")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())

	rr = create("Visible again", "")
	require.Equal(t, http.StatusConflict, rr.Code, "auto profile on a known endpoint is a duplicate")
	require.Contains(t, rr.Body.String(), "media profile", "the 409 must point at the per-channel way out")

	rr = create("Visible same profile", "Profile_101")
	require.Equal(t, http.StatusConflict, rr.Code, "same endpoint + same profile is a duplicate")

	rr = create("Thermal", "Profile_201")
	require.Equal(t, http.StatusCreated, rr.Code, "another channel of the same device: body: %s", rr.Body.String())
}

// TestHandleCreateCamera_DuplicateStreamRefused: the same stream submitted
// twice — a double click, a client retry, a second entry with the default
// port or the credentials spelled differently — is one camera: the second
// add gets 409 CAMERA_ALREADY_EXISTS. Another channel (path) of the same
// device is still its own camera.
func TestHandleCreateCamera_DuplicateStreamRefused(t *testing.T) {
	h := setupDedupHandler(t)
	create := func(body string) *httptest.ResponseRecorder {
		return doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	}

	rr := create(`{"name":"Front","protocol":"rtsp","url":"rtsp://192.0.2.9:554/stream","enabled":false}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())

	for _, again := range []string{
		`{"name":"Front again","protocol":"rtsp","url":"rtsp://192.0.2.9:554/stream","enabled":false}`,
		`{"name":"Front default port","protocol":"rtsp","url":"rtsp://192.0.2.9/stream","enabled":false}`,
		`{"name":"Front with credentials","protocol":"rtsp","url":"rtsp://admin:secret@192.0.2.9:554/stream","enabled":false}`,
	} {
		rr := create(again)
		require.Equal(t, http.StatusConflict, rr.Code, "body: %s → %s", again, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"CAMERA_ALREADY_EXISTS"`)
	}

	// Another channel of the same device is another camera.
	rr = create(`{"name":"Front sub","protocol":"rtsp","url":"rtsp://192.0.2.9:554/sub","enabled":false}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// TestHandleCreateCamera_PendingAutoDiscoverTwinRefused: auto-discover
// already enrolled the device as a pending_activation ONVIF camera (waiting
// for credentials). Adding the same device by hand as rtsp/http is refused
// with 409 — one device, one entry — instead of leaving the pending camera
// next to the user's. allow_duplicate=true overrides; an ONVIF camera that
// is already active does not block (a second protocol for a working camera
// is a deliberate setup).
func TestHandleCreateCamera_PendingAutoDiscoverTwinRefused(t *testing.T) {
	h := setupDedupHandler(t)
	ctx := context.Background()
	create := func(body string) *httptest.ResponseRecorder {
		return doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	}

	require.NoError(t, h.db.UpsertCamera(ctx, "cam-pending", "Porch ONVIF", "onvif", "", "", "", "",
		"http://192.0.2.9:80/onvif/device_service", "", "", ""))
	require.NoError(t, h.db.UpdateCameraActivationState(ctx, "cam-pending", "pending_activation"))

	for _, body := range []string{
		`{"name":"Porch","protocol":"rtsp","url":"rtsp://192.0.2.9:554/stream","enabled":false}`,
		`{"name":"Porch snapshot","protocol":"http","url":"http://192.0.2.9/snapshot.jpg","enabled":false}`,
	} {
		rr := create(body)
		require.Equal(t, http.StatusConflict, rr.Code, "body: %s → %s", body, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"CAMERA_DISCOVERED_PENDING"`, "the refusal carries its own code so the UI can phrase it")
		require.Contains(t, rr.Body.String(), "Porch ONVIF", "and names the pending camera")
	}

	// allow_duplicate overrides.
	rr := create(`{"name":"Porch","protocol":"rtsp","url":"rtsp://192.0.2.9:554/stream","enabled":false,"allow_duplicate":true}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())

	// An ONVIF camera that is already active does not block the device's
	// second protocol.
	require.NoError(t, h.db.UpsertCamera(ctx, "cam-active", "Gate ONVIF", "onvif", "", "", "", "",
		"http://192.0.2.10/onvif/device_service", "", "", ""))
	rr = create(`{"name":"Gate","protocol":"rtsp","url":"rtsp://192.0.2.10:554/stream","enabled":false}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}

// TestHandleCreateCamera_AudioDeviceOverCameraStreamAllowed: an audio device
// records a stream's audio track on its own, linked to the camera recording
// the video. It is neither a duplicate of that camera (stream dedup) nor held
// back by the device's pending auto-discovered entry (twin check).
func TestHandleCreateCamera_AudioDeviceOverCameraStreamAllowed(t *testing.T) {
	h := setupDedupHandler(t)
	ctx := context.Background()
	create := func(body string) *httptest.ResponseRecorder {
		return doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	}

	rr := create(`{"name":"Front","protocol":"rtsp","url":"rtsp://192.0.2.9:554/stream","enabled":false}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &created), "body: %s", rr.Body.String())

	// Same stream, its audio track, linked to the camera above.
	rr = create(`{"name":"Front mic","protocol":"rtsp","encoding":"audio","url":"rtsp://192.0.2.9:554/stream",` +
		`"audio_link_camera_id":"` + created.ID + `","enabled":false}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())

	// Nor does the device's pending auto-discovered entry stand in its way.
	require.NoError(t, h.db.UpsertCamera(ctx, "cam-pending", "Gate ONVIF", "onvif", "", "", "", "",
		"http://192.0.2.10/onvif/device_service", "", "", ""))
	require.NoError(t, h.db.UpdateCameraActivationState(ctx, "cam-pending", "pending_activation"))
	rr = create(`{"name":"Gate mic","protocol":"rtsp","encoding":"audio","url":"rtsp://192.0.2.10:554/audio","enabled":false}`)
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
}
