// Package systemapi serves the system domain: stats (storage/trends/system),
// settings (global + streaming/transcoding/auto-discover sections), storage
// candidates and the background migration control surface, API-key
// management, backups, protocol capability listing, feature toggles, and the
// transcoding subsystem endpoints (check/status/tasks/backfill).
//
// Extraction pattern shared by the api domain packages: a local Deps
// holding what the handlers touch, plus Register (authed group, flat — chi
// forbids mounting the same pattern twice).
package systemapi

import (
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/cleanup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/hls"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webdav"
)

// Deps is what this domain needs from the API assembly. Optional capabilities
// (migrator, transcode manager, downloader, API-key store) are nil-tolerant —
// handlers keep their existing nil checks and degrade.
type Deps struct {
	DB         *storage.DB
	Store      *storage.Manager
	Config     *config.Config
	ConfigPath string
	Cam        *camera.CameraManager

	// APIKeyStore backs /api/settings/api-keys bookkeeping (last-used stamps
	// + hot key-set sync, #335). Nil in tests.
	APIKeyStore *middleware.APIKeyStore
	// MigrationMgr drives background storage migrations (#395); nil = the
	// endpoints degrade (idle status / no-op enqueue).
	MigrationMgr StorageMigrator
	// TranscodeMgr + Downloader are the transcoding subsystem surface; nil =
	// transcoding disabled (the handlers answer their documented shapes).
	TranscodeMgr TranscodeManagerAPI
	Downloader   TranscodeDownloader

	// UpSince returns the process start time (uptime origin). Always wired
	// from the api root (appStartTime); nil = fall back to time.Now().
	UpSince func() time.Time
	// OnTimezoneChanged fires after a settings PUT persisted a new timezone
	// (resolved to a location; "Local"/"" → time.Local, "UTC" → time.UTC).
	// The app wires it to hot-swap the merge/schedule components so a
	// timezone change takes effect without a restart. Nil = no-op (tests).
	OnTimezoneChanged func(*time.Location)
	// Cleanup is the running cleanup sweeper. The settings PUT publishes the
	// new CleanupConfig to it (applied on the next sweep, no restart).
	// Nil in tests.
	Cleanup *cleanup.CleanupManager
	// WebDAV is the live WebDAV server. read_write hot-applies via
	// SetReadWrite; enabled/path_prefix stay boot-bound. Nil in tests.
	WebDAV *webdav.Server
	// OnDLNAChanged / OnDoorbellChanged re-run the DLNA media server / SIP
	// doorbell lifecycle after a settings PUT mutated their sections (stop →
	// rebuild → start). Nil = not wired → the PUT flags a restart.
	OnDLNAChanged     func() error
	OnDoorbellChanged func() error
	// OnRTMPChanged / OnSRTChanged / OnRTSPOutputChanged — listener lifecycle
	// hooks (stop → rebuild → start). Nil = not wired.
	OnRTMPChanged       func() error
	OnSRTChanged        func() error
	OnRTSPOutputChanged func() error
	// OnNotificationsChanged re-runs the notifications dispatcher lifecycle
	// after a settings PUT mutated cfg.Notifications (hot rebuild, no
	// restart). Nil = not wired → the PUT flags a restart instead.
	OnNotificationsChanged func() error
	// ListenChange is the listener-swap trigger (bind new → drain old →
	// serve), injected from main via api.SetListenChangeFunc. When wired the
	// settings PUT rebinds the Web port live instead of flagging a restart.
	// Nil = not wired (tests / in-process API builds) → restart flag.
	ListenChange func(addr string) error
	// HLS is the live HLS manager. The streaming settings PUT applies
	// low_latency / max_streams to it immediately (both are read per
	// StartStream, so new streams pick the new values up without a
	// restart). Nil in tests — the PUT then only persists the config.
	HLS *hls.Manager
}

// server carries the Deps for the handler methods, plus the /api/stats/system
// rate-window state (previous-sample DB txn counters, single-writer per HTTP
// poll) that used to live on the api root Handler.
type server struct {
	deps Deps

	dbTxnMu   sync.Mutex
	dbTxnPrev *dbTxnSample
}

// upSince resolves the uptime origin.
func (s *server) upSince() time.Time {
	if s.deps.UpSince != nil {
		return s.deps.UpSince()
	}
	return time.Now()
}
