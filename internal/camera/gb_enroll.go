package camera

// gb_enroll.go — orders GB28181 auto-enroll against retire for one channel.
//
// The SIP server launches EnsureGB28181Camera on a goroutine and may retire
// the very channel moments later — the device-self pseudo-channel once the
// catalog names the real ones, a channel the catalog stopped listing — while
// that enroll is still running inside its ONVIF serial probe. The retire then
// finds no camera to archive, and the late enroll leaves a ghost behind: a
// camera bound to a channel the platform already dropped, listed next to the
// real channel's camera.
//
// gbEnrollGate lets the retire win without making the SIP thread wait on the
// probe: a retire that lands while an enroll is in flight is remembered, and
// the enroll settles it — skipping its add, or archiving the camera it finds
// or ends up creating.

import (
	"context"
	"log/slog"
	"sync"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

// gbEnrollGate tracks, per GB28181 channel, the enrolls in flight and the
// retire requests that reached them. Zero value is ready; a channel has state
// only while an enroll of it is in flight.
type gbEnrollGate struct {
	mu     sync.Mutex
	states map[string]*gbEnrollState
}

type gbEnrollState struct {
	inflight int
	retire   bool
}

// gbEnrollKey is the gate's per-channel key.
func gbEnrollKey(deviceID, channelID string) string {
	return deviceID + "/" + channelID
}

// begin marks an enroll of the channel as in flight.
func (g *gbEnrollGate) begin(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.states == nil {
		g.states = make(map[string]*gbEnrollState)
	}
	st := g.states[key]
	if st == nil {
		st = &gbEnrollState{}
		g.states[key] = st
	}
	st.inflight++
}

// retire records a retire request for the channel and reports whether an
// enroll is still in flight. The caller then leaves the channel to that
// enroll, which settles the request.
func (g *gbEnrollGate) retire(key string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.states[key]
	if st == nil {
		return false
	}
	st.retire = true
	return true
}

// pending reports whether an in-flight enroll must give up before adding.
func (g *gbEnrollGate) pending(key string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.states[key]
	return st != nil && st.retire
}

// end closes one in-flight enroll and reports whether a retire arrived while
// it was running.
func (g *gbEnrollGate) end(key string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.states[key]
	if st == nil {
		return false
	}
	retire := st.retire
	st.inflight--
	if st.inflight <= 0 {
		delete(g.states, key)
	}
	return retire
}

// gbEnrollAdd is the add at the heart of an enroll: the manager's addCamera,
// announced as an engine's add. A var so tests can hold an enroll mid-add
// (the probeGBSerial seam pattern).
var gbEnrollAdd = func(cm *CameraManager, ctx context.Context, cam config.CameraConfig, announce string) (string, error) {
	return cm.addCamera(ctx, cam, announce)
}

// gbEnrollChannel adds a channel's camera under the enroll opened for key.
func (cm *CameraManager) gbEnrollChannel(key string, cam config.CameraConfig) error {
	deviceID, channelID := cam.GB28181.DeviceID, cam.GB28181.ChannelID
	// Retired while the candidate was resolved: adding would only announce and
	// start a camera for a channel the platform already dropped.
	if cm.gbEnroll.pending(key) {
		return cm.gbEnrollSettle(key, deviceID, channelID, "")
	}
	id, err := gbEnrollAdd(cm, context.Background(), cam, cameraSourceAuto)
	if err != nil {
		// Nothing was added, so a retire that landed has nothing to settle.
		cm.gbEnroll.end(key)
		return err
	}
	return cm.gbEnrollSettle(key, deviceID, channelID, id)
}

// gbEnrollSettle closes the enroll of key and finishes a retire that reached
// it. cameraID is the camera the channel holds once the enroll is done, if
// any: the retire itself found the enroll in flight and left the channel to
// it, so the camera is archived here.
func (cm *CameraManager) gbEnrollSettle(key, deviceID, channelID, cameraID string) error {
	if !cm.gbEnroll.end(key) {
		return nil
	}
	if cameraID == "" {
		slog.Info("gb28181: auto-enroll skipped — channel was retired while enrolling",
			"device", deviceID, "channel", channelID)
		return nil
	}
	slog.Info("gb28181: channel retired while enrolling — archiving its camera",
		"device", deviceID, "channel", channelID, "camera_id", cameraID)
	return cm.ArchiveCamera(context.Background(), cameraID)
}
