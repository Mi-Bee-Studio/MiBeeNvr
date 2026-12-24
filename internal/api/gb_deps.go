package api

import (
	"net/http"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api/camerasapi"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api/gbapi"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api/streamsapi"
)

// gbDeps adapts the Handler's fields to the GB28181/ONVIF domain Deps.
func gbDeps(h *Handler) gbapi.Deps {
	d := h.snapshotGBDeps()
	d.Resolve = h.snapshotGBDeps
	d.HotGB28181 = h.onGB28181Changed != nil
	return d
}

func (h *Handler) snapshotGBDeps() gbapi.Deps {
	h.gbMu.RLock()
	devMgr := h.gb28181DeviceMgr
	snapMgr := h.gb28181SnapMgr
	ptz := h.gb28181PTZ
	catalog := h.gb28181Catalog
	inviter := h.gb28181Inviter
	bye := h.gb28181Bye
	cascade := h.gb28181Cascade
	commander := h.gb28181Commander
	media := h.gb28181Media
	h.gbMu.RUnlock()
	return gbapi.Deps{
		DB:        h.db,
		Config:    h.config,
		Cam:       h.camMgr,
		DeviceMgr: devMgr,
		Records:   h.gb28181Records,
		SnapMgr:   snapMgr,
		PTZ:       ptz,
		Catalog:   catalog,
		Inviter:   inviter,
		Bye:       bye,
		Cascade:   cascade,
		Commander: commander,
		Media:     media,
		PTZSuppress: func(cameraID string, window time.Duration) {
			h.suppressPTZMotion(cameraID, window)
		},
		Patrol: h.patrolMgr,
		XiaomiVectorMove: func(w http.ResponseWriter, cameraID string, pan, tilt, zoom float64) {
			camerasapi.HandleXiaomiVectorPTZMove(camerasDeps(h), w, cameraID, pan, tilt, zoom)
		},
		XiaomiMotorCommand: func(cameraID, direction string, speed int) error {
			return camerasapi.XiaomiMotorCommand(camerasDeps(h), cameraID, direction, speed)
		},
		XiaomiPTZStatusCode: camerasapi.XiaomiPTZStatusCode,
	}
}

// Compat aliases: the GB interfaces moved into gbapi; the api root keeps the
// names for its remaining wiring/tests (app setters + flow sessions).
type (
	GBCommander          = gbapi.GBCommander
	gbCommander          = gbapi.GBCommander
	GB28181InviteSender  = gbapi.GB28181InviteSender
	GB28181ByeSender     = gbapi.GB28181ByeSender
	GB28181CascadeStatus = gbapi.GB28181CascadeStatus
	GB28181DeviceMedia   = gbapi.GB28181DeviceMedia
	GB28181SessionStatus = streamsapi.GB28181SessionStatus
)
