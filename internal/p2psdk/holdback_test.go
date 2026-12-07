package peer

// #171 P1-② hold-back window regression tests: classification (self pass,
// non-self relay held), in-window buffering, expiry flush, connected-drop,
// and the raw candidate-line parser the inbound gate leans on.

import (
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func holdbackWelcome() *Welcome {
	return &Welcome{ICEServers: []ICEServer{
		{URLs: []string{"stun:203.0.113.9:13477"}, Tag: "self"},
		{URLs: []string{"turn:203.0.113.9:13478?transport=udp", "turns:203.0.113.9:5350?transport=tcp"}, Tag: "self"},
		{URLs: []string{"turn:cf.example:3478?transport=udp"}, Tag: "cf-turn"},
	}}
}

const (
	selfRelayLine = "candidate:842163049 1 udp 1677729535 203.0.113.9 50000 typ relay raddr 192.168.1.2 rport 50001 generation 0"
	extRelayLine  = "candidate:842163049 1 udp 1677729535 198.51.100.7 55555 typ relay raddr 10.0.0.1 rport 8998 generation 0"
	hostLine      = "candidate:842163049 1 udp 2130706431 192.168.1.2 40000 typ host generation 0"
)

func TestIceLineParts(t *testing.T) {
	typ, addr, ok := iceLineParts(extRelayLine)
	require.True(t, ok)
	assert.Equal(t, "relay", typ)
	assert.Equal(t, "198.51.100.7", addr)

	// With the "candidate:" prefix (some producers include it).
	typ, addr, ok = iceLineParts("candidate:" + hostLine)
	require.True(t, ok)
	assert.Equal(t, "host", typ)
	assert.Equal(t, "192.168.1.2", addr)

	_, _, ok = iceLineParts("not a candidate line")
	assert.False(t, ok)
}

func TestNewRelayHoldback_DisabledOrNoExternal(t *testing.T) {
	assert.Nil(t, newRelayHoldback(holdbackWelcome(), 0), "window 0 disables the mechanism")
	assert.Nil(t, newRelayHoldback(nil, time.Second), "nil welcome is inert")

	// Self-only welcome: nothing external to hold back → nil (fleet/linktest
	// sessions keep today's behavior exactly).
	selfOnly := &Welcome{ICEServers: []ICEServer{
		{URLs: []string{"turn:203.0.113.9:13478?transport=udp"}, Tag: "self"},
	}}
	assert.Nil(t, newRelayHoldback(selfOnly, time.Second))
}

func TestRelayHoldback_InboundGateAndExpiryFlush(t *testing.T) {
	h := newRelayHoldback(holdbackWelcome(), 80*time.Millisecond)
	require.NotNil(t, h)

	// Self relay passes immediately — it IS the cheap path we want racing.
	hold, drop := h.inboundGate(selfRelayLine)
	assert.False(t, hold, "self relay must pass")
	assert.False(t, drop)
	// Non-relay passes.
	hold, _ = h.inboundGate(hostLine)
	assert.False(t, hold, "host candidates are never held")

	// External relay held inside the window.
	hold, drop = h.inboundGate(extRelayLine)
	assert.True(t, hold, "non-self relay held during the window")
	assert.False(t, drop)

	// After expiry: gate passes and take() releases exactly once.
	time.Sleep(120 * time.Millisecond)
	hold, _ = h.inboundGate("candidate:9 1 udp 1 203.0.113.50 1 typ relay")
	assert.False(t, hold, "post-expiry gate passes")
	out, in := h.take()
	assert.Empty(t, out)
	require.Len(t, in, 1, "the buffered external relay is released")
	assert.Equal(t, extRelayLine, in[0])

	// Second take is empty (single flush contract).
	out, in = h.take()
	assert.Empty(t, out)
	assert.Empty(t, in)
}

func TestRelayHoldback_MarkConnectedDrops(t *testing.T) {
	h := newRelayHoldback(holdbackWelcome(), 5*time.Second)
	require.NotNil(t, h)

	hold, _ := h.inboundGate(extRelayLine)
	require.True(t, hold)
	hold, _ = h.outboundGate(candidateFromLine(t, extRelayLine))
	require.True(t, hold)

	// Self path connected inside the window: held candidates are dropped,
	// never flushed, and the gate drops (doesn't send) afterwards.
	h.markConnected()
	out, in := h.take()
	assert.Empty(t, out)
	assert.Empty(t, in)

	hold, drop := h.inboundGate(extRelayLine)
	assert.True(t, hold)
	assert.True(t, drop, "post-connect external relay is dropped, not buffered")
}

func TestRelayHoldback_OutboundGateSelfPasses(t *testing.T) {
	h := newRelayHoldback(holdbackWelcome(), 5*time.Second)
	require.NotNil(t, h)

	// Self TURN relay candidate (address = self IP) passes untouched.
	selfCand := candidateFromLine(t, selfRelayLine)
	hold, drop := h.outboundGate(selfCand)
	assert.False(t, hold)
	assert.False(t, drop)

	// External relay candidate (address = CF edge) is buffered.
	extCand := candidateFromLine(t, extRelayLine)
	hold, drop = h.outboundGate(extCand)
	assert.True(t, hold)
	assert.False(t, drop)
}

func candidateFromLine(t *testing.T, line string) relayCandidateView {
	t.Helper()
	typ, addr, ok := iceLineParts(line)
	require.True(t, ok, "fixture line must parse: %s", line)
	ct, err := webrtc.NewICECandidateType(typ)
	require.NoError(t, err)
	return relayCandidateView{Typ: ct, Addr: addr, Line: line}
}
