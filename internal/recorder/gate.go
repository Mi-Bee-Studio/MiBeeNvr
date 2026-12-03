package recorder

import "sync/atomic"

// RecordGate is the runtime recording switch for one camera (#1225). It lets
// the camera manager flip live-only/recording without restarting the recorder
// (a restart costs seconds per camera and reconnects RTSP).
type RecordGate struct{ enabled atomic.Bool }

// NewRecordGate returns a gate in the given state.
func NewRecordGate(on bool) *RecordGate {
	g := &RecordGate{}
	g.enabled.Store(on)
	return g
}

// Set flips the gate; the write path reads it per frame.
func (g *RecordGate) Set(on bool) { g.enabled.Store(on) }

// Enabled reports whether segments should be written.
func (g *RecordGate) Enabled() bool { return g.enabled.Load() }
