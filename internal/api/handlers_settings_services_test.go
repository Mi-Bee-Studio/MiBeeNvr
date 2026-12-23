package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

type servicesResp struct {
	FTP struct {
		Enabled            bool   `json:"enabled"`
		Port               int    `json:"port"`
		PassivePortRange   string `json:"passive_port_range"`
		Username           string `json:"username"`
		PasswordConfigured bool   `json:"password_configured"`
	} `json:"ftp"`
	SNTP struct {
		Enabled bool   `json:"enabled"`
		Listen  string `json:"listen"`
	} `json:"sntp"`
	Discovery struct {
		UDPEnabled  bool `json:"udp_enabled"`
		MDNSEnabled bool `json:"mdns_enabled"`
	} `json:"discovery"`
	WebRTC struct {
		Enabled bool `json:"enabled"`
	} `json:"webrtc"`
	FLV struct {
		Enabled bool `json:"enabled"`
	} `json:"flv"`
	Pprof struct {
		Enabled bool `json:"enabled"`
	} `json:"pprof"`
	CredentialProbe struct {
		Enabled bool `json:"enabled"`
	} `json:"credential_probe"`
}

func newServicesHandler(t *testing.T, cfg *config.Config) (*Handler, string) {
	t.Helper()
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	configPath := filepath.Join(t.TempDir(), "mibee-nvr.yaml")
	return NewHandler(db, store, noopAuthMW(), cfg, nil, nil, configPath, nil, nil, nil, nil, nil, nil), configPath
}

func TestGetServicesSettings_DefaultsAndMasksPassword(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{FTP: config.FTPConfig{Password: "s3cret"}}
	h, _ := newServicesHandler(t, cfg)

	rr := doRequest(t, h.Routes(), "GET", "/api/settings/services", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.NotContains(t, rr.Body.String(), "s3cret", "password must never be returned")

	var got servicesResp
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.False(t, got.FTP.Enabled)
	require.True(t, got.FTP.PasswordConfigured)
	require.False(t, got.SNTP.Enabled)
	require.True(t, got.Discovery.UDPEnabled)
	require.True(t, got.Discovery.MDNSEnabled)
	require.True(t, got.WebRTC.Enabled)
	require.True(t, got.FLV.Enabled)
	require.False(t, got.Pprof.Enabled)
	require.False(t, got.CredentialProbe.Enabled)
}

func TestUpdateServicesSettings_PersistsAndApplies(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	h, configPath := newServicesHandler(t, cfg)
	called := false
	h.SetOnServicesChanged(func() error { called = true; return nil })

	body := `{"ftp":{"enabled":true,"port":2122,"passive_port_range":"3000-3010","username":"u1","password":"p1"},` +
		`"sntp":{"enabled":true,"listen":":1123"},` +
		`"discovery":{"udp_enabled":false,"mdns_enabled":false},` +
		`"webrtc":{"enabled":false},"flv":{"enabled":false},` +
		`"pprof":{"enabled":true},"credential_probe":{"enabled":true}}`
	rr := doRequest(t, h.Routes(), "PUT", "/api/settings/services", bytes.NewReader([]byte(body)), "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"restart_required":false`)
	require.True(t, called)

	require.True(t, *cfg.FTP.Enabled)
	require.Equal(t, 2122, cfg.FTP.Port)
	require.Equal(t, "3000-3010", cfg.FTP.PassivePortRange)
	require.Equal(t, "u1", cfg.FTP.Username)
	require.Equal(t, "p1", cfg.FTP.Password)
	require.True(t, cfg.TimeSync.SNTP.EnabledOrDefault())
	require.Equal(t, ":1123", cfg.TimeSync.SNTP.Listen)
	require.False(t, *cfg.Server.Discovery.UDP.Enabled)
	require.False(t, *cfg.Server.Discovery.MDNS.Enabled)
	require.False(t, cfg.Streaming.WebRTC.IsEnabled())
	require.False(t, *cfg.Streaming.FLV.Enabled)
	require.True(t, cfg.Observability.EnablePprof)
	require.True(t, cfg.CredentialProbe.EnabledOrDefault())

	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.Contains(t, string(raw), "ftp:")
}

func TestUpdateServicesSettings_PasswordSemantics(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{FTP: config.FTPConfig{Username: "admin", Password: "keep"}}
	h, _ := newServicesHandler(t, cfg)

	rr := doRequest(t, h.Routes(), "PUT", "/api/settings/services", bytes.NewReader([]byte(`{"ftp":{"password":""}}`)), "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "keep", cfg.FTP.Password, "blank password keeps the current one")

	rr = doRequest(t, h.Routes(), "PUT", "/api/settings/services", bytes.NewReader([]byte(`{"ftp":{"clear_credentials":true}}`)), "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, cfg.FTP.Username)
	require.Empty(t, cfg.FTP.Password)
}

func TestUpdateServicesSettings_Validation(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	h, _ := newServicesHandler(t, cfg)
	for _, body := range []string{
		`{"ftp":{"port":0}}`,
		`{"ftp":{"port":70000}}`,
		`{"ftp":{"passive_port_range":"bad"}}`,
		`{"ftp":{"passive_port_range":"3010-3000"}}`,
		`{"sntp":{"listen":"123"}}`,
	} {
		rr := doRequest(t, h.Routes(), "PUT", "/api/settings/services", bytes.NewReader([]byte(body)), "", "")
		require.Equal(t, http.StatusBadRequest, rr.Code, "body %s", body)
	}
}

func TestUpdateServicesSettings_ApplyFailureIs500(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	h, _ := newServicesHandler(t, cfg)
	h.SetOnServicesChanged(func() error { return errors.New("bind failed") })

	rr := doRequest(t, h.Routes(), "PUT", "/api/settings/services", bytes.NewReader([]byte(`{"ftp":{"enabled":true}}`)), "", "")
	require.Equal(t, http.StatusInternalServerError, rr.Code)
	require.Contains(t, rr.Body.String(), "bind failed")
}
