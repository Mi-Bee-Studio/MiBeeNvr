package p2p

import (
	peer "github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2psdk"
)

// SetBindingState drives the signaling long connection from the authoritative
// binding count and publishes the pending update flag for the next heartbeat.
// A digest change (or a change in bound/quota) bumps rev and marks
// update_pending until the server acknowledges it.
func (m *Manager) SetBindingState(bound, quota int, digest string) {
	m.hbMu.Lock()
	changed := m.hbExt.BoundCount != bound || m.hbExt.Quota != quota || m.hbExt.BindingsDigest != digest
	if changed {
		m.hbExt.Rev++
		m.hbExt.UpdatePending = true
		m.hbExt.UpdateKind = "binding"
	}
	m.hbExt.BoundCount = bound
	m.hbExt.Quota = quota
	m.hbExt.BindingsDigest = digest
	m.hbMu.Unlock()

	active := bound > 0
	prev := m.bindingActive.Swap(active)
	if !active {
		m.online.Store(false)
		m.addEvent("offline", "", "no active bindings")
	} else if !prev {
		// First binding (or re-bind after full unbind): wake Run immediately.
		select {
		case m.redial <- struct{}{}:
		default:
		}
	}
}

// heartbeatExt returns a snapshot for the SDK's next app-level ping.
func (m *Manager) heartbeatExt() *peer.HeartbeatExt {
	m.hbMu.Lock()
	ext := m.hbExt
	m.hbMu.Unlock()
	return &ext
}

// OnHeartbeatExt consumes ext fields returned by the server. update_ack
// clears the local pending flag; server_update_pending asks the host to
// re-fetch authoritative bindings/quota via the registered handler.
func (m *Manager) OnHeartbeatExt(ext *peer.HeartbeatExt) {
	if ext == nil {
		return
	}
	m.hbMu.Lock()
	if ext.UpdateAck >= m.hbExt.Rev && m.hbExt.UpdatePending {
		m.hbExt.UpdatePending = false
	}
	merged := m.hbExt
	m.hbMu.Unlock()
	if m.heartbeatObs != nil {
		m.heartbeatObs(&merged, true, "")
	}
	if ext.ServerUpdatePending && m.serverUpdateFn != nil {
		m.serverUpdateFn(ext)
	}
}

// SetServerUpdateHandler registers the callback invoked when the platform
// signals a pending server-side binding/quota update.
func (m *Manager) SetServerUpdateHandler(fn func(*peer.HeartbeatExt)) {
	m.serverUpdateFn = fn
}

// SetHeartbeatObserver registers a sink for heartbeat observations (dashboard
// charts and diagnostics); nil disables it.
func (m *Manager) SetHeartbeatObserver(fn func(*peer.HeartbeatExt, bool, string)) {
	m.heartbeatObs = fn
}
