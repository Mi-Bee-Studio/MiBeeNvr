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
		TranscodeMgr:           h.transcodeMgr,
		Downloader:             h.downloader,
		UpSince:                func() time.Time { return appStartTime },
		OnTimezoneChanged:      h.onTimezoneChanged,
		HLS:                    h.hlsMgr,
		Cleanup:                h.cleanupMgr,
		WebDAV:                 h.webdavSrv,
		ListenChange:           listenChangeFn,
		OnNotificationsChanged: h.onNotificationsChanged,
		OnDLNAChanged:          h.onDLNAChanged,
		OnDoorbellChanged:      h.onDoorbellChanged,
		OnRTMPChanged:          h.onRTMPChanged,
		OnSRTChanged:           h.onSRTChanged,
		OnRTSPOutputChanged:    h.onRTSPOutputChanged,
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
func (h *Handler) SetTranscodeManager(mgr TranscodeManagerAPI) { h.transcodeMgr = mgr }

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

func (h *Handler) SetStorageMigrator(m StorageMigrator) { h.migrationMgr = m }
