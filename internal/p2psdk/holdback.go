// External-relay candidate hold-back window (#171 P1-② "自建优先").
//
// Welcome order alone does not decide ICE: nomination is a race, and a
// far-away external TURN (CF: ~330ms RTT, 26-60% loss on CN networks,
// research doc 15 §2) can beat the 11ms self-hosted relay purely on who
// answers checks first — every such session burns paid external bandwidth
// and delivers a worse path. Both pion and webrtc-rs fix ICE servers at PC
// construction and offer no per-server local-preference knob, so the only
// portable lever is the candidate exchange the SDK itself owns:
//
//   - OUTBOUND: relay candidates that are not our self-hosted TURN are
//     buffered and NOT announced to the peer;
//   - INBOUND: relay candidates that are not our self-hosted TURN are
//     buffered and NOT added to the PC;
//   - the buffers release when the window expires (self-hosted was
//     unreachable — the external relay is the legitimate fallback, now
//     ~1s later), and are DROPPED if ICE connects inside the window
//     (self path won; exchanging external candidates afterwards could
//     re-nominate onto the paid path).
//
// Self-hosted relay candidates always pass: they are the cheap fallback we
// WANT racing. Classification is by resolved TURN-server IP, the same
// attribution primitive telemetry uses; a relay candidate that matches
// neither set is treated as external (fail toward holding — the window
// expiry still releases it). Matching by IP also covers the ANYCAST case
// where a per-transport allocation lands on an edge whose IP differs from
// the URL the provider returned (observed with CF: exact-URL attribution
// missed, so IP-set membership is deliberately "self = known pass,
// everything else holds").
//
// Wire compatibility: candidates are delayed/dropped, never modified — an
// old peer behaves exactly as before, just possibly on the self path. The
// window defaults to 1s, override or disable with
// MIBEE_EXTERNAL_RELAY_HOLDBACK_MS (0 = off).

package peer

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// externalRelayHoldbackWindow is the hold-back duration; 0 disables the
// whole mechanism (newRelayHoldback returns nil).
var externalRelayHoldbackWindow = func() time.Duration {
	if v := os.Getenv("MIBEE_EXTERNAL_RELAY_HOLDBACK_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Millisecond
		}
	}
	return time.Second
}()

// relayHoldback gates relay candidates during the window. Nil-safe: all
// methods are pass-through on a nil receiver.
type relayHoldback struct {
	deadline time.Time
	selfIPs  map[string]bool // resolved IPs of THIS welcome's self-hosted TURN
	outbuf   []string        // held outbound candidate lines
	inbuf    []string        // held inbound candidate lines
	mu       sync.Mutex
	dropped  bool // connected inside the window — external relays lost the race
	expired  bool // take() already ran
}

// newRelayHoldback classifies the welcome's TURN endpoints. Returns nil
// when the window is disabled or the welcome carries no external TURN
// provider (nothing to hold back; linktest/fleet sessions are unaffected).
func newRelayHoldback(welcome *Welcome, window time.Duration) *relayHoldback {
	if window <= 0 || welcome == nil {
		return nil
	}
	h := &relayHoldback{
		deadline: time.Now().Add(window),
		selfIPs:  make(map[string]bool),
	}
	hasExternal := false
	for _, srv := range welcome.ICEServers {
		for _, u := range srv.URLs {
			if !strings.HasPrefix(u, "turn:") && !strings.HasPrefix(u, "turns:") {
				continue // stun: endpoints never produce relay candidates
			}
			hp := hostPortOfICEURL(u)
			if hp == "" {
				continue
			}
			host := hp
			if i := strings.LastIndex(hp, ":"); i > 0 {
				host = hp[:i]
			}
			// The external-provider decision comes from the TAG alone —
			// never from resolution success (a synthetic/test host or a
			// transient DNS failure must not silently disable the gate).
			switch srv.Tag {
			case "", ICEServerTagSelf:
				// Untagged (old server) and self entries are the cheap path
				// that must never be held back; resolution failure only
				// degrades inbound self-classification.
				for _, ip := range resolveTurnHost(host) {
					h.selfIPs[ip.String()] = true
				}
			case ICEServerTagExtra:
				// #110 third-party STUN supplement: not a TURN provider.
			default:
				hasExternal = true
			}
		}
	}
	if !hasExternal {
		return nil
	}
	return h
}

// iceLineParts extracts (type, address) from a raw candidate line
// ("candidate:<foundation> <comp> <transport> <prio> <addr> <port> typ <type> ...").
func iceLineParts(line string) (typ, addr string, ok bool) {
	s := strings.TrimSpace(strings.TrimPrefix(line, "candidate:"))
	fields := strings.Fields(s)
	if len(fields) < 8 {
		return "", "", false
	}
	for i, f := range fields {
		if f == "typ" && i+1 < len(fields) {
			return fields[i+1], fields[4], true
		}
	}
	return "", "", false
}

// isSelfRelay reports whether a relay candidate's address belongs to this
// welcome's self-hosted TURN (the cheap path that always passes the gate).
func (h *relayHoldback) isSelfRelay(addr string) bool {
	if h == nil || len(h.selfIPs) == 0 {
		return false
	}
	return h.selfIPs[addr]
}

// relayCandidateView is the slice of pion's ICECandidate the outbound gate
// reads (a plain struct — pion exposes Typ/Address as fields, and tests
// need a stand-in since there is no public ICECandidate constructor).
//
//nolint:govet // fieldalignment: 三个字段全是指针（string），重排无收益
type relayCandidateView struct {
	Typ  webrtc.ICECandidateType
	Addr string
	Line string // the wire candidate line (ToJSON().Candidate)
}

// outboundGate decides what iceCandidateHandler does with a local candidate.
func (h *relayHoldback) outboundGate(cand relayCandidateView) (hold, drop bool) {
	if h == nil || cand.Typ != webrtc.ICECandidateTypeRelay {
		return false, false
	}
	if h.isSelfRelay(cand.Addr) {
		return false, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dropped {
		return true, true
	}
	if !time.Now().Before(h.deadline) {
		return false, false
	}
	h.outbuf = append(h.outbuf, cand.Line)
	return true, false
}

// inboundGate decides what handleRemoteICECandidate does with a peer
// candidate line. Self-hosted relay passes; anything else relay is held
// (its address may be the peer's own external relay — pairing it costs
// whichever side of the pair is external).
func (h *relayHoldback) inboundGate(line string) (hold, drop bool) {
	if h == nil {
		return false, false
	}
	typ, addr, ok := iceLineParts(line)
	if !ok || typ != "relay" {
		return false, false
	}
	if h.isSelfRelay(addr) {
		return false, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dropped {
		return true, true
	}
	if !time.Now().Before(h.deadline) {
		return false, false
	}
	h.inbuf = append(h.inbuf, line)
	return true, false
}

// markConnected records an in-window ICE connection: the self path won, so
// the held external candidates are dropped instead of flushed (re-nominating
// onto a paid relay after connecting would be a regression, not a fallback).
func (h *relayHoldback) markConnected() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.expired && time.Now().Before(h.deadline) {
		h.dropped = true
		h.outbuf, h.inbuf = nil, nil
	}
}

// take returns the buffered candidates once the window expired (exactly
// once; later callers get nothing).
func (h *relayHoldback) take() (out, in []string) {
	if h == nil {
		return nil, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.expired || h.dropped || time.Now().Before(h.deadline) {
		return nil, nil
	}
	h.expired = true
	out, in = h.outbuf, h.inbuf
	h.outbuf, h.inbuf = nil, nil
	return out, in
}

// flushHoldback releases the window's buffered candidates: outbound via the
// signaling client, inbound through the regular remote-candidate path
// (which re-runs the gate — post-expiry both pass through). Safe to call
// after close: the sends/adds fail harmlessly.
func (p *p2pSession) flushHoldback(signal *signalingClient) {
	hb := p.holdbackRef()
	if hb == nil {
		return
	}
	out, in := hb.take()
	for _, line := range out {
		_ = signal.sendRaw(MessageTypeICECandidate, ICECandidate{
			SessionID: p.sessionID, Candidate: line,
		})
	}
	// Inbound: route through the normal path so pre-PC buffering still
	// applies (the answerer may not have the remote description yet).
	for _, line := range in {
		_ = p.handleRemoteICECandidate(line)
	}
}
