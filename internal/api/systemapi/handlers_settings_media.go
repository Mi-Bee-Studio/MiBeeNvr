package systemapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

func (s *server) handleGetStreamingSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"webrtc": map[string]any{
			"enabled":      s.deps.Config.Streaming.WebRTC.Enabled != nil && *s.deps.Config.Streaming.WebRTC.Enabled,
			"max_viewers":  s.deps.Config.Streaming.WebRTC.MaxViewers,
			"idle_timeout": s.deps.Config.Streaming.WebRTC.IdleTimeout,
		},
		"flv": map[string]any{
			"enabled":        s.deps.Config.Streaming.FLV.Enabled != nil && *s.deps.Config.Streaming.FLV.Enabled,
			"max_viewers":    s.deps.Config.Streaming.FLV.MaxViewers,
			"idle_timeout":   s.deps.Config.Streaming.FLV.IdleTimeout,
			"gop_cache_size": s.deps.Config.Streaming.FLV.GOPCacheSize,
		},
		"hls": map[string]any{
			"low_latency": s.deps.Config.HLS.LowLatencyEnabled(),
			// Concurrent HLS preview-stream budget — the global LRU eviction
			// threshold shared by all clients (#1072). Applied live by the
			// PUT (read per StartStream; existing streams keep serving).
			"max_streams": s.deps.Config.HLS.MaxStreams,
		},
		// RTMP/SRT ingest settings. The streaming panel persisted nothing for
		// them before: the PUT body had no rtmp/srt fields, so the UI switches
		// silently no-op'd while still toasting success (found configuring the
		// fnOS test box, 2026-08-19).
		"rtmp": map[string]any{
			"enabled":     s.deps.Config.RTMP.Enabled != nil && *s.deps.Config.RTMP.Enabled,
			"port":        s.deps.Config.RTMP.Port,
			"stream_keys": s.deps.Config.RTMP.StreamKeys, // camera_id → stream_key (legacy map; per-camera stream_key takes precedence)
		},
		"srt": map[string]any{
			"enabled": s.deps.Config.SRT.Enabled != nil && *s.deps.Config.SRT.Enabled,
			"port":    s.deps.Config.SRT.Port,
			"streams": s.deps.Config.SRT.Streams,
		},
	})
}

func (s *server) handleUpdateStreamingSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}

	var body struct {
		WebRTC *struct {
			Enabled     *bool   `json:"enabled"`
			MaxViewers  *int    `json:"max_viewers"`
			IdleTimeout *string `json:"idle_timeout"`
		} `json:"webrtc"`
		FLV *struct {
			Enabled      *bool   `json:"enabled"`
			MaxViewers   *int    `json:"max_viewers"`
			IdleTimeout  *string `json:"idle_timeout"`
			GOPCacheSize *int    `json:"gop_cache_size"`
		} `json:"flv"`
		HLS *struct {
			LowLatency *bool `json:"low_latency"`
			MaxStreams *int  `json:"max_streams"`
		} `json:"hls"`
		RTMP *struct {
			Enabled    *bool             `json:"enabled"`
			Port       *int              `json:"port"`
			StreamKeys map[string]string `json:"stream_keys"` // camera_id → stream_key
		} `json:"rtmp"`
		SRT *struct {
			Enabled *bool              `json:"enabled"`
			Port    *int               `json:"port"`
			Streams []config.SRTStream `json:"streams"`
		} `json:"srt"`
	}

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if body.WebRTC != nil {
		if body.WebRTC.Enabled != nil {
			if s.deps.Config.Streaming.WebRTC.Enabled == nil {
				s.deps.Config.Streaming.WebRTC.Enabled = new(bool)
			}
			*s.deps.Config.Streaming.WebRTC.Enabled = *body.WebRTC.Enabled
		}
		if body.WebRTC.MaxViewers != nil {
			s.deps.Config.Streaming.WebRTC.MaxViewers = *body.WebRTC.MaxViewers
		}
		if body.WebRTC.IdleTimeout != nil {
			s.deps.Config.Streaming.WebRTC.IdleTimeout = *body.WebRTC.IdleTimeout
		}
		// The manager is always constructed and the WHEP handler reads
		// enabled() live; the numeric limits are pushed into it here.
		if s.deps.WebRTC != nil {
			if body.WebRTC.MaxViewers != nil {
				s.deps.WebRTC.SetMaxPeers(*body.WebRTC.MaxViewers)
			}
			if body.WebRTC.IdleTimeout != nil {
				if d, err := time.ParseDuration(*body.WebRTC.IdleTimeout); err == nil {
					s.deps.WebRTC.SetIdleTimeout(d)
				}
			}
		}
	}

	flvHot := true
	if body.FLV != nil {
		if body.FLV.Enabled != nil {
			if s.deps.Config.Streaming.FLV.Enabled == nil {
				s.deps.Config.Streaming.FLV.Enabled = new(bool)
			}
			*s.deps.Config.Streaming.FLV.Enabled = *body.FLV.Enabled
		}
		if body.FLV.MaxViewers != nil {
			s.deps.Config.Streaming.FLV.MaxViewers = *body.FLV.MaxViewers
		}
		if body.FLV.IdleTimeout != nil {
			s.deps.Config.Streaming.FLV.IdleTimeout = *body.FLV.IdleTimeout
		}
		if body.FLV.GOPCacheSize != nil {
			s.deps.Config.Streaming.FLV.GOPCacheSize = *body.FLV.GOPCacheSize
		}
		if s.deps.FLV != nil {
			if body.FLV.Enabled != nil {
				s.deps.FLV.SetEnabled(*body.FLV.Enabled)
			}
			if body.FLV.MaxViewers != nil {
				s.deps.FLV.SetMaxViewers(*body.FLV.MaxViewers)
			}
		} else {
			flvHot = false
		}
	}

	if body.HLS != nil {
		if body.HLS.LowLatency != nil {
			if s.deps.Config.HLS.LowLatency == nil {
				s.deps.Config.HLS.LowLatency = new(bool)
			}
			*s.deps.Config.HLS.LowLatency = *body.HLS.LowLatency
		}
		if body.HLS.MaxStreams != nil {
			if *body.HLS.MaxStreams < 1 || *body.HLS.MaxStreams > 20 {
				WriteError(w, http.StatusBadRequest, "hls.max_streams must be between 1 and 20")
				return
			}
			s.deps.Config.HLS.MaxStreams = *body.HLS.MaxStreams
		}
		// Both values are read per StartStream in the manager, so applying
		// them live is safe: low_latency shapes newly started streams and
		// max_streams is the LRU threshold checked on every subsequent
		// StartStream. Mirror the boot wiring (builders_streaming.go).
		if s.deps.HLS != nil {
			partDur, _ := time.ParseDuration(s.deps.Config.HLS.PartMinDuration)
			s.deps.HLS.SetLowLatency(s.deps.Config.HLS.LowLatencyEnabled(), partDur)
			s.deps.HLS.SetMaxStreams(s.deps.Config.HLS.MaxStreams)
		}
	}

	if body.RTMP != nil {
		if body.RTMP.Enabled != nil {
			if s.deps.Config.RTMP.Enabled == nil {
				s.deps.Config.RTMP.Enabled = new(bool)
			}
			*s.deps.Config.RTMP.Enabled = *body.RTMP.Enabled
		}
		if body.RTMP.Port != nil {
			s.deps.Config.RTMP.Port = *body.RTMP.Port
		}
		if body.RTMP.StreamKeys != nil {
			s.deps.Config.RTMP.StreamKeys = body.RTMP.StreamKeys
		}
	}

	if body.SRT != nil {
		if body.SRT.Enabled != nil {
			if s.deps.Config.SRT.Enabled == nil {
				s.deps.Config.SRT.Enabled = new(bool)
			}
			*s.deps.Config.SRT.Enabled = *body.SRT.Enabled
		}
		if body.SRT.Port != nil {
			s.deps.Config.SRT.Port = *body.SRT.Port
		}
		if body.SRT.Streams != nil {
			s.deps.Config.SRT.Streams = body.SRT.Streams
		}
	}

	// Persist config to disk
	if err := config.Save(s.deps.ConfigPath, s.deps.Config); err != nil {
		logger.Warn("failed to save config", "error", err)
	}

	// RTMP/SRT listener lifecycle hooks: stop → rebuild → start (a port
	// rebind drops in-flight publisher connections; clients auto-retry).
	// HLS low_latency/max_streams and FLV enabled/max_viewers were applied
	// live above (unwired builds fall back to restart_required=true).
	listenerHot := true
	if body.RTMP != nil && s.deps.OnRTMPChanged != nil {
		if err := s.deps.OnRTMPChanged(); err != nil {
			WriteError(w, http.StatusInternalServerError, "rtmp apply failed: "+err.Error())
			return
		}
	} else if body.RTMP != nil {
		listenerHot = false
	}
	if body.SRT != nil && s.deps.OnSRTChanged != nil {
		if err := s.deps.OnSRTChanged(); err != nil {
			WriteError(w, http.StatusInternalServerError, "srt apply failed: "+err.Error())
			return
		}
	} else if body.SRT != nil {
		listenerHot = false
	}
	restartRequired := (body.RTMP != nil || body.SRT != nil) && !listenerHot || (body.FLV != nil && !flvHot)
	writeJSON(w, http.StatusOK, map[string]any{"status": "updated", "restart_required": restartRequired})
}

func (s *server) handleGetTranscodingSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":        s.deps.Config.Transcoding.Enabled,
		"max_workers":    s.deps.Config.Transcoding.MaxWorkers,
		"force_software": s.deps.Config.Transcoding.ForceSoftware,
		"extra_args":     s.deps.Config.Transcoding.ExtraArgs,
	})
}

func (s *server) handleUpdateTranscodingSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}

	var body struct {
		Enabled       *bool     `json:"enabled"`
		MaxWorkers    *int      `json:"max_workers"`
		ForceSoftware *bool     `json:"force_software"`
		ExtraArgs     *[]string `json:"extra_args"`
	}

	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	prevEnabled := s.deps.Config.Transcoding.Enabled
	prevMaxWorkers := s.deps.Config.Transcoding.MaxWorkers
	prevForceSoftware := s.deps.Config.Transcoding.ForceSoftware
	prevExtraArgs := s.deps.Config.Transcoding.ExtraArgs

	if body.MaxWorkers != nil {
		if *body.MaxWorkers < 1 || *body.MaxWorkers > 4 {
			WriteError(w, http.StatusBadRequest, "max_workers must be between 1 and 4")
			return
		}
		s.deps.Config.Transcoding.MaxWorkers = *body.MaxWorkers
	}

	if body.Enabled != nil {
		s.deps.Config.Transcoding.Enabled = *body.Enabled
	}

	// Advanced escape hatches (#85 Phase 2) — same bounds as config
	// validation; args travel in an exec array (never a shell).
	advancedChanged := false
	if body.ForceSoftware != nil {
		s.deps.Config.Transcoding.ForceSoftware = *body.ForceSoftware
		advancedChanged = true
	}
	if body.ExtraArgs != nil {
		if err := config.ValidateTranscodeExtraArgs("extra_args", *body.ExtraArgs); err != nil {
			s.deps.Config.Transcoding.ForceSoftware = prevForceSoftware
			s.deps.Config.Transcoding.ExtraArgs = prevExtraArgs
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.deps.Config.Transcoding.ExtraArgs = *body.ExtraArgs
		advancedChanged = true
	}

	// Hot-start/stop/update the transcoding manager when wired; roll back on
	// failure (e.g. FFmpeg unavailable or hardware check failed) so config and
	// runtime state stay aligned.
	bootGated := false
	if s.deps.OnTranscodingChanged != nil {
		if err := s.deps.OnTranscodingChanged(); err != nil {
			s.deps.Config.Transcoding.Enabled = prevEnabled
			s.deps.Config.Transcoding.MaxWorkers = prevMaxWorkers
			s.deps.Config.Transcoding.ForceSoftware = prevForceSoftware
			s.deps.Config.Transcoding.ExtraArgs = prevExtraArgs
			WriteError(w, http.StatusInternalServerError, "transcoding apply failed: "+err.Error())
			return
		}
	} else {
		tm := s.transcodeMgr()
		if body.MaxWorkers != nil && tm != nil {
			jt, _ := time.ParseDuration(s.deps.Config.Transcoding.JobTimeout)
			tm.ApplyRuntimeConfig(*body.MaxWorkers, jt)
		}
		// Without the hot-apply hook the advanced escape hatches only reach
		// the queue via a manager re-creation — flag it like a boot gate.
		bootGated = (body.Enabled != nil && *body.Enabled && tm == nil) || advancedChanged
	}

	// Persist config to disk
	if err := config.Save(s.deps.ConfigPath, s.deps.Config); err != nil {
		logger.Warn("failed to save config", "error", err)
	}

	writeJSON(w, http.StatusOK, map[string]any{"status": "updated", "restart_required": bootGated})
}

// handleGetAutoDiscoverSettings returns the current auto_discover config. The
// default_password is NEVER returned over the API (avoid plaintext leakage);
// instead a boolean has_default_password indicates whether one is configured.
func (s *server) handleGetAutoDiscoverSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}
	ad := s.deps.Config.AutoDiscover
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":              ad.AutoDiscoverEnabled(),
		"scan_interval":        ad.ScanIntervalSeconds,
		"listen_for_hello":     ad.ListenForHelloEnabled(),
		"network_interface":    ad.NetworkInterface,
		"default_username":     ad.DefaultUsername,
		"has_default_password": ad.DefaultPassword != "",
		"ignore_scopes":        ad.IgnoreScopes,
	})
}

// handleUpdateAutoDiscoverSettings updates the auto_discover config and persists
// it to disk. All fields are optional (nil = unchanged); scan_interval is
// floored to 30 to respect RPi-3B resource constraints. The running discovery
// service is reconfigured from the new section (start/restart/stop) so the
// toggle applies without an NVR restart.
func (s *server) handleUpdateAutoDiscoverSettings(w http.ResponseWriter, r *http.Request) {
	if s.deps.Config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}
	var body struct {
		Enabled          *bool    `json:"enabled"`
		ScanInterval     *int     `json:"scan_interval"`
		ListenForHello   *bool    `json:"listen_for_hello"`
		NetworkInterface *string  `json:"network_interface"`
		DefaultUsername  *string  `json:"default_username"`
		DefaultPassword  *string  `json:"default_password"`
		IgnoreScopes     []string `json:"ignore_scopes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	prev := s.deps.Config.AutoDiscover
	ad := &s.deps.Config.AutoDiscover
	if body.Enabled != nil {
		ad.Enabled = body.Enabled
	}
	if body.ScanInterval != nil {
		v := *body.ScanInterval
		if v < 30 {
			v = 30 // floor: RPi-3B resource constraint
		}
		ad.ScanIntervalSeconds = v
	}
	if body.ListenForHello != nil {
		ad.ListenForHello = body.ListenForHello
	}
	if body.NetworkInterface != nil {
		ad.NetworkInterface = *body.NetworkInterface
	}
	if body.DefaultUsername != nil {
		ad.DefaultUsername = *body.DefaultUsername
	}
	// Only overwrite the password when the client explicitly sends a non-empty
	// one. The GET handler never returns it, so the frontend sends it only when
	// the user types a new value; an empty/nil is treated as "leave unchanged"
	// so a save that doesn't touch the password field doesn't wipe it.
	if body.DefaultPassword != nil && *body.DefaultPassword != "" {
		ad.DefaultPassword = *body.DefaultPassword
	}
	if body.IgnoreScopes != nil {
		ad.IgnoreScopes = body.IgnoreScopes
	}

	// Apply live: the auto-discover service is always registered and rebuilds
	// its listener/scanner from this section, so enabling, disabling or editing
	// it takes effect without a restart. On failure roll the section back and
	// re-apply so runtime and disk agree.
	hot := s.deps.OnAutoDiscoverChanged != nil
	if hot {
		if err := s.deps.OnAutoDiscoverChanged(); err != nil {
			s.deps.Config.AutoDiscover = prev
			if rberr := s.deps.OnAutoDiscoverChanged(); rberr != nil {
				logger.Error("auto-discover rollback failed", "error", rberr)
			}
			WriteError(w, http.StatusInternalServerError, "auto-discover apply failed: "+err.Error())
			return
		}
	}

	if err := config.Save(s.deps.ConfigPath, s.deps.Config); err != nil {
		logger.Warn("failed to save config", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to save config")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "updated", "restart_required": !hot})
}
