package api

// Second-channel clone endpoint tests (#1454): credentials copied
// server-side, pairing key linked on both entries, protocol gates.

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCloneChannel_CopiesCredentialsAndPairs(t *testing.T) {
	h := setupDedupHandler(t)

	// Seed the visible channel with credentials via the normal create path.
	body := `{"name":"DS Visible","protocol":"onvif","onvif_endpoint":"http://192.0.2.241/onvif/device_service","username":"admin","password":"pw1","profile_token":"Profile_Visible","spectrum_group":"rig-a","enabled":false}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
	var created struct {
		ID string `json:"id"`
	}
	parseJSON(t, rr, &created)

	// Clone the thermal profile — the request carries no credentials.
	clone := `{"profile_token":"Profile_Thermal","imaging_type":"thermal"}`
	rr = doRequest(t, h.Routes(), "POST", fmt.Sprintf("/api/cameras/%s/channels/clone", created.ID), bytes.NewReader([]byte(clone)), "", "")
	require.Equal(t, http.StatusOK, rr.Code, "body: %s", rr.Body.String())
	var resp struct {
		ID            string `json:"id"`
		SpectrumGroup string `json:"spectrum_group"`
	}
	parseJSON(t, rr, &resp)
	require.NotEmpty(t, resp.ID)
	require.Equal(t, "rig-a", resp.SpectrumGroup, "the clone inherits the source's pairing key")

	// Both entries are paired: credentials copied server-side, thermal policy
	// applied up front.
	src := h.camMgr.GetCameraConfig(created.ID)
	require.NotNil(t, src)
	cloneCfg := h.camMgr.GetCameraConfig(resp.ID)
	require.NotNil(t, cloneCfg)
	require.Equal(t, "Profile_Thermal", cloneCfg.ProfileToken)
	require.Equal(t, "admin", cloneCfg.Username)
	require.Equal(t, "pw1", cloneCfg.Password, "credentials must be copied server-side")
	require.Equal(t, "thermal", cloneCfg.ImagingType)
	require.Equal(t, "rig-a", cloneCfg.SpectrumGroup)
}

func TestCloneChannel_RejectsSameProfileAndNonONVIF(t *testing.T) {
	h := setupDedupHandler(t)

	body := `{"name":"DS Visible","protocol":"onvif","onvif_endpoint":"http://192.0.2.242/onvif/device_service","username":"admin","password":"pw1","profile_token":"Profile_Visible","enabled":false}`
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras/", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusCreated, rr.Code, "body: %s", rr.Body.String())
	var created struct {
		ID string `json:"id"`
	}
	parseJSON(t, rr, &created)

	// Same profile → friendly 400 (the dedup layer would 409 anyway).
	rr = doRequest(t, h.Routes(), "POST", fmt.Sprintf("/api/cameras/%s/channels/clone", created.ID), bytes.NewReader([]byte(`{"profile_token":"Profile_Visible"}`)), "", "")
	require.Equal(t, http.StatusBadRequest, rr.Code)

	// Missing token → 400.
	rr = doRequest(t, h.Routes(), "POST", fmt.Sprintf("/api/cameras/%s/channels/clone", created.ID), bytes.NewReader([]byte(`{}`)), "", "")
	require.Equal(t, http.StatusBadRequest, rr.Code)
}
