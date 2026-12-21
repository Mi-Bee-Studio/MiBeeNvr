package systemapi

// restart_flag_test.go — the settings PUT responses must be honest about
// which sections need a restart. Boot-bound sections (GB28181 SIP, WebDAV
// mount prefix, listen port on unwired builds) carry restart_required=true;
// everything the hot-reload batches made live (HLS budget, cleanup sweeper,
// WebDAV gates, notifications rebuild, Vision enable, timezone) carries
// false. #hot-reload audit, 2026-12-07/08.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/cleanup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/flv"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webdav"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webrtc"
	"github.com/stretchr/testify/require"
)

func newFlagTestServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.ApplyDefaults()
	// Wire the live components the hot paths need: a nil WebDAV server makes
	// the PUT take the unwired fallback (restart flag) and the read_write
	// contract below would be untestable.
	return &server{deps: Deps{
		Config:     cfg,
		ConfigPath: filepath.Join(dir, "mibee-nvr.yaml"),
		WebDAV:     webdav.NewServer(nil, "/dav", nil, nil, false),
		Cleanup:    mustCleanup(t, cfg),
	}}
}

// mustCleanup builds a sweeper with defaults applied (nil db/store are fine —
// the constructor only stores them).
func mustCleanup(t *testing.T, cfg *config.Config) *cleanup.CleanupManager {
	t.Helper()
	cm, err := cleanup.NewCleanupManager(nil, nil, cfg.Cleanup, nil)
	require.NoError(t, err)
	return cm
}

func putSettings(t *testing.T, s *server, body string) map[string]any {
	t.Helper()
	code, out := putSettingsStatus(t, s, body)
	require.Equal(t, http.StatusOK, code, out)
	return out
}

func putSettingsStatus(t *testing.T, s *server, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleUpdateSettings(w, req)
	var out map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return w.Code, out
}

// Sections bound at boot must flag the restart — previously the PUT saved
// and answered plain "updated", leaving users wondering why nothing changed.
// TestStreamingPutAppliesWebRTCLive pins the WebRTC half of the streaming
// settings card: max_viewers and idle_timeout must reach the always-built
// manager immediately. Previously the manager only existed when WebRTC was
// enabled at boot and its limits were frozen at construction, so these fields
// silently needed a restart.
func TestStreamingPutAppliesWebRTCLive(t *testing.T) {
	s := newFlagTestServer(t)
	mgr := webrtc.NewManager()
	defer mgr.StopAll()
	s.deps.WebRTC = mgr

	req := httptest.NewRequest(http.MethodPut, "/api/settings/streaming",
		strings.NewReader(`{"webrtc":{"max_viewers":5,"idle_timeout":"90s"}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleUpdateStreamingSettings(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	require.Equal(t, 5, mgr.MaxPeers())
	require.Equal(t, 90*time.Second, mgr.IdleTimeout())
}

func TestSettingsPutFlagsRestartRequiredSections(t *testing.T) {
	t.Run("gb28181 section unwired flags restart", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"gb28181":{"realm":"3402000000"}}`)
		require.Equal(t, true, out["restart_required"])
	})

	t.Run("gb28181 rebuild stays live when wired", func(t *testing.T) {
		s := newFlagTestServer(t)
		calls := 0
		s.deps.OnGB28181Changed = func() error { calls++; return nil }
		out := putSettings(t, s, `{"gb28181":{"realm":"3402000000"}}`)
		require.Equal(t, false, out["restart_required"])
		require.Equal(t, 1, calls)
		require.Equal(t, "3402000000", s.deps.Config.GB28181.Realm)
	})

	t.Run("gb28181 apply failure rolls back", func(t *testing.T) {
		s := newFlagTestServer(t)
		prev := s.deps.Config.GB28181
		calls := 0
		s.deps.OnGB28181Changed = func() error {
			calls++
			if calls == 1 {
				return errors.New("sip bind failed")
			}
			return nil
		}
		code, _ := putSettingsStatus(t, s, `{"gb28181":{"realm":"3402000099"}}`)
		require.Equal(t, http.StatusInternalServerError, code)
		require.Equal(t, prev, s.deps.Config.GB28181)
		require.Equal(t, 2, calls)
	})

	t.Run("cleanup section stays live", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"cleanup":{"retention_days":14}}`)
		require.Equal(t, false, out["restart_required"])
	})

	t.Run("webdav read_write stays live", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"webdav":{"read_write":true}}`)
		require.Equal(t, false, out["restart_required"])
	})

	t.Run("webdav enable stays live (handler gate)", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"webdav":{"enabled":true}}`)
		require.Equal(t, false, out["restart_required"])
	})

	t.Run("webdav prefix applies live (dynamic dispatch)", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"webdav":{"path_prefix":"/dav2"}}`)
		require.Equal(t, false, out["restart_required"])
		require.Equal(t, "/dav2", s.deps.WebDAV.Prefix())
	})

	t.Run("webdav reserved prefix rejected", func(t *testing.T) {
		s := newFlagTestServer(t)
		code, _ := putSettingsStatus(t, s, `{"webdav":{"path_prefix":"/api"}}`)
		require.Equal(t, http.StatusBadRequest, code)
		code, _ = putSettingsStatus(t, s, `{"webdav":{"path_prefix":"/"}}`)
		require.Equal(t, http.StatusBadRequest, code)
	})

	t.Run("invalid webdav prefix rejects the whole save before any section applies", func(t *testing.T) {
		// The settings PUT mutates s.deps.Config in place and persists only at
		// the end, so a mid-handler 400 used to leave memory and disk diverging:
		// cleanup (applied earlier in the handler) stuck in memory while yaml
		// stayed untouched. The empty prefix the storage panel round-tripped was
		// the live case — every settings-page save 400'd after cleanup had
		// already mutated memory.
		s := newFlagTestServer(t)
		prevRetention := s.deps.Config.Cleanup.RetentionDays
		code, _ := putSettingsStatus(t, s, `{"cleanup":{"retention_days":14},"webdav":{"path_prefix":""}}`)
		require.Equal(t, http.StatusBadRequest, code)
		require.Equal(t, prevRetention, s.deps.Config.Cleanup.RetentionDays, "cleanup must not be applied when a later section fails pre-validation")
	})

	t.Run("server listen resolves GetListenChange lazily", func(t *testing.T) {
		s := newFlagTestServer(t)
		var hook func(string) error
		s.deps.GetListenChange = func() func(string) error { return hook }
		// Wired after route setup (mirrors main.go boot order).
		hook = func(string) error { return nil }
		out := putSettings(t, s, `{"server":{"listen":":9192"}}`)
		require.Equal(t, "applying", out["status"])
		require.Equal(t, false, out["restart_required"])
	})

	t.Run("notifications rebuild stays live when wired", func(t *testing.T) {
		s := newFlagTestServer(t)
		calls := 0
		s.deps.OnNotificationsChanged = func() error { calls++; return nil }
		out := putSettings(t, s, `{"notifications":{"enabled":true,"sinks":[{"name":"n1","url":"http://127.0.0.1:9/hook","token":"t1","events":["camera.connection"]}]}}`)
		require.Equal(t, false, out["restart_required"])
		require.Equal(t, 1, calls)
	})

	t.Run("notifications apply failure rolls back and flags nothing", func(t *testing.T) {
		s := newFlagTestServer(t)
		prev := s.deps.Config.Notifications.Sinks
		s.deps.OnNotificationsChanged = func() error { return errors.New("boom") }
		code, _ := putSettingsStatus(t, s, `{"notifications":{"sinks":[{"name":"n1","url":"http://127.0.0.1:9/hook","token":"t1","events":["camera.connection"]}]}}`)
		require.Equal(t, http.StatusInternalServerError, code)
		require.Equal(t, prev, s.deps.Config.Notifications.Sinks)
	})

	t.Run("remote offload rebuild stays live when wired", func(t *testing.T) {
		s := newFlagTestServer(t)
		calls := 0
		s.deps.OnRemoteOffloadChanged = func() error { calls++; return nil }
		out := putSettings(t, s, `{"storage":{"remote":{"enabled":true,"endpoint_url":"http://127.0.0.1:9000","bucket":"b1","access_key_id":"ak","secret_access_key":"sk"}}}`)
		require.Equal(t, false, out["restart_required"])
		require.Equal(t, 1, calls)
		require.Equal(t, "b1", s.deps.Config.Storage.Remote.Bucket)
	})

	t.Run("remote offload apply failure rolls back", func(t *testing.T) {
		s := newFlagTestServer(t)
		prev := s.deps.Config.Storage.Remote
		s.deps.OnRemoteOffloadChanged = func() error { return errors.New("s3 init boom") }
		code, _ := putSettingsStatus(t, s, `{"storage":{"remote":{"enabled":true,"endpoint_url":"http://127.0.0.1:9000","bucket":"b2","access_key_id":"ak","secret_access_key":"sk"}}}`)
		require.Equal(t, http.StatusInternalServerError, code)
		require.Equal(t, prev, s.deps.Config.Storage.Remote)
	})

	t.Run("remote offload unwired flags restart", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"storage":{"remote":{"enabled":true,"endpoint_url":"http://127.0.0.1:9000","bucket":"b3","access_key_id":"ak","secret_access_key":"sk"}}}`)
		require.Equal(t, true, out["restart_required"])
	})

	t.Run("server listen", func(t *testing.T) {
		s := newFlagTestServer(t)
		out := putSettings(t, s, `{"server":{"listen":":9191"}}`)
		require.Equal(t, true, out["restart_required"])
	})

	t.Run("vision enable stays live (coordinator always constructed)", func(t *testing.T) {
		s := newFlagTestServer(t)
		s.deps.Config.Vision.Enabled = false
		out := putSettings(t, s, `{"vision":{"enabled":true}}`)
		require.Equal(t, false, out["restart_required"])
	})

	t.Run("vision url change stays live", func(t *testing.T) {
		s := newFlagTestServer(t)
		s.deps.Config.Vision.Enabled = true
		out := putSettings(t, s, `{"vision":{"url":"http://127.0.0.1:7700"}}`)
		require.Equal(t, false, out["restart_required"])
	})
}

// HLS-only streaming saves apply live (SetLowLatency/SetMaxStreams read per
// StartStream) — no restart flag; RTMP/SRT/FLV are boot-bound listeners.
func TestStreamingPutRestartFlag(t *testing.T) {
	s := newFlagTestServer(t)

	out := putStreaming(t, s, `{"hls":{"low_latency":false,"max_streams":8}}`)
	require.Equal(t, false, out["restart_required"])

	out = putStreaming(t, s, `{"rtmp":{"enabled":true}}`)
	require.Equal(t, true, out["restart_required"])
}

// Wired listener hooks: RTMP/SRT rebuilds apply live (the rebind drops
// in-flight publishers; clients auto-retry).
func TestStreamingPutListenerHooksWired(t *testing.T) {
	s := newFlagTestServer(t)
	rtmpCalls, srtCalls := 0, 0
	s.deps.OnRTMPChanged = func() error { rtmpCalls++; return nil }
	s.deps.OnSRTChanged = func() error { srtCalls++; return nil }

	out := putStreaming(t, s, `{"rtmp":{"enabled":true,"port":19350}}`)
	require.Equal(t, false, out["restart_required"])
	require.Equal(t, 1, rtmpCalls)

	out = putStreaming(t, s, `{"srt":{"enabled":true,"port":9710}}`)
	require.Equal(t, false, out["restart_required"])
	require.Equal(t, 1, srtCalls)

	// FLV unwired stays boot-bound; wired applies enabled + max_viewers live.
	out = putStreaming(t, s, `{"flv":{"enabled":true}}`)
	require.Equal(t, true, out["restart_required"])

	s.deps.FLV = flv.NewManager()
	out = putStreaming(t, s, `{"flv":{"enabled":false,"max_viewers":4}}`)
	require.Equal(t, false, out["restart_required"])
	require.False(t, s.deps.FLV.IsEnabled())
	require.Equal(t, 4, s.deps.FLV.MaxViewers())
}

func TestTranscodingPutHotHook(t *testing.T) {
	t.Run("wired hook enables live without restart", func(t *testing.T) {
		s := newFlagTestServer(t)
		calls := 0
		s.deps.OnTranscodingChanged = func() error { calls++; return nil }
		req := httptest.NewRequest(http.MethodPut, "/api/settings/transcoding", strings.NewReader(`{"enabled":true,"max_workers":2}`))
		w := httptest.NewRecorder()
		s.handleUpdateTranscodingSettings(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var out map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.Equal(t, false, out["restart_required"])
		require.Equal(t, 1, calls)
		require.True(t, s.deps.Config.Transcoding.Enabled)
		require.Equal(t, 2, s.deps.Config.Transcoding.MaxWorkers)
	})

	t.Run("wired hook failure rolls back config", func(t *testing.T) {
		s := newFlagTestServer(t)
		s.deps.Config.Transcoding.Enabled = false
		s.deps.Config.Transcoding.MaxWorkers = 1
		s.deps.OnTranscodingChanged = func() error { return errors.New("no ffmpeg") }
		req := httptest.NewRequest(http.MethodPut, "/api/settings/transcoding", strings.NewReader(`{"enabled":true,"max_workers":3}`))
		w := httptest.NewRecorder()
		s.handleUpdateTranscodingSettings(w, req)
		require.Equal(t, http.StatusInternalServerError, w.Code)
		require.False(t, s.deps.Config.Transcoding.Enabled)
		require.Equal(t, 1, s.deps.Config.Transcoding.MaxWorkers)
	})

	t.Run("unwired falls back to boot-gated restart flag", func(t *testing.T) {
		s := newFlagTestServer(t)
		req := httptest.NewRequest(http.MethodPut, "/api/settings/transcoding", strings.NewReader(`{"enabled":true}`))
		w := httptest.NewRecorder()
		s.handleUpdateTranscodingSettings(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var out map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.Equal(t, true, out["restart_required"])
	})
}

func putStreaming(t *testing.T, s *server, body string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/settings/streaming", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleUpdateStreamingSettings(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

// TestAutoDiscoverPutHotHook pins the auto-discover settings contract: a wired
// hook applies the new section immediately (start/restart/stop discovery, no
// NVR restart); a failed apply rolls the section back; unwired builds flag the
// restart so the UI can hint it.
func TestAutoDiscoverPutHotHook(t *testing.T) {
	put := func(t *testing.T, s *server, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/settings/auto-discover", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleUpdateAutoDiscoverSettings(w, req)
		var out map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return w.Code, out
	}

	t.Run("wired hook applies live", func(t *testing.T) {
		s := newFlagTestServer(t)
		calls := 0
		s.deps.OnAutoDiscoverChanged = func() error { calls++; return nil }
		code, out := put(t, s, `{"enabled":true,"scan_interval":30}`)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, false, out["restart_required"])
		require.Equal(t, 1, calls)
		require.True(t, s.deps.Config.AutoDiscover.AutoDiscoverEnabled())
	})

	t.Run("wired hook failure rolls back and re-applies", func(t *testing.T) {
		s := newFlagTestServer(t)
		calls := 0
		s.deps.OnAutoDiscoverChanged = func() error {
			calls++
			if calls == 1 {
				return errors.New("listener bind failed")
			}
			return nil
		}
		code, _ := put(t, s, `{"enabled":true}`)
		require.Equal(t, http.StatusInternalServerError, code)
		require.False(t, s.deps.Config.AutoDiscover.AutoDiscoverEnabled(), "section must be rolled back")
		require.Equal(t, 2, calls, "rollback must re-apply the previous section")
	})

	t.Run("unwired flags restart", func(t *testing.T) {
		s := newFlagTestServer(t)
		code, out := put(t, s, `{"enabled":true}`)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, true, out["restart_required"])
	})
}
