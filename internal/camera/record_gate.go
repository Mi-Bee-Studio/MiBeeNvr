package camera

import (
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/recorder"
)

// recordGate returns the per-camera runtime recording switch, creating it on
// first use. Recorders that support it read the gate per frame, so toggling
// recording_enabled no longer costs a recorder restart (#1225).
func (cm *CameraManager) recordGate(cam config.CameraConfig) *recorder.RecordGate {
	cm.recordGatesMu.Lock()
	defer cm.recordGatesMu.Unlock()
	if cm.recordGates == nil {
		cm.recordGates = make(map[string]*recorder.RecordGate)
	}
	if g, ok := cm.recordGates[cam.ID]; ok {
		return g
	}
	g := recorder.NewRecordGate(cm.cfg.RecordingGate(cam.RecordingEnabled))
	cm.recordGates[cam.ID] = g
	return g
}

// lookupRecordGate returns the gate only when a recorder was built for the
// camera (a stopped camera has no gate, so updates fall back to restart).
func (cm *CameraManager) lookupRecordGate(cameraID string) *recorder.RecordGate {
	cm.recordGatesMu.Lock()
	defer cm.recordGatesMu.Unlock()
	return cm.recordGates[cameraID]
}

type recordGateSetter interface {
	SetRecordGate(*recorder.RecordGate)
}

// attachRecordGate wires the runtime switch into every recorder that supports
// it. Called from createRecorder before Start.
func (cm *CameraManager) attachRecordGate(cam config.CameraConfig, rec model.Recorder) {
	setter, ok := rec.(recordGateSetter)
	if !ok {
		return
	}
	setter.SetRecordGate(cm.recordGate(cam))
}
