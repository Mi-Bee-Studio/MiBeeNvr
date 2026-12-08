package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelfSignedTLSEndpoints(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })

	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Storage.DBPath = filepath.Join(dir, "mibee-nvr.db")
	configPath := filepath.Join(dir, "mibee-nvr.yaml")
	h := NewHandler(db, store, noopAuthMW(), cfg, nil, nil, configPath, nil, nil, nil, nil, nil, nil)

	// Generate: listener enabled, certificate on disk.
	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/settings/tls/selfsigned", strings.NewReader("{}"), "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Body.String(), "restart_required")
	certPath := filepath.Join(dir, "tls", "cert.pem")
	_, err := os.Stat(certPath)
	require.NoError(t, err)
	assert.Equal(t, ":9443", cfg.Server.TLSListen)
	assert.Equal(t, certPath, cfg.Server.CertFile)

	// A second click must not clobber the certificate.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/settings/tls/selfsigned", strings.NewReader("{}"), "", "")
	assert.Equal(t, http.StatusConflict, rr.Code)

	// Explicit overwrite works.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/settings/tls/selfsigned", strings.NewReader(`{"overwrite":true,"extra_hosts":["nvr.example.lan"]}`), "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Body.String(), "nvr.example.lan")

	// Status reports the certificate summary.
	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/settings/tls", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), `"enabled":true`)
	assert.Contains(t, rr.Body.String(), `"sha256_fingerprint"`)

	// Download hands out an installable PEM.
	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/settings/tls/cert", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Disposition"), "mibee-nvr-ca.crt")
	assert.Contains(t, rr.Body.String(), "BEGIN CERTIFICATE")

	// A malformed host is rejected instead of minting an unusable cert.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/settings/tls/selfsigned", strings.NewReader(`{"overwrite":true,"extra_hosts":["http://bad"]}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)

	// Wired TLS hook applies live (restart_required=false) and rolls back on failure.
	prevTLSFn := getTLSChangeFunc()
	t.Cleanup(func() { SetTLSChangeFunc(prevTLSFn) })

	called := 0
	SetTLSChangeFunc(func() error { called++; return nil })
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/settings/tls/selfsigned", strings.NewReader(`{"overwrite":true}`), "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Body.String(), `"restart_required":false`)
	assert.Equal(t, 1, called)

	cfg.Server.TLSListen = ""
	cfg.Server.CertFile = ""
	cfg.Server.KeyFile = ""
	SetTLSChangeFunc(func() error { return errors.New("port in use") })
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/settings/tls/selfsigned", strings.NewReader(`{"overwrite":true}`), "", "")
	require.Equal(t, http.StatusInternalServerError, rr.Code)
	assert.Equal(t, "", cfg.Server.TLSListen)
	assert.Equal(t, "", cfg.Server.CertFile)
}
