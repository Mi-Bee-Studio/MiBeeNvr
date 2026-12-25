package gbapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func wrap(deps Deps, fn func(*server, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	if deps.Resolve == nil {
		s := &server{deps: deps}
		return func(w http.ResponseWriter, r *http.Request) {
			fn(s, w, r)
		}
	}
	resolve := deps.Resolve
	return func(w http.ResponseWriter, r *http.Request) {
		fn(&server{deps: resolve()}, w, r)
	}
}

// Register mounts the GB28181/ONVIF domain on the authed router: the GB
// platform tree, the ONVIF discovery/probe endpoints, and the camera-tree
// children that belong to this domain (ptz/onvif/gb-talk — registered flat;
// chi forbids mounting the same pattern twice).
func Register(r chi.Router, deps Deps) {
	r.Route("/api/gb28181", func(r chi.Router) {
		r.Get("/devices", wrap(deps, (*server).handleListGB28181Devices))
		r.Get("/cascade/status", wrap(deps, (*server).handleGB28181CascadeStatus))
		r.Route("/devices/{id}", func(r chi.Router) {
			r.Get("/channels", wrap(deps, (*server).handleListGB28181Channels))
			r.Post("/catalog-refresh", wrap(deps, (*server).handleCatalogRefresh))
			r.Get("/alarms", wrap(deps, (*server).handleGB28181DeviceAlarms))
			r.Get("/positions", wrap(deps, (*server).handleGB28181DevicePositions))
		})
		r.Route("/channels/{id}", func(r chi.Router) {
			r.Post("/invite", wrap(deps, (*server).handleInviteChannel))
			r.Post("/bye", wrap(deps, (*server).handleByeChannel))
			r.Post("/ptz", wrap(deps, (*server).handlePTZChannel))
			r.Post("/lens", wrap(deps, (*server).handleChannelLensControl))
			r.Post("/aux-switch", wrap(deps, (*server).handleChannelAuxSwitch))
			r.Post("/control", wrap(deps, (*server).handleChannelDeviceControl))
			r.Get("/records", wrap(deps, (*server).handleChannelRecords))
			r.Post("/playback", wrap(deps, (*server).handleChannelPlaybackStart))
			r.Get("/playback", wrap(deps, (*server).handleChannelPlaybackStatus))
			r.Delete("/playback", wrap(deps, (*server).handleChannelPlaybackStop))
			r.Post("/playback/control", wrap(deps, (*server).handleChannelPlaybackControl))
			r.Post("/download", wrap(deps, (*server).handleChannelDownloadStart))
			r.Get("/download", wrap(deps, (*server).handleChannelPlaybackStatus))
			r.Delete("/download", wrap(deps, (*server).handleChannelPlaybackStop))
			// GB/T 28181-2022 on-demand capture (#708)
			r.Post("/snapshot", wrap(deps, (*server).handleGB28181ChannelSnapshot))
			r.Post("/record", wrap(deps, (*server).handleGB28181ChannelRecord))
		})
	})

	r.Post("/api/onvif/discover", wrap(deps, (*server).handleONVIFDiscover))
	r.Get("/api/onvif/discover/{ip}", wrap(deps, (*server).handleONVIFDeviceDetail))
	r.Post("/api/onvif/probe", wrap(deps, (*server).handleONVIFProbe))

	// --- children of the /api/cameras/{id} tree owned by this domain ---
	// GB28181 voice intercom (talk): WS ingest + status (#341)
	r.Get("/api/cameras/{id}/gb28181/talk", wrap(deps, (*server).handleGB28181TalkWS))
	r.Get("/api/cameras/{id}/gb28181/talk/status", wrap(deps, (*server).handleGB28181TalkStatus))
	r.Get("/api/cameras/{id}/onvif/profiles", wrap(deps, (*server).handleONVIFCameraProfiles))
	r.Get("/api/cameras/{id}/onvif/capabilities", wrap(deps, (*server).handleONVIFCapabilities))
	r.Post("/api/cameras/{id}/ptz/move", wrap(deps, (*server).handlePTZMove))
	r.Post("/api/cameras/{id}/ptz/stop", wrap(deps, (*server).handlePTZStop))
	r.Get("/api/cameras/{id}/ptz/status", wrap(deps, (*server).handlePTZStatus))
	r.Get("/api/cameras/{id}/ptz/presets", wrap(deps, (*server).handlePTZGetPresets))
	// Preset patrol (#1443) — config + runtime control, ONVIF cameras.
	r.Get("/api/cameras/{id}/patrol", wrap(deps, (*server).handlePatrolGet))
	r.Put("/api/cameras/{id}/patrol", wrap(deps, (*server).handlePatrolPut))
	r.Post("/api/cameras/{id}/patrol/start", wrap(deps, (*server).handlePatrolStart))
	r.Post("/api/cameras/{id}/patrol/stop", wrap(deps, (*server).handlePatrolStop))
	r.Post("/api/cameras/{id}/patrol/pause", wrap(deps, (*server).handlePatrolPause))
	r.Post("/api/cameras/{id}/patrol/resume", wrap(deps, (*server).handlePatrolResume))
	r.Post("/api/cameras/{id}/ptz/presets", wrap(deps, (*server).handlePTZCreatePreset))
	r.Post("/api/cameras/{id}/ptz/presets/{token}/goto", wrap(deps, (*server).handlePTZGoToPreset))
	r.Delete("/api/cameras/{id}/ptz/presets/{token}", wrap(deps, (*server).handlePTZDeletePreset))
	r.Get("/api/cameras/{id}/snapshot/uri", wrap(deps, (*server).handleSnapshotGetUri))
	r.Get("/api/cameras/{id}/imaging/settings", wrap(deps, (*server).handleImagingGetSettings))
	r.Put("/api/cameras/{id}/imaging/settings", wrap(deps, (*server).handleImagingSetSettings))
	r.Get("/api/cameras/{id}/imaging/options", wrap(deps, (*server).handleImagingGetOptions))
	// Device management
	r.Post("/api/cameras/{id}/onvif/reboot", wrap(deps, (*server).handleONVIFReboot))
	r.Get("/api/cameras/{id}/onvif/network", wrap(deps, (*server).handleONVIFGetNetwork))
	r.Put("/api/cameras/{id}/onvif/network", wrap(deps, (*server).handleONVIFSetNetwork))
	r.Get("/api/cameras/{id}/onvif/users", wrap(deps, (*server).handleONVIFGetUsers))
	r.Post("/api/cameras/{id}/onvif/users", wrap(deps, (*server).handleONVIFCreateUsers))
	r.Delete("/api/cameras/{id}/onvif/users", wrap(deps, (*server).handleONVIFDeleteUsers))
	r.Put("/api/cameras/{id}/onvif/users/{username}", wrap(deps, (*server).handleONVIFSetUser))
}

// RegisterPublic mounts the GB28181 snapshot-upload callback (public group,
// rate-limited — the session ID in the URL is the credential; devices cannot
// BasicAuth, #708). No-op when the snapshot manager is absent and GB28181
// hot-reload is not wired.
func RegisterPublic(r chi.Router, deps Deps) {
	if deps.SnapMgr == nil && !deps.HotGB28181 {
		return
	}
	r.Post("/api/gb28181/snapshot/upload", wrap(deps, (*server).handleGB28181SnapshotUpload))
}
