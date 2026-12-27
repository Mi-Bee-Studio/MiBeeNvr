// Package peer provides the MiBee P2P Go SDK for connecting to the signaling
// server, establishing P2P connections via pion/webrtc with ICE/DTLS
// DataChannels, and exchanging data between peers.
//
// Protocol version: 1.0.0 (wire-compatible with the server's internal/protocol v1).
package peer

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ProtocolVersion is the wire protocol version implemented by this SDK.
const ProtocolVersion = "1.0.0"

// SupportedVersions lists all wire protocol versions this SDK accepts.
var SupportedVersions = []string{"1.0.0"}

// MessageType is a string enum for signaling message types.
type MessageType string

// Signaling message type constants.
const (
	MessageTypeHello          MessageType = "hello"
	MessageTypeWelcome        MessageType = "welcome"
	MessageTypeError          MessageType = "error"
	MessageTypeConnectRequest MessageType = "connect_request"
	MessageTypeConnectAccept  MessageType = "connect_accept"
	MessageTypeConnectReject  MessageType = "connect_reject"
	MessageTypeSDPOffer       MessageType = "sdp_offer"
	MessageTypeSDPAnswer      MessageType = "sdp_answer"
	MessageTypeICECandidate   MessageType = "ice_candidate"
	MessageTypeSessionOpen    MessageType = "session_open"
	MessageTypeSessionClose   MessageType = "session_close"
	MessageTypePing           MessageType = "ping"
	MessageTypePong           MessageType = "pong"
	MessageTypeSignalResume   MessageType = "signal_resume"
	// MessageTypeIceRefresh (#132): mid-life TURN credential renewal —
	// client requests, server re-mints the scoped ICE list and echoes
	// back. Old servers warn-and-drop (additive).
	MessageTypeIceRefresh MessageType = "ice_refresh"
	// MessageTypeRelayTicketRequest (#143): the client asks for a fresh
	// relay session ticket before rebuilding its relay connection — the
	// welcome ticket admits only the original data+ctrl legs and expires
	// 15 minutes after the welcome. Old servers warn-and-drop and the dial
	// goes ahead without a ticket (the legacy path while the gate is off).
	MessageTypeRelayTicketRequest MessageType = "relay_ticket_request"
	// MessageTypeRelayTicket is the answer (RelayTicket empty = none granted).
	MessageTypeRelayTicket MessageType = "relay_ticket"

	// Server-side presence broadcasts: informational only; the SDK accepts
	// them so ParseAndValidate does not reject frames the server sends to
	// every scope member on join/leave.
	MessageTypePresenceOnline  MessageType = "presence_online"
	MessageTypePresenceOffline MessageType = "presence_offline"
	// MessageTypePeerGone: server-side conclusive death verdict (#63) —
	// the peer's resume window expired; harvest sessions immediately.
	MessageTypePeerGone MessageType = "peer_gone"
	// MessageTypeTelemetry: client→server quality report (research doc 07
	// §5.1) — the SDK reports the nominated ICE pair (attributed to a
	// Welcome ICEServer tag) and session byte totals. Old servers warn and
	// drop the frame; old clients never send it.
	MessageTypeTelemetry MessageType = "telemetry"
)

// Message is the common envelope for all signaling messages.
type Message struct {
	Version string          `json:"version"`
	Type    MessageType     `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// RejectCode is a closed enum of wire-level rejection codes.
type RejectCode string

// Rejection code constants.
const (
	RejectCodeUnauthorized RejectCode = "unauthorized"
	RejectCodeEntitlement  RejectCode = "entitlement"
	RejectCodeInternal     RejectCode = "internal"
	// RejectCodeDeviceBusy is sent by a device-side OnConnectRequest gate that
	// refused the inbound connection (e.g. concurrent-client cap reached).
	// The requester receives it verbatim via OnReject.
	RejectCodeDeviceBusy RejectCode = "device_busy"
)

// ── Signaling message payloads ──────────────────────────────────────────────

// CapRelayRepoint declares that this client honors relay_url/relay_pub_key
// overrides on connect_request/connect_accept (cross-node session steering).
// Without it the server treats the peer as capability-unknown and anchors
// cross-node sessions on its relay, giving up nearest-node weighting.
const CapRelayRepoint = "relay_repoint"

// ClientCapabilities returns the capability tokens this SDK advertises.
// The returned slice is a fresh copy: a caller appending to it must not
// change what later sessions announce.
func ClientCapabilities() []string {
	return []string{CapRelayRepoint}
}

// Hello is the first message a peer sends after connecting.
type Hello struct {
	ProductID string `json:"product_id"`
	PeerID    string `json:"peer_id"`
	Role      string `json:"role"`
	JWT       string `json:"jwt"`
	AccountID string `json:"account_id,omitempty"`
	// Signature is the base64 Ed25519 signature over "<sub>:<jti>" (claims
	// of the attached JWT), required when the server-side device record has
	// a registered public key. Empty otherwise.
	Signature string `json:"signature,omitempty"`
	// Caps are opt-in capability tokens . Absent = capability-unknown;
	// the server only applies capability-gated behavior to peers that carry
	// the token.
	Caps []string `json:"caps,omitempty"`
}

// Welcome is sent by the server after a successful hello handshake.
type Welcome struct {
	Capabilities map[string]any `json:"capabilities,omitempty"`
	SessionID    string         `json:"session_id"`
	PeerID       string         `json:"peer_id"`
	RelayURL     string         `json:"relay_url,omitempty"`
	RelayPubKey  string         `json:"relay_pub_key,omitempty"`
	// ProtocolVersion echoes the server protocol level.
	ProtocolVersion string `json:"protocol_version,omitempty"`
	// RelayTicket (#143): base64 session ticket minted by the signaling
	// server, bound to relay_pub_key. Decode with relay.TicketFromBase64
	// and install via relay.Client.SetTicket before Connect; absent when
	// the relay has no ticket secret (feature off). Its position here keeps
	// the string block contiguous for alignment (fieldalignment).
	RelayTicket  string      `json:"relay_ticket,omitempty"`
	ICEServers   []ICEServer `json:"ice_servers,omitempty"`
	MaxPeers     int         `json:"max_peers"`
	MaxDevices   int         `json:"max_devices"`
	ServerTime   int64       `json:"server_time"`
	RelayEnabled bool        `json:"relay_enabled"`
}

// ICEServer describes a STUN or TURN server for ICE connectivity.
type ICEServer struct {
	Username   string `json:"username,omitempty"`
	Credential string `json:"credential,omitempty"`
	// Tag identifies the provider this entry came from (research doc 07
	// §5.1): "self" for self-hosted entries, "extra" for the third-party
	// STUN supplement, or an external_ice provider name. Absent on servers
	// that predate tags; telemetry then reports provider "unknown".
	Tag  string   `json:"tag,omitempty"`
	URLs []string `json:"urls"`
}

// ICEServer tag values for server-minted entries.
const (
	ICEServerTagSelf  = "self"
	ICEServerTagExtra = "extra"
)

// ErrorMsg is a generic error notification from the server.
type ErrorMsg struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ConnectRequest is sent by a client to request a P2P session with a target.
type ConnectRequest struct {
	TargetPeerID string `json:"target_peer_id"`
	SessionID    string `json:"session_id"`
	ServiceName  string `json:"service_name,omitempty"`
	// Purpose declares the session's business purpose (#136, additive JSON
	// — old devices ignore it): "playback" puts the session under the
	// PlaybackTunnelOnly policy on both sides (the device threads it into
	// its own session object for symmetric enforcement). Empty = default.
	Purpose string `json:"purpose,omitempty"`
	// RelayURL/RelayPubKey: cross-node (federation) session relay override
	// injected by the servers — both peers must share ONE relay endpoint.
	RelayURL    string `json:"relay_url,omitempty"`
	RelayPubKey string `json:"relay_pub_key,omitempty"`
	// CallerRelayPubKey is the CALLER's relay identity public key (hex),
	// sent upfront so the device-side offerer can arm tunnel E2EE BEFORE
	// creating the DataChannel — on the direct path the SDP exchange (the
	// historical key carrier) arrives too late for that.
	// Distinct from federation's relay_pub_key above, which names the
	// shared relay SERVER key. Additive: old devices ignore it (direct
	// path stays plaintext exactly as before); armed only when BOTH sides
	// are new.
	CallerRelayPubKey string `json:"caller_relay_pub_key,omitempty"`
	// RelayTicket (#143 v2): base64 session ticket bound to RelayPubKey,
	// minted by the node that injected this relay override. A re-pointed
	// session without it reaches the new relay ticketless — harmless while
	// that relay runs with the gate off, a hard reject once it enforces
	// admission. Additive: old clients ignore the field.
	RelayTicket string `json:"relay_ticket,omitempty"`
	// CtrlChannel declares that THIS client understands the dual-channel
	// direct path (#88): a new device-side offerer that sees it may open
	// the p2p-ctrl channel (unordered, unreliable) alongside p2p-data.
	// Additive JSON: old peers never set it and never see a second channel.
	CtrlChannel bool `json:"ctrl_channel,omitempty"`
}

// ConnectAccept is sent by the target to accept a connection request.
type ConnectAccept struct {
	SessionID string `json:"session_id"`
	// RelayURL/RelayPubKey: federation session relay override (same
	// semantics as on ConnectRequest).
	RelayURL    string `json:"relay_url,omitempty"`
	RelayPubKey string `json:"relay_pub_key,omitempty"`
	// RelayTicket (#143 v2): same semantics as on ConnectRequest.
	RelayTicket string `json:"relay_ticket,omitempty"`
}

// ConnectReject is sent to reject a connection request.
type ConnectReject struct {
	Code      RejectCode `json:"code"`
	Message   string     `json:"message"`
	SessionID string     `json:"session_id"`
}

// SDPOffer carries an SDP offer between peers.
type SDPOffer struct {
	SessionID   string `json:"session_id"`
	SDP         string `json:"sdp"`
	RelayPubKey string `json:"relay_pub_key,omitempty"`
}

// SDPAnswer carries an SDP answer between peers.
type SDPAnswer struct {
	SessionID   string `json:"session_id"`
	SDP         string `json:"sdp"`
	RelayPubKey string `json:"relay_pub_key,omitempty"`
}

// ICECandidate carries a trickle ICE candidate between peers.
type ICECandidate struct {
	SessionID string `json:"session_id"`
	Candidate string `json:"candidate"`
}

// SessionOpen is sent to confirm the P2P session is established.
type SessionOpen struct {
	SessionID string `json:"session_id"`
	PeerID    string `json:"peer_id"`
}

// SessionClose indicates the session has ended.
type SessionClose struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason"`
}

// HeartbeatExt carries optional binding/quota state and the two-phase update
// handshake flags. All fields are omitempty so older peers ignore it safely.
type HeartbeatExt struct {
	Rev                 int    `json:"rev,omitempty"`
	UpdatePending       bool   `json:"update_pending,omitempty"`
	UpdateKind          string `json:"update_kind,omitempty"`
	UpdateAck           int    `json:"update_ack,omitempty"`
	ServerRev           int    `json:"server_rev,omitempty"`
	ServerUpdatePending bool   `json:"server_update_pending,omitempty"`
	BoundCount          int    `json:"bound_count,omitempty"`
	Quota               int    `json:"quota,omitempty"`
	QuotaRevision       int    `json:"quota_revision,omitempty"`
	BindingsDigest      string `json:"bindings_digest,omitempty"`
}

// Ping is an app-level keepalive message sent by the server.
type Ping struct {
	Timestamp int64         `json:"timestamp"`
	Ext       *HeartbeatExt `json:"ext,omitempty"`
}

// Pong is the app-level keepalive response sent by the client.
type Pong struct {
	Timestamp int64         `json:"timestamp"`
	Ext       *HeartbeatExt `json:"ext,omitempty"`
}

// SyncState carries resumption state for reconnection.
type SyncState struct {
	SessionID   string `json:"session_id"`
	LastSeenSeq uint64 `json:"last_seen_seq"`
	// Caps echoes the hello capability list : a resumed connection
	// never re-hellos, so the echo keeps the capability plane alive.
	Caps []string `json:"caps,omitempty"`
}

// TelemetryReport is the client→server quality report payload (research
// doc 07 §5.1). One struct serves both events, discriminated by Event:
//
//   - "ice_selected" — the nominated ICE pair changed (or the final state
//     at close); Provider is the Welcome ICEServer tag attributed to the
//     selected path.
//   - "session_stats" — session teardown summary: DataChannel byte totals
//     (the only byte visibility for paths that never touch the server's
//     own TURN/relay) and the session_close reason vocabulary.
type TelemetryReport struct {
	Event         string  `json:"event"`
	SessionID     string  `json:"session_id,omitempty"`
	LocalType     string  `json:"local_type,omitempty"`
	RemoteType    string  `json:"remote_type,omitempty"`
	RelayProtocol string  `json:"relay_protocol,omitempty"`
	Provider      string  `json:"provider,omitempty"`
	CloseReason   string  `json:"close_reason,omitempty"`
	RTTMS         float64 `json:"rtt_ms,omitempty"`
	AvailMbps     float64 `json:"avail_mbps,omitempty"`
	DurationSec   float64 `json:"duration_sec,omitempty"`
	BytesSent     uint64  `json:"bytes_sent,omitempty"`
	BytesRecv     uint64  `json:"bytes_recv,omitempty"`
}

// IceRefresh is the mid-life TURN credential renewal (#132): the client
// requests over its authenticated signal link; the server re-mints the
// scoped ICE list and echoes it back.
type IceRefresh struct {
	SessionID  string      `json:"session_id,omitempty"`
	ICEServers []ICEServer `json:"ice_servers,omitempty"` // server→client only
}

// RelayTicketRequest asks the server for a fresh relay session ticket (#143)
// for the relay the client is about to dial.
type RelayTicketRequest struct {
	RelayURL    string `json:"relay_url,omitempty"`
	RelayPubKey string `json:"relay_pub_key,omitempty"`
}

// RelayTicket is the server's answer: RelayTicket is the base64 ticket
// bound to RelayPubKey, empty when none was granted (feature off, or a
// relay that is not the one this connection was welcomed with). Decode
// with relay.TicketFromBase64 and install via relay.Client.SetTicket.
type RelayTicket struct {
	RelayURL    string `json:"relay_url,omitempty"`
	RelayPubKey string `json:"relay_pub_key,omitempty"`
	RelayTicket string `json:"relay_ticket,omitempty"`
}

// PeerGone is the server's conclusive-death verdict for a peer (#63): its
// resume window expired. Sessions riding that peer should be torn down
// immediately — a resume attempt against it cannot succeed.
//
//nolint:revive // name parity with the server protocol type (v1.md §2.16a)
type PeerGone struct {
	PeerID    string `json:"peer_id"`
	SessionID string `json:"session_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// ── Marshal / Parse helpers ─────────────────────────────────────────────────

// Marshal creates a JSON byte slice from a message type and payload.
func Marshal(msgType MessageType, payload any) ([]byte, error) {
	payloadRaw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload: %w", err)
	}
	msg := Message{
		Version: ProtocolVersion,
		Type:    msgType,
		Payload: payloadRaw,
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("marshal message: %w", err)
	}
	return data, nil
}

// ParseAndValidate parses a raw JSON message and validates version and type.
func ParseAndValidate(raw []byte) (*Message, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty message")
	}
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, fmt.Errorf("parse message: %w", err)
	}
	// Validate version
	versionOk := false
	for _, v := range SupportedVersions {
		if msg.Version == v {
			versionOk = true
			break
		}
	}
	if !versionOk {
		return nil, fmt.Errorf("unsupported protocol version: %s", msg.Version)
	}
	// Validate message type
	switch msg.Type {
	case MessageTypeHello, MessageTypeWelcome, MessageTypeError,
		MessageTypeConnectRequest, MessageTypeConnectAccept, MessageTypeConnectReject,
		MessageTypeSDPOffer, MessageTypeSDPAnswer, MessageTypeICECandidate,
		MessageTypeSessionOpen, MessageTypeSessionClose,
		MessageTypePing, MessageTypePong, MessageTypeSignalResume,
		MessageTypePresenceOnline, MessageTypePresenceOffline, MessageTypePeerGone,
		MessageTypeTelemetry, MessageTypeIceRefresh,
		MessageTypeRelayTicketRequest, MessageTypeRelayTicket:
		// valid
	default:
		return nil, fmt.Errorf("invalid message type: %s", msg.Type)
	}
	return &msg, nil
}

// UnmarshalPayload unmarshals the payload of a parsed Message into the target.
func UnmarshalPayload(msg *Message, target any) error {
	if msg.Payload == nil {
		return errors.New("missing payload")
	}
	if err := json.Unmarshal(msg.Payload, target); err != nil {
		return fmt.Errorf("unmarshal payload: %w", err)
	}
	return nil
}
