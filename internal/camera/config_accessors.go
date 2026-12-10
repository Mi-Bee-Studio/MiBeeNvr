package camera

// This file holds the lock-free config/manager accessor methods — small reads
// over the immutable snapshot (configs map) plus typed recorder casts and
// sub-manager getters. None of these perform I/O or take a registry lock.
//
// Extracted from manager.go (#225).

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/recorder"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/timelapse"
	"github.com/mickeyzzc/gb28181-go/platform"
)

// GB28181Inviter sends a SIP INVITE to start a media session for a GB28181
// channel. Implemented by the SIP server; called by the camera manager to
// auto-INVITE when a GB28181 recorder starts.
type GB28181Inviter interface {
	InviteChannel(deviceID, channelID string) error
}

// SetGB28181Inviter wires the SIP server for auto-INVITE. When set, starting
// a GB28181 recorder automatically triggers an INVITE to pull the media stream.
func (cm *CameraManager) SetGB28181Inviter(inviter GB28181Inviter) {
	cm.gb28181Inviter = inviter
}

// GB28181SessionEnder tears down a channel's media session end-to-end
// (SIP BYE + local receiver + recorder state). Implemented by the SIP server.
type GB28181SessionEnder interface {
	ByeChannelByID(channelID string) error
}

// SetGB28181SessionEnder wires the session recycler used when a GB28181
// recorder restarts: the old session's AU callback still points at the
// replaced recorder, so the session is recycled before the fresh auto-INVITE.
func (cm *CameraManager) SetGB28181SessionEnder(ender GB28181SessionEnder) {
	cm.gb28181SessionEnder = ender
}

// CameraCount returns the number of configured cameras (O(1), no DB query).
// Used by stats endpoints that only need the count, avoiding a redundant
// ListCameras DB round-trip per request.
func (cm *CameraManager) CameraCount() int {
	return len(cm.loadSnapshot().configs)
}

// GetCameraConfig returns the config for the given camera ID, or nil if not found.
// Lock-free read from the immutable snapshot.
func (cm *CameraManager) GetCameraConfig(cameraID string) *config.CameraConfig {
	return cm.snapshotConfig(cameraID)
}

// ONVIFCameraIDs returns the IDs of all ONVIF-protocol cameras (unordered,
// snapshot read). Consumers that can only act on ONVIF devices (time sync,
// device management) iterate this instead of filtering the full list.
func (cm *CameraManager) ONVIFCameraIDs() []string {
	s := cm.loadSnapshot()
	ids := make([]string, 0, len(s.configs))
	for id, c := range s.configs {
		if c.Protocol == string(model.ProtoONVIF) {
			ids = append(ids, id)
		}
	}
	return ids
}

// GetIngestRecorder returns the IngestRecorder for a camera if it is one, else
// nil. Convenience for the SRT/RTMP servers that need to call WriteNALU /
// OnDisconnect on push cameras.
func (cm *CameraManager) GetIngestRecorder(cameraID string) *recorder.IngestRecorder {
	rec, ok := cm.GetRecorder(cameraID).(*recorder.IngestRecorder)
	if !ok {
		return nil
	}
	return rec
}

// GetAudioPushRecorder returns the push-mode AudioRecorder for a camera if it
// is one, else nil. Used by the WHIP ingest wiring to route audio-only
// publishers (WHIP microphones) into the audio segment pipeline.
func (cm *CameraManager) GetAudioPushRecorder(cameraID string) *recorder.AudioRecorder {
	rec, ok := cm.GetRecorder(cameraID).(*recorder.AudioRecorder)
	if !ok {
		return nil
	}
	return rec
}

// GetTimelapseMergeMgr returns the timelapse rolling merge manager, or nil if not set.
func (cm *CameraManager) GetTimelapseMergeMgr() *timelapse.RollingMergeManager {
	return cm.timelapseMergeMgr
}

// GetGB28181Recorder returns the GB28181Recorder for a camera if it is one, else
// nil. Convenience for the GB28181 SessionManager that needs to call OnInvite/
// OnBye on GB28181 cameras.
func (cm *CameraManager) GetGB28181Recorder(cameraID string) *recorder.GB28181Recorder {
	rec, ok := cm.GetRecorder(cameraID).(*recorder.GB28181Recorder)
	if !ok {
		return nil
	}
	return rec
}

// platformPhotoelectricThermal is the GB/T 28181-2022 光电成像类型 catalog
// marking value for a thermal channel (1 = visible light, 2 = thermal).
const platformPhotoelectricThermal = 2

// SetGB28181ChannelImagingProbe wires the SIP server's channel lookup used
// for dual-spectrum auto-labeling: when a GB channel's catalog entry carries
// PhotoelectricImagingType (gb28181-go v0.15.1), the auto-enrolled camera
// inherits the marking as its imaging_type. Called once at boot, before the
// SIP server starts (same wiring contract as SetMotionActionHandler); nil
// (never set) disables labeling.
func (cm *CameraManager) SetGB28181ChannelImagingProbe(f func(deviceID, channelID string) (int, bool)) {
	cm.gbChannelImagingProbe = f
}

// NewGBChannelImagingProbe adapts the SIP server's device manager — the
// source of catalog channel state — into the probe SetGB28181ChannelImagingProbe
// expects. internal/app wiring uses exactly this constructor.
func NewGBChannelImagingProbe(dm *platform.DeviceManager) func(deviceID, channelID string) (int, bool) {
	return func(deviceID, channelID string) (int, bool) {
		ch, ok := dm.FindChannel(deviceID, channelID)
		if !ok {
			return 0, false
		}
		return ch.PhotoelectricImagingType, true
	}
}

// EnsureGB28181Camera creates a camera entry for a GB28181 channel if one
// doesn't already exist. Called by the SIP server on REGISTER (device pseudo-
// channel) and on Catalog receipt (real video channels) so GB28181 cameras
// auto-appear in the Cameras list — matching ONVIF auto-add. Dedup is by
// channel: a multi-channel device (NVR) gets one camera per video channel.
// Idempotent: if a camera with matching GB28181.ChannelID exists, returns nil.
//
// Cross-protocol dedup (dual-protocol cameras, e.g. ONVIF + GB28181 both
// enabled — possibly on DIFFERENT interface IPs of the same device): before
// creating, the manager resolves the device's ONVIF serial (fingerprint cache
// → DB → live probe of the SIP source IP) and skips when a camera with that
// serial already exists. sourceIP "" (unknown) skips dedup entirely. Setting
// gb28181.allow_same_ip_enroll disables both cross-protocol checks (#596 —
// deliberate dual-protocol setups); manual camera creation (API/web, with
// allow_duplicate) remains the escape hatch otherwise.
//
// The SIP server may retire the channel while this enroll is still running —
// the device-self pseudo-channel as soon as the catalog names the real ones,
// typically before the serial probe below has timed out on a pure-GB camera.
// The enroll is tracked under gbEnrollGate from before its first lookup, so
// that a retire always finds it and wins (gb_enroll.go).
func (cm *CameraManager) EnsureGB28181Camera(deviceID, channelID, name, sourceIP string) error {
	key := gbEnrollKey(deviceID, channelID)
	cm.gbEnroll.begin(key)
	if id, ok := cm.GB28181CameraIDByChannel(deviceID, channelID); ok {
		return cm.gbEnrollSettle(key, deviceID, channelID, id) // Already enrolled
	}
	cam, enroll := cm.gbEnrollCandidate(deviceID, channelID, name, sourceIP)
	if !enroll {
		return cm.gbEnrollSettle(key, deviceID, channelID, "")
	}
	return cm.gbEnrollChannel(key, cam)
}

// gbEnrollCandidate is EnsureGB28181Camera's body up to the add: the
// cross-protocol checks and the camera they let through. enroll is false when
// a collision suppresses enrollment (the device is already enrolled under
// another protocol).
func (cm *CameraManager) gbEnrollCandidate(deviceID, channelID, name, sourceIP string) (cam config.CameraConfig, enroll bool) {
	if sourceIP != "" && !cm.gbAllowSameIPEnroll() {
		// L1: an existing pull camera streams from the same IP.
		if existingID, ok := cm.CameraIDByHostIP(sourceIP); ok {
			slog.Info("gb28181: auto-enroll skipped — another camera already streams from the device IP",
				"device", deviceID, "channel", channelID, "source_ip", sourceIP, "existing_camera", existingID)
			return config.CameraConfig{}, false
		}
		// L2: cross-IP identity — dual-NIC devices register GB28181 from one
		// interface and may stream ONVIF from another. The ONVIF serial is
		// interface-independent; probe (cache → DB → live) and match camera
		// stable IDs / serial numbers.
		if serial, ok := cm.resolveGBDeviceSerial(deviceID, sourceIP); ok {
			if existingID, ok := cm.CameraIDBySerial(serial); ok {
				slog.Info("gb28181: auto-enroll skipped — camera with matching device serial exists (cross-interface dedup)",
					"device", deviceID, "channel", channelID, "source_ip", sourceIP,
					"serial", serial, "existing_camera", existingID)
				return config.CameraConfig{}, false
			}
		}
	} else if sourceIP != "" {
		slog.Info("gb28181: cross-protocol dedup bypassed by allow_same_ip_enroll",
			"device", deviceID, "channel", channelID, "source_ip", sourceIP)
	}

	// Re-enroll inheritance (#1349): a channel that transiently dropped out
	// of the catalog was retired to the archive, and its operator edits
	// (rename, audio flags, recording settings — everything YAML-level) left
	// the config with it. When the channel returns, restore the archived
	// snapshot instead of factory defaults; a fresh catalog name does NOT
	// win. The DB-side fields (group, description) never left the row.
	if cam, ok := cm.gbArchivedChannelConfig(deviceID, channelID); ok {
		slog.Info("gb28181: re-enroll inherits archived config",
			"device", deviceID, "channel", channelID, "camera", cam.ID)
		return cam, true
	}

	cameraName := name
	if cameraName == "" {
		cameraName = "GB28181 " + channelID
	}
	// Voice-input channels (network pickups, GB type code 136) enroll as
	// audio cameras: the library's INVITE negotiates a lone m=audio session
	// (G.711) and the camera records into the standalone-audio pipeline —
	// no video track exists for a video recorder to wait on.
	encoding := ""
	if platform.IsAudioInputChannel(channelID) {
		encoding = string(model.FormatAudio)
	}
	cam = config.CameraConfig{
		ID:       "gb-" + channelID,
		Name:     cameraName,
		Protocol: string(model.ProtoGB28181),
		Encoding: encoding,
		GB28181: config.GB28181ChannelConfig{
			DeviceID:  deviceID,
			ChannelID: channelID,
		},
	}
	// Dual-spectrum auto-labeling: a channel the device's catalog marks as
	// thermal (PhotoelectricImagingType=2, GB/T 28181-2022 — surfaced by
	// gb28181-go v0.15.1) enrolls with imaging_type=thermal, which applies
	// the default policy (AI push skip) via the AddCamera path. Labeling
	// happens only at CREATE time — a later manual imaging_type edit always
	// wins over the catalog marking.
	if probe := cm.gbChannelImagingProbe; probe != nil {
		if t, ok := probe(deviceID, channelID); ok && t == platformPhotoelectricThermal {
			cam.ImagingType = config.ImagingTypeThermal
		}
	}
	return cam, true
}

// gbAllowSameIPEnroll reports the gb28181.allow_same_ip_enroll opt-in (#596).
func (cm *CameraManager) gbAllowSameIPEnroll() bool {
	return cm.cfg != nil && cm.cfg.GB28181.AllowSameIPEnroll
}

// gbArchivedChannelConfig finds an archived camera's config snapshot bound to
// this GB28181 device+channel (#1349). The re-enroll path uses it to restore
// operator edits. Only a snapshot whose parsed binding matches exactly is
// returned, with the identity fields re-stamped from the live binding;
// unparseable snapshots are skipped (fall through to factory defaults).
func (cm *CameraManager) gbArchivedChannelConfig(deviceID, channelID string) (config.CameraConfig, bool) {
	if cm.db == nil {
		return config.CameraConfig{}, false
	}
	raws, err := cm.db.ArchivedCameraConfigJSONs(context.Background())
	if err != nil {
		slog.Warn("gb28181: failed to list archived config snapshots", "error", err)
		return config.CameraConfig{}, false
	}
	for _, raw := range raws {
		var cam config.CameraConfig
		if err := json.Unmarshal([]byte(raw), &cam); err != nil {
			slog.Warn("gb28181: skipping unparseable archived config snapshot", "error", err)
			continue
		}
		if cam.GB28181.DeviceID == deviceID && cam.GB28181.ChannelID == channelID {
			cam.Protocol = string(model.ProtoGB28181)
			cam.GB28181 = config.GB28181ChannelConfig{DeviceID: deviceID, ChannelID: channelID}
			return cam, true
		}
	}
	return config.CameraConfig{}, false
}

// gbSerialCache memoizes probed device serials (device_id → serial) for the
// process lifetime; guarded by gbSerialMu.
var (
	gbSerialMu    sync.Mutex
	gbSerialCache = make(map[string]string)
	// probeGBSerial is the ONVIF serial probe used by cross-protocol dedup;
	// a var so tests can stub the network round-trip.
	probeGBSerial = onvif.ProbeSerial
)

// resolveGBDeviceSerial resolves the ONVIF serial of a GB28181 device by
// probing its SIP source IP (dual-protocol cameras answer GetDeviceInformation
// without auth on every interface). Results are cached in memory and the DB
// (gb28181_fingerprints) — the DB copy also serves the reverse dedup path
// (camera create). ok=false when the device has no reachable unauthenticated
// ONVIF endpoint (pure-GB cameras) — callers fall through to normal enroll.
func (cm *CameraManager) resolveGBDeviceSerial(deviceID, sourceIP string) (string, bool) {
	gbSerialMu.Lock()
	if serial, ok := gbSerialCache[deviceID]; ok {
		gbSerialMu.Unlock()
		return serial, true
	}
	gbSerialMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	serial, ok := probeGBSerial(ctx, sourceIP)
	if !ok {
		return "", false
	}

	gbSerialMu.Lock()
	gbSerialCache[deviceID] = serial
	gbSerialMu.Unlock()
	if cm.db != nil {
		if err := cm.db.UpsertGB28181Fingerprint(ctx, storage.GB28181Fingerprint{
			DeviceID: deviceID, Serial: serial, SourceIP: sourceIP, ProbedAt: time.Now(),
		}); err != nil {
			slog.Debug("gb28181: persist device fingerprint failed", "device", deviceID, "error", err)
		}
	}
	return serial, true
}

// CameraIDByHostIP resolves an active non-GB28181 camera whose pull URL or
// ONVIF endpoint points at the given IP. Used by GB28181 auto-enroll to keep
// one camera per physical device when a dual-protocol camera registers.
// GB28181 cameras are excluded (their dedup key is the channel ID, not IP).
func (cm *CameraManager) CameraIDByHostIP(ip string) (string, bool) {
	return cm.cameraIDByHostIP(ip, func(cfg *config.CameraConfig) bool {
		return cfg.Protocol != string(model.ProtoGB28181)
	})
}

// URLCameraIDByHostIP is CameraIDByHostIP for the cameras identified by a
// stream URL alone (rtsp/http) — what the add form creates for a pull stream.
// Auto-discover dedupes a discovered ONVIF device on its endpoint and serial,
// neither of which a hand-added RTSP/HTTP camera carries, so this is how the
// engine recognizes the same physical device behind such a camera.
func (cm *CameraManager) URLCameraIDByHostIP(ip string) (string, bool) {
	return cm.cameraIDByHostIP(ip, func(cfg *config.CameraConfig) bool {
		return cfg.Protocol == string(model.ProtoRTSP) || cfg.Protocol == string(model.ProtoHTTP)
	})
}

func (cm *CameraManager) cameraIDByHostIP(ip string, include func(*config.CameraConfig) bool) (string, bool) {
	if ip == "" {
		return "", false
	}
	snap := cm.loadSnapshot()
	for _, cfg := range snap.configs {
		if include(cfg) && cameraHostIP(cfg) == ip {
			return cfg.ID, true
		}
	}
	return "", false
}

// CameraIDBySerial resolves a camera by its stable hardware serial — the
// cross-protocol identity for dual-NIC dedup. ONVIF cameras auto-populate
// StableID from the device serial on first connection (crud.go reverse
// lookup), making it the natural join key against the GB28181 fingerprint.
func (cm *CameraManager) CameraIDBySerial(serial string) (string, bool) {
	if serial == "" {
		return "", false
	}
	snap := cm.loadSnapshot()
	for _, cfg := range snap.configs {
		if cfg.Protocol == string(model.ProtoGB28181) {
			continue
		}
		if cfg.StableID == serial {
			return cfg.ID, true
		}
	}
	return "", false
}

// cameraHostIP extracts the host from a camera's URL or ONVIF endpoint
// ("" when neither carries one — push/ingest cameras, GB28181, xiaomi P2P).
func cameraHostIP(cfg *config.CameraConfig) string {
	for _, raw := range []string{cfg.URL, cfg.ONVIFEndpoint} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
		if host, _, err := net.SplitHostPort(raw); err == nil && host != "" {
			return host
		}
	}
	return ""
}

// GB28181CameraIDByChannel resolves the MiBee camera bound to a GB28181
// device/channel pair by scanning camera configs — independent of the
// "gb-<channelID>" naming convention so manually created cameras resolve too.
func (cm *CameraManager) GB28181CameraIDByChannel(deviceID, channelID string) (string, bool) {
	snap := cm.loadSnapshot()
	for _, cfg := range snap.configs {
		if cfg.Protocol == string(model.ProtoGB28181) &&
			cfg.GB28181.DeviceID == deviceID &&
			cfg.GB28181.ChannelID == channelID {
			return cfg.ID, true
		}
	}
	return "", false
}

// GB28181CameraConfigByChannelID resolves the camera config bound to a
// channel ID alone. Used by the stall-watchdog re-invite, whose library
// callback carries only the channel ID: GB channel IDs embed the device ID,
// so a channel matches at most one camera. Like GB28181CameraIDByChannel it
// scans configs instead of assuming the auto-enroll "gb-<channelID>" ID, so
// manually created cameras re-invite too.
func (cm *CameraManager) GB28181CameraConfigByChannelID(channelID string) (config.CameraConfig, bool) {
	snap := cm.loadSnapshot()
	for _, cfg := range snap.configs {
		if cfg.Protocol == string(model.ProtoGB28181) && cfg.GB28181.ChannelID == channelID {
			return *cfg, true
		}
	}
	return config.CameraConfig{}, false
}

// ArchiveGB28181Camera soft-removes the camera auto-enrolled for a channel —
// used when a catalog supersedes the device-self pseudo-channel (#352).
// Archives preserve recordings; a no-op when no camera is bound.
//
// A channel whose enroll is still in flight has no camera to archive yet.
// The request is left with that enroll, which yields or archives what it
// ends up creating (gb_enroll.go).
func (cm *CameraManager) ArchiveGB28181Camera(deviceID, channelID string) error {
	if cm.gbEnroll.retire(gbEnrollKey(deviceID, channelID)) {
		slog.Info("gb28181: channel retired while its enroll was in flight — the enroll will yield",
			"device", deviceID, "channel", channelID)
		return nil
	}
	cameraID, ok := cm.GB28181CameraIDByChannel(deviceID, channelID)
	if !ok {
		return nil
	}
	return cm.ArchiveCamera(context.Background(), cameraID)
}

// RetireGB28181Camera archives the camera bound to a channel a device no
// longer lists in a complete catalog (gb28181-go CameraRetirer, #177). The
// library asserts this from the wired enroller, so implementing it here is
// what turns a dead channel into an archived camera instead of a 404 entry.
// No-op when no camera is bound; idempotent across catalog refreshes.
func (cm *CameraManager) RetireGB28181Camera(deviceID, channelID string) error {
	return cm.ArchiveGB28181Camera(deviceID, channelID)
}

// GB28181NALUWriter returns the recorder's AU callback for a GB28181 camera,
// or nil. The SIP server uses this to bridge RTP receiver output directly
// into the recorder pipeline at access-unit granularity.
//
// The returned closure resolves the recorder PER CALL (a lock-free snapshot
// read). A camera re-created mid-session — config reload, auto-enroll
// supersede, the 2026-10-22 22:07 field incident — swaps the manager's
// recorder under the same ID, and a writer pinned to the old instance would
// silently drop every AU while the session reports "playing".
func (cm *CameraManager) GB28181NALUWriter(cameraID string) func(au [][]byte, ptsTicks int64, isIDR bool) {
	if cm.GetGB28181Recorder(cameraID) == nil {
		return nil // audio-only channel: no video recorder by design
	}
	return func(au [][]byte, ptsTicks int64, isIDR bool) {
		if rec := cm.GetGB28181Recorder(cameraID); rec != nil {
			rec.WriteNALU(au, ptsTicks, isIDR)
		}
	}
}

// GB28181AudioWriter returns the recorder's audio-frame callback for a
// GB28181 camera, or nil. The SIP server bridges demuxed PS audio frames
// (G.711/AAC) into the recorder for MP4 muxing and live hub broadcast.
// Voice-input channels (encoding=audio) have no video recorder at all —
// their push-mode AudioRecorder is armed from the first frame's codec
// (A-law for the negotiated PT 8, mu-law for bare PT 0) and fed per AU.
//
// Like GB28181NALUWriter, the closure resolves the recorder per call, so a
// mid-session camera re-creation re-attaches to the NEW recorder. Arming
// follows the instance: a fresh AudioRecorder starts unarmed, so the codec
// snapshot is (re)taken whenever the resolved recorder changes.
func (cm *CameraManager) GB28181AudioWriter(cameraID string) func(codec string, data, config []byte, ptsTicks int64, samples int) {
	if cm.GetAudioPushRecorder(cameraID) == nil && cm.GetGB28181Recorder(cameraID) == nil {
		return nil
	}
	var lastArmed atomic.Pointer[recorder.AudioRecorder]
	arm := func(ar *recorder.AudioRecorder, codec string) {
		if lastArmed.Load() == ar {
			return
		}
		switch codec {
		case "g711a", "g711u":
			ar.ArmPushFormat(codec, 8000, 1)
		case "aac":
			ar.ArmPushFormat("aac", 0, 0)
		default:
			// Unknown codec strings still arm the G.711 default shape —
			// the GB audio-only SDP only ever negotiates G.711.
			ar.ArmPushFormat("g711", 8000, 1)
		}
		lastArmed.Store(ar)
	}
	return func(codec string, data, config []byte, ptsTicks int64, samples int) {
		if rec := cm.GetGB28181Recorder(cameraID); rec != nil {
			rec.WriteAudio(codec, data, config, ptsTicks, samples)
			return
		}
		ar := cm.GetAudioPushRecorder(cameraID)
		if ar == nil {
			return // camera gone mid-session; the stall watchdog recycles the session if this persists
		}
		arm(ar, codec)
		ar.WritePushAU(data)
	}
}

// OnGB28181Invite marks the SIP dialog of the camera's recorder as up (the
// recorder turns Recording once media arrives). Voice-input channels map the
// session start onto the push-audio lifecycle instead.
func (cm *CameraManager) OnGB28181Invite(cameraID string) {
	if rec := cm.GetGB28181Recorder(cameraID); rec != nil {
		rec.OnInvite()
		return
	}
	if ar := cm.GetAudioPushRecorder(cameraID); ar != nil {
		ar.PushConnected()
	}
}

// OnGB28181Bye transitions the recorder to Reconnecting state (and, for
// voice-input channels, finalizes the open audio segment — the BYE is the
// natural segment boundary, same as a WHIP publisher leaving).
func (cm *CameraManager) OnGB28181Bye(cameraID string) {
	if rec := cm.GetGB28181Recorder(cameraID); rec != nil {
		rec.OnBye()
		return
	}
	if ar := cm.GetAudioPushRecorder(cameraID); ar != nil {
		ar.PushDisconnected()
	}
}

// NewGB28181PlaybackSink creates a dedicated recorder that muxes a fetched
// device-side recording (playback INVITE, #337) into the normal recordings
// pipeline — segments on disk, recordings rows, SegmentCompleted events —
// attributed to cameraID. Independent of the live recorder so live streaming
// and playback fetching coexist on the same camera.
func (cm *CameraManager) NewGB28181PlaybackSink(cameraID string) (platform.AUWriter, error) {
	cam := cm.snapshotConfig(cameraID)
	if cam == nil || cam.Protocol != string(model.ProtoGB28181) {
		return nil, fmt.Errorf("camera %q is not a GB28181 camera", cameraID)
	}
	enc := cam.Encoding
	if enc == "" {
		enc = string(model.FormatH264)
	}
	segDur := recorder.DefaultSegmentDur
	if d, err := time.ParseDuration(cm.cfg.Storage.SegmentDuration); err == nil {
		segDur = d
	}
	rec := recorder.NewGB28181Recorder(recorder.GB28181Config{
		CameraID:      cameraID,
		Encoding:      enc,
		SegmentDur:    segDur,
		Store:         cm.store,
		DB:            cm.db,
		Metrics:       cm.metrics,
		EventBus:      cm.eventBus,
		RecordEnabled: true,
		AudioEnabled:  cam.AudioEnabled,
	}, nil)
	rec.Hub = streamhub.New()
	rec.Hub.SetCameraID(cameraID)
	if err := rec.Start(context.Background()); err != nil {
		return nil, err
	}
	rec.OnInvite()
	return rec, nil
}

// GB28181PlaybackAudioWriter adapts a playback sink into an audio writer.
// The sink recorder implements this itself; kept for interface symmetry with
// the live path (GB28181AudioWriter).
func (cm *CameraManager) GB28181PlaybackAudioWriter(cameraID string) func(codec string, data, config []byte, ptsTicks int64, samples int) {
	return nil
}

// UpdateGB28181DeviceMeta backfills Brand/Model on the cameras bound to a
// GB28181 device from its DeviceInfo response. Empty camera fields only —
// user-entered values always win. Non-fatal: a failed update leaves the
// camera unchanged.
func (cm *CameraManager) UpdateGB28181DeviceMeta(deviceID, manufacturer, modelName string) error {
	cm.configMu.Lock()
	camIDs := make([]string, 0, 4)
	for i := range cm.cfg.Cameras {
		c := &cm.cfg.Cameras[i]
		if c.Protocol == "gb28181" && c.GB28181.DeviceID == deviceID {
			camIDs = append(camIDs, c.ID)
		}
	}
	cm.configMu.Unlock()
	if len(camIDs) == 0 || cm.db == nil {
		return nil
	}

	// Brand/Model are DB-only fields (CameraRow) — read each row and fill
	// the empty ones, leaving user-entered values untouched.
	updated := 0
	for _, id := range camIDs {
		row, err := cm.db.GetCamera(context.Background(), id)
		if err != nil || row == nil {
			continue
		}
		brand, mdl := row.Brand, row.Model
		if brand == "" && manufacturer != "" {
			brand = manufacturer
		}
		if mdl == "" && modelName != "" {
			mdl = modelName
		}
		if brand == row.Brand && mdl == row.Model {
			continue
		}
		if err := cm.db.UpdateCameraMetadata(context.Background(), id,
			row.Description, row.Location, brand, mdl, row.SerialNumber, row.RetentionDays); err != nil {
			return err
		}
		updated++
	}
	if updated > 0 {
		logger.Info("gb28181: camera meta backfilled from device info",
			"device_id", deviceID, "cameras", updated)
	}
	return nil
}

// GB28181RecordingWanted reports whether the camera bound to a channel wants
// recording (nil RecordingEnabled = record by default). The alarm linkage
// leaves such sessions to the recorder's own reconnect loop (#355).
func (cm *CameraManager) GB28181RecordingWanted(deviceID, channelID string) bool {
	cameraID, ok := cm.GB28181CameraIDByChannel(deviceID, channelID)
	if !ok {
		return false // no camera → alarm linkage owns the session lifecycle
	}
	cam := cm.snapshotConfig(cameraID)
	if cam == nil {
		return false
	}
	return cm.cfg.RecordingGate(cam.RecordingEnabled)
}

// ApplyRecordingDefault applies a changed global recording.default_enabled:
// cameras without an explicit recording_enabled inherit the new value, and
// every RUNNING camera whose effective gate actually flipped gets a recorder
// stop/start (the writeFrames loop reads the gate once at Start — the same
// semantics as the per-camera toggle in UpdateCamera). Cameras the user
// manually stopped are left alone; they pick the gate up on their next start.
// Returns the restarted camera IDs. Callers own concurrency (run it detached —
// a fleet-wide restart can take a while).
func (cm *CameraManager) ApplyRecordingDefault(enabled bool) []string {
	statuses := cm.Status()
	var restarted []string
	for _, id := range cm.camerasInheritingRecordingDefault() {
		switch statuses[id] {
		case model.StatusRecording, model.StatusReconnecting:
			// Running: recycle so the rebuilt recorder reads the new gate.
		default:
			continue // stopped/error by user intent — leave for the next start
		}
		if err := cm.StopCamera(context.Background(), id); err != nil {
			slog.Warn("recording default change: stop failed", "camera_id", id, "error", err)
			continue
		}
		if err := cm.StartCamera(context.Background(), id); err != nil {
			slog.Warn("recording default change: start failed", "camera_id", id, "error", err)
			continue
		}
		restarted = append(restarted, id)
	}
	if len(restarted) > 0 {
		slog.Info("recording default change applied", "default_enabled", enabled, "restarted", len(restarted))
	}
	return restarted
}

// camerasInheritingRecordingDefault lists camera IDs that have no explicit
// recording_enabled and therefore follow recording.default_enabled.
func (cm *CameraManager) camerasInheritingRecordingDefault() []string {
	cm.configMu.Lock()
	defer cm.configMu.Unlock()
	var inherited []string
	for i := range cm.cfg.Cameras {
		if cm.cfg.Cameras[i].RecordingEnabled == nil {
			inherited = append(inherited, cm.cfg.Cameras[i].ID)
		}
	}
	return inherited
}

// GB28181SubChannelID returns the persisted sub-channel code for the camera
// bound to a main channel ("" when unbound or none), #560.
func (cm *CameraManager) GB28181SubChannelID(deviceID, channelID string) string {
	cameraID, ok := cm.GB28181CameraIDByChannel(deviceID, channelID)
	if !ok {
		return ""
	}
	cam := cm.snapshotConfig(cameraID)
	if cam == nil {
		return ""
	}
	return cam.GB28181.SubChannelID
}

// SetGB28181SubChannel persists the probed sub-channel code on the camera
// bound to a main channel (#560). Fill-once: an existing value (manual or a
// raced probe) always wins. YAML is the source of truth for GB28181 bindings
// (the DB row injects it at API response time), so persisting means the
// config file. The camera's on-demand sub puller re-resolves on its next
// Acquire — no restart needed for a newly probed code.
func (cm *CameraManager) SetGB28181SubChannel(deviceID, channelID, subChannelID string) error {
	cameraID, ok := cm.GB28181CameraIDByChannel(deviceID, channelID)
	if !ok {
		return fmt.Errorf("camera bound to device %s channel %s not found", deviceID, channelID)
	}
	cm.configMu.Lock()
	set := false
	for i := range cm.cfg.Cameras {
		if cm.cfg.Cameras[i].ID == cameraID {
			if cm.cfg.Cameras[i].GB28181.SubChannelID != "" { // raced a manual write
				cm.configMu.Unlock()
				return nil
			}
			cm.cfg.Cameras[i].GB28181.SubChannelID = subChannelID
			set = true
			break
		}
	}
	cm.configMu.Unlock()
	if !set {
		return fmt.Errorf("camera %s not found in config", cameraID)
	}
	if err := cm.persistConfig(); err != nil {
		return fmt.Errorf("persist config: %w", err)
	}
	slog.Info("gb28181: persisted probed sub_channel_id", "camera", cameraID, "sub_channel_id", subChannelID)
	return nil
}

// SyncIngestEncoding reconciles an ingest (push-in) camera's configured
// encoding with the codec its publisher's stream actually carries. The RTMP
// ingest server reports the analyzed track ("h264"/"h265") on every publisher
// connect; the camera entry's encoding is a manual annotation that can go
// stale (e.g. the upstream relay switched from transcoded H.264 to passthrough
// H.265) and a stale annotation makes the player pick an unplayable protocol
// with no error anywhere. Auto-detection wins; manual config is the fallback
// for when no publisher has ever connected.
//
// Scoped to push-in protocols on purpose: pull recorders (ONVIF/RTSP) keep the
// existing fill-once ensureEncoding semantics, because a user may deliberately
// pin stream_encoding to work around a camera whose SDP lies (claimedEncoding).
// Ingest has no equivalent legitimate pin — the track analysis reads the real
// stream, not a claim.
func (cm *CameraManager) SyncIngestEncoding(cameraID, encoding string) {
	switch encoding {
	case "h264", "h265":
	default:
		return
	}
	cm.configMu.Lock()
	changed := false
	for i := range cm.cfg.Cameras {
		c := &cm.cfg.Cameras[i]
		if c.ID != cameraID {
			continue
		}
		if c.Protocol != string(model.ProtoRTMP) {
			cm.configMu.Unlock()
			return
		}
		if strings.TrimSpace(c.Encoding) != encoding {
			c.Encoding = encoding
			changed = true
		}
		break
	}
	cm.configMu.Unlock()
	if !changed {
		return
	}
	if err := cm.persistConfig(); err != nil {
		logger.Warn("ingest encoding sync: persist config failed", "camera_id", cameraID, "encoding", encoding, "error", err)
	}
	if cm.db != nil {
		if err := cm.db.UpdateCameraEncoding(context.Background(), cameraID, encoding); err != nil {
			logger.Warn("ingest encoding sync: db update failed", "camera_id", cameraID, "encoding", encoding, "error", err)
		}
	}
	logger.Info("ingest encoding auto-synced from publisher stream",
		"camera_id", cameraID, "encoding", encoding)
}
