package api

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

// Optional-services settings. These were yaml-only; the runtime-services
// manager in internal/app reconciles the actual listeners on every PUT, so a
// toggle takes effect immediately (no restart_required).

func (h *Handler) handleGetServicesSettings(w http.ResponseWriter, r *http.Request) {
	if h.config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}
	cfg := h.config
	writeJSON(w, http.StatusOK, map[string]any{
		"ftp": map[string]any{
			"enabled":             cfg.FTP.Enabled != nil && *cfg.FTP.Enabled,
			"port":                cfg.FTP.Port,
			"passive_port_range":  cfg.FTP.PassivePortRange,
			"username":            cfg.FTP.Username,
			"password_configured": cfg.FTP.Password != "",
		},
		"sntp": map[string]any{
			"enabled": cfg.TimeSync.SNTP.EnabledOrDefault(),
			"listen":  cfg.TimeSync.SNTP.Listen,
		},
		"discovery": map[string]any{
			"udp_enabled":  cfg.Server.Discovery.UDP.Enabled == nil || *cfg.Server.Discovery.UDP.Enabled,
			"mdns_enabled": cfg.Server.Discovery.MDNS.Enabled == nil || *cfg.Server.Discovery.MDNS.Enabled,
		},
		"webrtc": map[string]any{"enabled": cfg.Streaming.WebRTC.IsEnabled()},
		"flv":    map[string]any{"enabled": cfg.Streaming.FLV.Enabled == nil || *cfg.Streaming.FLV.Enabled},
		"pprof":  map[string]any{"enabled": cfg.Observability.EnablePprof},
		"credential_probe": map[string]any{
			"enabled": cfg.CredentialProbe.EnabledOrDefault(),
		},
	})
}

func (h *Handler) handleUpdateServicesSettings(w http.ResponseWriter, r *http.Request) {
	if h.config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}

	var body struct {
		FTP *struct {
			Enabled          *bool   `json:"enabled"`
			Port             *int    `json:"port"`
			PassivePortRange *string `json:"passive_port_range"`
			Username         *string `json:"username"`
			Password         *string `json:"password"`
			ClearCredentials *bool   `json:"clear_credentials"`
		} `json:"ftp"`
		SNTP *struct {
			Enabled *bool   `json:"enabled"`
			Listen  *string `json:"listen"`
		} `json:"sntp"`
		Discovery *struct {
			UDPEnabled  *bool `json:"udp_enabled"`
			MDNSEnabled *bool `json:"mdns_enabled"`
		} `json:"discovery"`
		WebRTC *struct {
			Enabled *bool `json:"enabled"`
		} `json:"webrtc"`
		FLV *struct {
			Enabled *bool `json:"enabled"`
		} `json:"flv"`
		Pprof *struct {
			Enabled *bool `json:"enabled"`
		} `json:"pprof"`
		CredentialProbe *struct {
			Enabled *bool `json:"enabled"`
		} `json:"credential_probe"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	cfg := h.config
	if b := body.FTP; b != nil {
		if b.Port != nil {
			if *b.Port < 1 || *b.Port > 65535 {
				WriteError(w, http.StatusBadRequest, "ftp.port must be between 1 and 65535")
				return
			}
			cfg.FTP.Port = *b.Port
		}
		if b.PassivePortRange != nil {
			if !validPortRange(*b.PassivePortRange) {
				WriteError(w, http.StatusBadRequest, "ftp.passive_port_range must be START-END (1-65535, start <= end)")
				return
			}
			cfg.FTP.PassivePortRange = strings.TrimSpace(*b.PassivePortRange)
		}
		if b.Username != nil {
			cfg.FTP.Username = *b.Username
		}
		// Blank password = keep current (the GET never returns it).
		if b.Password != nil && *b.Password != "" {
			cfg.FTP.Password = *b.Password
		}
		if b.ClearCredentials != nil && *b.ClearCredentials {
			cfg.FTP.Username = ""
			cfg.FTP.Password = ""
		}
		if b.Enabled != nil {
			cfg.FTP.Enabled = b.Enabled
		}
	}
	if b := body.SNTP; b != nil {
		if b.Listen != nil {
			listen := strings.TrimSpace(*b.Listen)
			if _, _, err := net.SplitHostPort(listen); err != nil {
				WriteError(w, http.StatusBadRequest, "sntp.listen must be HOST:PORT (e.g. :123)")
				return
			}
			cfg.TimeSync.SNTP.Listen = listen
		}
		if b.Enabled != nil {
			cfg.TimeSync.SNTP.Enabled = b.Enabled
		}
	}
	if b := body.Discovery; b != nil {
		if b.UDPEnabled != nil {
			cfg.Server.Discovery.UDP.Enabled = b.UDPEnabled
		}
		if b.MDNSEnabled != nil {
			cfg.Server.Discovery.MDNS.Enabled = b.MDNSEnabled
		}
	}
	if b := body.WebRTC; b != nil && b.Enabled != nil {
		cfg.Streaming.WebRTC.Enabled = b.Enabled
	}
	if b := body.FLV; b != nil && b.Enabled != nil {
		cfg.Streaming.FLV.Enabled = b.Enabled
	}
	if b := body.Pprof; b != nil && b.Enabled != nil {
		cfg.Observability.EnablePprof = *b.Enabled
	}
	if b := body.CredentialProbe; b != nil && b.Enabled != nil {
		cfg.CredentialProbe.Enabled = b.Enabled
	}

	if err := config.Save(h.configPath, cfg); err != nil {
		logger.Warn("failed to save config", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to save config")
		return
	}
	if h.onServicesChanged != nil {
		if err := h.onServicesChanged(); err != nil {
			WriteError(w, http.StatusInternalServerError, "services apply failed: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "updated", "restart_required": false})
}

// validPortRange accepts the FTP passive range form "START-END".
func validPortRange(s string) bool {
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return false
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	return err1 == nil && err2 == nil && start > 0 && end >= start && end <= 65535
}
