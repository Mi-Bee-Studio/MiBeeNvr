package api

import (
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api/streamsapi"
)

// streamsDeps adapts the Handler's fields to the streamsapi domain Deps. All
// managers are concrete pointers here — the domain handlers carry the same
// nil checks the pre-extraction code had, so a nil *camera.CameraManager must
// stay a nil pointer (it does: fields are concrete types, not interfaces).
func streamsDeps(h *Handler) streamsapi.Deps {
	return streamsapi.Deps{
		DB:              h.db,
		Config:          h.config,
		Cam:             h.camMgr,
		HLS:             h.hlsMgr,
		FLV:             h.flvMgr,
		WS:              h.wsMgr,
		WebRTC:          h.webrtcMgr,
		Merge:           h.mergeMgr,
		Registry:        h.streamRegistry,
		SnapStore:       h.snapStore,
		GB28181Sessions: h.liveGB28181Sessions(),
	}
}

// liveGB28181Sessions returns a session-observability closure that follows
// runtime GB28181 hot-rebuilds (when hot-reload is wired) or nil when GB28181
// is absent and not hot-reloadable (preserving /api/streams omission in tests).
func (h *Handler) liveGB28181Sessions() func() ([]GB28181SessionStatus, int64) {
	h.gbMu.RLock()
	hasStatic := h.gb28181Sessions != nil
	hot := h.onGB28181Changed != nil
	h.gbMu.RUnlock()
	if !hasStatic && !hot {
		return nil
	}
	return func() ([]GB28181SessionStatus, int64) {
		h.gbMu.RLock()
		fn := h.gb28181Sessions
		h.gbMu.RUnlock()
		if fn == nil {
			return nil, 0
		}
		return fn()
	}
}

// Compat aliases for the streaming types that moved into streamsapi. The app
// layer (builders_http.go) and the remaining in-package route tests reference
// them via api.* — the aliases keep those call surfaces byte-stable. Delete
// as the callers migrate.
type (
	StreamRegistry          = streamsapi.StreamRegistry
	StreamHandler           = streamsapi.StreamHandler
	StreamStartOptions      = streamsapi.StreamStartOptions
	ProtocolDetail          = streamsapi.ProtocolDetail
	cameraProtocolsResponse = streamsapi.CameraProtocolsResponse
	HLSStreamHandler        = streamsapi.HLSStreamHandler
	LLHLSStreamHandler      = streamsapi.LLHLSStreamHandler
	WebRTCStreamHandler     = streamsapi.WebRTCStreamHandler
	FLVStreamHandler        = streamsapi.FLVStreamHandler
	WSStreamHandler         = streamsapi.WSStreamHandler
	MJPEGStreamHandler      = streamsapi.MJPEGStreamHandler
	SnapshotCapturer        = streamsapi.SnapshotCapturer
)

// NewStreamRegistry mirrors the moved constructor for the same compat reason.
func NewStreamRegistry() *StreamRegistry { return streamsapi.NewStreamRegistry() }

// SetStreamRegistry keeps the app-layer wiring surface (builders_http.go)
// unchanged after the streaming domain extraction; the registry itself lives
// in streamsapi.
func (h *Handler) SetStreamRegistry(reg *StreamRegistry) {
	h.streamRegistry = reg
}
