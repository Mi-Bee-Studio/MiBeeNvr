package api

import (
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api/systemapi"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/cleanup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webdav"
)

// systemDeps adapts the Handler's fields to the system domain Deps.
func systemDeps(h *Handler) systemapi.Deps {
	return systemapi.Deps{
		DB:                     h.db,
		Store:                  h.store,
		Config:                 h.config,
		ConfigPath:             h.configPath,
		Cam:                    h.camMgr,
		APIKeyStore:            h.apiKeyStore,
		MigrationMgr:           h.migrationMgr,
		TranscodeMgr:           h.getTranscodeManager(),
		GetTranscodeMgr:        h.getTranscodeManager,
		Downloader:             h.downloader,
		UpSince:                func() time.Time { return appStartTime },
		OnTimezoneChanged:      h.onTimezoneChanged,
		HLS:                    h.hlsMgr,
		FLV:                    h.flvMgr,
		Cleanup:                h.cleanupMgr,
		WebDAV:                 h.webdavSrv,
		WebRTC:                 h.webrtcMgr,
		GetListenChange:        getListenChangeFunc,
		OnNotificationsChanged: h.onNotificationsChanged,
		OnDLNAChanged:          h.onDLNAChanged,
		OnDoorbellChanged:      h.onDoorbellChanged,
		OnRTMPChanged:          h.onRTMPChanged,
		OnSRTChanged:           h.onSRTChanged,
		OnRTSPOutputChanged:    h.onRTSPOutputChanged,
		OnTranscodingChanged:   h.onTranscodingChanged,
		OnRemoteOffloadChanged: h.onRemoteOffloadChanged,
		OnGB28181Changed:       h.onGB28181Changed,
		OnAutoDiscoverChanged:  h.onAutoDiscoverChanged,
	}
}

// Domain interface aliases: root fields, setters, and tests keep the
// pre-extraction names.
type (
	TranscodeManagerAPI = systemapi.TranscodeManagerAPI
	TranscodeDownloader = systemapi.TranscodeDownloader
	StorageMigrator     = systemapi.StorageMigrator
)

// SetTranscodeManager and SetStorageMigrator are app-layer wiring setters
// (builders_http.go); they stay on Handler after the system shim cleanup.
func (h *Handler) SetTranscodeManager(mgr TranscodeManagerAPI) {
	h.transcodeMu.Lock()
	h.transcodeMgr = mgr
	h.transcodeMu.Unlock()
}

func (h *Handler) getTranscodeManager() TranscodeManagerAPI {
	h.transcodeMu.RLock()
	mgr := h.transcodeMgr
	h.transcodeMu.RUnlock()
	return mgr
}

// SetOnTranscodingChanged wires the transcoding hot-start/stop hook
// (builders_recording.go).
func (h *Handler) SetOnTranscodingChanged(fn func() error) { h.onTranscodingChanged = fn }

// SetOnRemoteOffloadChanged wires the S3 offload hot-rebuild hook
// (builders_maintenance.go).
func (h *Handler) SetOnRemoteOffloadChanged(fn func() error) { h.onRemoteOffloadChanged = fn }

// SetOnGB28181Changed wires the GB28181 SIP hot-rebuild hook (builders_http.go).
func (h *Handler) SetOnGB28181Changed(fn func() error) { h.onGB28181Changed = fn }

// SetOnAutoDiscoverChanged wires the ONVIF auto-discovery hot-reload hook
// (internal/app registerCoreServices). Nil keeps the settings PUT boot-gated.
func (h *Handler) SetOnAutoDiscoverChanged(fn func() error) { h.onAutoDiscoverChanged = fn }

// HasOnAutoDiscoverChanged reports whether the auto-discover hot-reload hook
// is wired. Observable wiring guard for internal/app regression tests.
func (h *Handler) HasOnAutoDiscoverChanged() bool { return h.onAutoDiscoverChanged != nil }

// SetOnTimezoneChanged wires the app-layer hot timezone swap invoked by the
// settings PUT (builders_http.go). Nil = the settings handler skips it.
func (h *Handler) SetOnTimezoneChanged(fn func(*time.Location)) { h.onTimezoneChanged = fn }

// SetCleanupManager wires the running cleanup sweeper for hot config
// (builders_maintenance.go).
func (h *Handler) SetCleanupManager(m *cleanup.CleanupManager) { h.cleanupMgr = m }

// SetWebDAVServer wires the live WebDAV server for hot read_write
// (builders_http.go).
func (h *Handler) SetWebDAVServer(s *webdav.Server) { h.webdavSrv = s }

// SetOnNotificationsChanged wires the notifications hot-rebuild hook
// (builders_maintenance.go).
func (h *Handler) SetOnNotificationsChanged(fn func() error) { h.onNotificationsChanged = fn }

// SetOnDLNAChanged / SetOnDoorbellChanged wire the hot lifecycle hooks for
// the DLNA media server and the SIP doorbell ingress (builders_maintenance).
func (h *Handler) SetOnDLNAChanged(fn func() error)     { h.onDLNAChanged = fn }
func (h *Handler) SetOnDoorbellChanged(fn func() error) { h.onDoorbellChanged = fn }

// SetOnRTMPChanged / SetOnSRTChanged / SetOnRTSPOutputChanged wire the
// listener lifecycle hooks (builders_streaming.go).
func (h *Handler) SetOnRTMPChanged(fn func() error)       { h.onRTMPChanged = fn }
func (h *Handler) SetOnSRTChanged(fn func() error)        { h.onSRTChanged = fn }
func (h *Handler) SetOnRTSPOutputChanged(fn func() error) { h.onRTSPOutputChanged = fn }

// SetOnServicesChanged wires the optional-runtime-services reconcile hook
// (FTP/SNTP/discovery/mDNS/pprof) used by PUT /api/settings/services.
func (h *Handler) SetOnServicesChanged(fn func() error) { h.onServicesChanged = fn }

func (h *Handler) SetStorageMigrator(m StorageMigrator) { h.migrationMgr = m }
