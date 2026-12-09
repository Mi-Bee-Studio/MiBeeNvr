package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/tlsutil"
)

// tlsChangeFn reconciles the live HTTPS listener with cfg.Server.TLSListen /
// CertFile / KeyFile (starts it when first enabled, rebinds on address change,
// verifies cert material when already listening). Injected once from main.
var (
	tlsChangeMu sync.Mutex
	tlsChangeFn func() error
)

// SetTLSChangeFunc wires the live HTTPS listener reconciliation hook.
func SetTLSChangeFunc(f func() error) {
	tlsChangeMu.Lock()
	tlsChangeFn = f
	tlsChangeMu.Unlock()
}

func getTLSChangeFunc() func() error {
	tlsChangeMu.Lock()
	fn := tlsChangeFn
	tlsChangeMu.Unlock()
	return fn
}

// tlsStatus is the read-only view of the TLS listener for the settings UI.
type tlsStatus struct {
	Enabled  bool          `json:"enabled"`
	Listen   string        `json:"listen"`
	CertFile string        `json:"cert_file"`
	KeyFile  string        `json:"key_file"`
	Cert     *tlsutil.Info `json:"cert,omitempty"`
}

// tlsDir keeps generated certificates next to the database so they survive
// config edits and live on the data volume.
func (h *Handler) tlsDir() string {
	base := filepath.Dir(h.config.Storage.DBPath)
	if h.config.Storage.DBPath == "" {
		base = filepath.Dir(h.configPath)
	}
	return filepath.Join(base, "tls")
}

func (h *Handler) handleGetTLS(w http.ResponseWriter, r *http.Request) {
	status := tlsStatus{
		Enabled:  h.config.Server.TLSListen != "",
		Listen:   h.config.Server.TLSListen,
		CertFile: h.config.Server.CertFile,
		KeyFile:  h.config.Server.KeyFile,
	}
	certPath := h.config.Server.CertFile
	if certPath == "" {
		certPath = filepath.Join(h.tlsDir(), "cert.pem")
	}
	if info, err := tlsutil.Describe(certPath); err == nil {
		status.Cert = &info
	}
	writeJSON(w, http.StatusOK, status)
}

// handleGenerateSelfSignedTLS mints a certificate for every local interface
// (plus optional extra hosts) and points the TLS listener at it (#1215).
func (h *Handler) handleGenerateSelfSignedTLS(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ExtraHosts []string `json:"extra_hosts"`
		Overwrite  bool     `json:"overwrite"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	hosts := append(tlsutil.LocalHosts(), req.ExtraHosts...)
	info, err := tlsutil.GenerateSelfSigned(h.tlsDir(), hosts, req.Overwrite)
	if err != nil {
		switch {
		case errors.Is(err, tlsutil.ErrCertExists):
			WriteError(w, http.StatusConflict, "certificate already exists; pass overwrite=true to replace it")
		default:
			WriteError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	prevListen := h.config.Server.TLSListen
	prevCert := h.config.Server.CertFile
	prevKey := h.config.Server.KeyFile
	if h.config.Server.TLSListen == "" {
		h.config.Server.TLSListen = ":9443"
	}
	h.config.Server.CertFile = info.CertPath
	h.config.Server.KeyFile = info.KeyPath

	restartRequired := true
	if fn := getTLSChangeFunc(); fn != nil {
		if err := fn(); err != nil {
			h.config.Server.TLSListen = prevListen
			h.config.Server.CertFile = prevCert
			h.config.Server.KeyFile = prevKey
			WriteError(w, http.StatusInternalServerError, "failed to apply TLS listener: "+err.Error())
			return
		}
		restartRequired = false
	}

	if err := config.Save(h.configPath, h.config); err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to save configuration")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"restart_required": restartRequired,
		"listen":           h.config.Server.TLSListen,
		"cert":             info,
	})
}

// handleDownloadTLS takes the certificate off the box so it can be installed
// as a trusted root on phones and desktops.
func (h *Handler) handleDownloadTLS(w http.ResponseWriter, r *http.Request) {
	path := h.config.Server.CertFile
	if path == "" {
		path = filepath.Join(h.tlsDir(), "cert.pem")
	}
	if _, err := os.Stat(path); err != nil {
		WriteError(w, http.StatusNotFound, "no certificate configured")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="mibee-nvr-ca.crt"`)
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	http.ServeFile(w, r, path)
}
