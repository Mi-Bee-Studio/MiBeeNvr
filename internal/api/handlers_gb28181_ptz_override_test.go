package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mickeyzzc/gb28181-go/platform"
	"github.com/stretchr/testify/require"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

// A PTZ camera whose catalog entry reports PTZType 0 is refused by the API
// contract check (404 "PTZ not supported"). The camera bound to the channel
// can override that verdict through gb28181.ptz_type — the escape hatch for
// devices that under-report their capability.

const (
	ptzOverrideDev = "34020000001310000001"
	ptzOverrideCh  = "34020000001320000002"
)

// setupPTZOverrideHandler wires a handler with a real camera manager and a GB
// device whose channel reports PTZType 0 in its catalog.
func setupPTZOverrideHandler(t *testing.T) (*Handler, *fakePTZSender, *camera.CameraManager) {
	t.Helper()
	db, store := setupTestDB(t)
	cfg := &config.Config{Storage: config.StorageConfig{SegmentDuration: "30s"}}
	camMgr := camera.NewCameraManager(cfg, store, db, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, camMgr.Start(ctx))
	t.Cleanup(func() { _ = camMgr.Stop() })

	deviceMgr := platform.NewDeviceManager(60 * time.Second)
	sessionMgr := platform.NewSessionManager(platform.NewPortManager(30000, 30100), "3402000000")
	h := NewHandler(db, store, noopAuthMW(), cfg, camMgr, nil, "", nil, nil, nil, deviceMgr, sessionMgr, nil)
	deviceMgr.Register(&platform.Device{ID: ptzOverrideDev, Name: "PTZ camera that under-reports", NetAddr: "192.0.2.50:5060"})
	deviceMgr.RegisterChannel(ptzOverrideDev, &platform.Channel{ID: ptzOverrideCh, Name: "Catalog says no PTZ", Parental: 1, PTZType: 0})

	sender := &fakePTZSender{}
	h.SetGB28181PTZ(platform.NewPTZController(deviceMgr, sender))
	return h, sender, camMgr
}

func ptzCall(t *testing.T, h *Handler, direction string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"direction":"` + direction + `"}`
	return doRequest(t, h.Routes(), http.MethodPost, "/api/gb28181/channels/"+ptzOverrideCh+"/ptz", strings.NewReader(body), "", "")
}

// saveGBBinding creates (POST) or updates (PUT) the camera bound to the
// channel, sending gb28181.ptz_type only when ptzType >= 0. Returns the id.
func saveGBBinding(t *testing.T, h *Handler, method, id string, ptzType int) string {
	t.Helper()
	payload := `{"name":"Front gate","protocol":"gb28181","enabled":false,"gb28181":{"device_id":"` +
		ptzOverrideDev + `","channel_id":"` + ptzOverrideCh + `"`
	if ptzType >= 0 {
		payload += `,"ptz_type":` + strconv.Itoa(ptzType)
	}
	payload += `}}`
	path := "/api/cameras/" + id
	rr := doRequest(t, h.Routes(), method, path, strings.NewReader(payload), "", "")
	require.Contains(t, []int{http.StatusCreated, http.StatusOK}, rr.Code, "body: %s", rr.Body.String())
	var row struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &row), "body: %s", rr.Body.String())
	require.NotEmpty(t, row.ID)
	return row.ID
}

func TestAPI_GB28181_PTZ_CameraOverrideLiftsCatalogGate(t *testing.T) {
	h, sender, _ := setupPTZOverrideHandler(t)

	// The catalog verdict stands while no camera claims otherwise.
	require.Equal(t, http.StatusNotFound, ptzCall(t, h, platform.DirUp).Code, "no camera bound yet")

	id := saveGBBinding(t, h, http.MethodPost, "", 2)

	require.Equal(t, http.StatusOK, ptzCall(t, h, platform.DirUp).Code, "override 2 lifts the gate")
	require.Equal(t, ptzOverrideDev, sender.deviceID)
	require.Contains(t, sender.body, "<PTZCmd>")
	require.Equal(t, http.StatusOK, ptzCall(t, h, platform.DirZoomIn).Code, "override 2 allows zoom")

	// Pan/tilt only: directions pass, zoom is refused again.
	saveGBBinding(t, h, http.MethodPut, id, 1)
	require.Equal(t, http.StatusNotFound, ptzCall(t, h, platform.DirZoomIn).Code, "override 1 refuses zoom")
	require.Equal(t, http.StatusOK, ptzCall(t, h, platform.DirUp).Code, "override 1 allows directions")

	// A client that sends the binding without ptz_type keeps the stored value.
	saveGBBinding(t, h, http.MethodPut, id, -1)
	require.Equal(t, http.StatusOK, ptzCall(t, h, platform.DirUp).Code, "omitted ptz_type keeps the override")

	// An explicit 0 hands the verdict back to the catalog.
	saveGBBinding(t, h, http.MethodPut, id, 0)
	require.Equal(t, http.StatusNotFound, ptzCall(t, h, platform.DirUp).Code, "explicit 0 trusts the catalog")
}

func TestAPI_Camera_GB28181_PTZTypeOutOfRange(t *testing.T) {
	h, _, _ := setupPTZOverrideHandler(t)

	payload := `{"name":"Front gate","protocol":"gb28181","enabled":false,"gb28181":{"device_id":"` +
		ptzOverrideDev + `","channel_id":"` + ptzOverrideCh + `","ptz_type":7}}`
	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/cameras/", strings.NewReader(payload), "", "")
	require.Equal(t, http.StatusBadRequest, rr.Code, "body: %s", rr.Body.String())
}

// The probed sub-stream channel (#560) is engine-managed and not part of the
// API payload; saving the camera through the API must not wipe it.
func TestAPI_Camera_GB28181UpdateKeepsProbedSubChannel(t *testing.T) {
	h, _, camMgr := setupPTZOverrideHandler(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const subChannel = "34020000001320000003"
	id, err := camMgr.AddCamera(ctx, config.CameraConfig{
		ID:       "gb-sub-keep",
		Name:     "Sub channel probe",
		Protocol: "gb28181",
		GB28181: config.GB28181ChannelConfig{
			DeviceID:     ptzOverrideDev,
			ChannelID:    ptzOverrideCh,
			SubChannelID: subChannel,
		},
	})
	require.NoError(t, err)

	saveGBBinding(t, h, http.MethodPut, id, -1)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/cameras/"+id, nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code, "body: %s", rr.Body.String())
	var row struct {
		GB28181 struct {
			SubChannelID string `json:"sub_channel_id"`
		} `json:"gb28181"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &row))
	require.Equal(t, subChannel, row.GB28181.SubChannelID, "probed sub channel must survive an API save")
}
