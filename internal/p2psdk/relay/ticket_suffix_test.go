package relay

// #143 client-side ticket suffix encoding tests.

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAppendAuthSuffix_NoTicket: without a ticket the payload is untouched —
// the exact legacy 109/110-byte frame.
func TestAppendAuthSuffix_NoTicket(t *testing.T) {
	base := []byte{1, 2, 3}
	out := appendAuthSuffix(base, 0x00, nil)
	assert.True(t, bytes.Equal(out, base), "legacy frame must stay byte-identical")
}

// TestAppendAuthSuffix_WithTicket: [conn_type][2B BE len][ticket] appended.
func TestAppendAuthSuffix_WithTicket(t *testing.T) {
	base := []byte{1, 2, 3}
	ticket := []byte{0xA0, 0xA1, 0xA2, 0xA3}
	out := appendAuthSuffix(base, 0x01, ticket)
	require.Len(t, out, len(base)+1+2+len(ticket))
	assert.Equal(t, byte(0x01), out[len(base)])
	assert.Equal(t, byte(0x00), out[len(base)+1], "len BE high byte")
	assert.Equal(t, byte(0x04), out[len(base)+2], "len BE low byte")
	assert.True(t, bytes.Equal(out[len(base)+3:], ticket))
}

// TestTicketFromBase64: round trip plus the empty-means-nil contract for
// servers without the feature.
func TestTicketFromBase64(t *testing.T) {
	raw := []byte{1, 2, 3, 4, 5}
	enc := "AQIDBAU="
	got, err := TicketFromBase64(enc)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(got, raw))

	got, err = TicketFromBase64("")
	require.NoError(t, err)
	assert.Nil(t, got)

	_, err = TicketFromBase64("!!!not-base64!!!")
	assert.Error(t, err)
}

// legacyAuthPayload builds a payload with the exact 104-byte legacy prefix
// (KeyLen+24+48) the server parses before reading conn_type / ticket.
func legacyAuthPayload() []byte {
	p := make([]byte, 32+24+48)
	for i := range p {
		p[i] = byte(i % 251)
	}
	return p
}

// serverParseAuth mirrors internal/relay's parseAuthTicketSuffix + conn_type
// read (server.go): conn_type at offset 104 when present, then [2B BE
// len][ticket]. Kept byte-for-byte in sync — this test pins the wire shape
// the server expects.
func serverParseAuth(payload []byte) (isCtrl bool, ticket []byte) {
	off := 32 + 24 + 48
	if len(payload) >= off+1 && payload[off] == 0x01 {
		isCtrl = true
	}
	if len(payload) < off+3 {
		return isCtrl, nil
	}
	ticketLen := int(payload[off+1])<<8 | int(payload[off+2])
	if ticketLen == 0 || len(payload) < off+3+ticketLen {
		return isCtrl, nil
	}
	return isCtrl, payload[off+3 : off+3+ticketLen]
}

// appendAuthPayloadCtrl reproduces ctrlHandshake's payload assembly
// (ctrlconn.go): unconditional conn_type byte + ticket-only suffix.
func appendAuthPayloadCtrl(legacy []byte, ticket []byte) []byte {
	payload := append([]byte(nil), legacy...)
	payload = append(payload, 0x01)
	return appendTicketSuffix(payload, ticket)
}

// TestCtrlLegWithTicket_ServerShape (#143 report 2026-12-03): the ctrl leg
// writes conn_type=0x01 itself, so the ticket must append ONLY
// [2B len][ticket] — the old appendAuthSuffix call wrote a second conn_type
// byte and the server read the duplicate as the length's high byte
// ("auth ticket truncated").
func TestCtrlLegWithTicket_ServerShape(t *testing.T) {
	ticket := bytes.Repeat([]byte{0x5A}, 24)
	payload := appendAuthPayloadCtrl(legacyAuthPayload(), ticket)

	isCtrl, got := serverParseAuth(payload)
	assert.True(t, isCtrl, "conn_type byte must mark the leg as ctrl")
	require.Len(t, got, len(ticket))
	assert.True(t, bytes.Equal(got, ticket))

	// Exactly ONE conn_type byte: total = legacy + 1 + 2 + len(ticket).
	require.Len(t, payload, 104+1+2+len(ticket))
}

// TestCtrlLegNoTicket_BareConnType: without a ticket the ctrl auth is the
// bare legacy frame + conn_type byte — unambiguous to the server and never
// mistaken for a ticket prefix.
func TestCtrlLegNoTicket_BareConnType(t *testing.T) {
	payload := appendAuthPayloadCtrl(legacyAuthPayload(), nil)

	require.Len(t, payload, 104+1)
	isCtrl, got := serverParseAuth(payload)
	assert.True(t, isCtrl)
	assert.Nil(t, got)
}

// TestDataLegWithTicket_ServerShape: the data leg keeps using
// appendAuthSuffix (conn_type included) — pinned here so a future refactor
// cannot silently diverge the two encodings.
func TestDataLegWithTicket_ServerShape(t *testing.T) {
	ticket := bytes.Repeat([]byte{0xC3}, 16)
	payload := appendAuthSuffix(legacyAuthPayload(), 0x00, ticket)

	isCtrl, got := serverParseAuth(payload)
	assert.False(t, isCtrl)
	require.Len(t, got, len(ticket))
	assert.True(t, bytes.Equal(got, ticket))
	require.Len(t, payload, 104+1+2+len(ticket))
}

// TestCtrlLegHandshakeWithTicket: end-to-end over the wire — a client with
// a ticket installed connects and its ctrl leg (#88②) authenticates against
// a server that parses the ticket suffix strictly (mock mirrors
// internal/relay). Fails on the 2026-12-03 bug: the duplicated conn_type
// byte made the mock (like the real server) read a bogus ticket length and
// reject the ctrl auth, so the link never established.
func TestCtrlLegHandshakeWithTicket(t *testing.T) {
	mock := newMockRelayServer(t)
	mock.caps = 0x04 // FrameCapDualConn (#88②)
	pubKeyHex := hex.EncodeToString(mock.pubKey[:])

	ticket := bytes.Repeat([]byte{0x77}, 32)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	a := NewClient()
	a.SetTicket(ticket)
	require.NoError(t, a.Connect(ctx, mock.url, pubKeyHex))
	defer func() { _ = a.Close() }()

	// Both legs authenticate; the ctrl leg only establishes if its
	// ticket-bearing frame parses cleanly.
	require.Eventually(t, func() bool {
		mock.ctrlMu.Lock()
		defer mock.ctrlMu.Unlock()
		return mock.ctrlConns[a.PubKey()] != nil
	}, 5*time.Second, 20*time.Millisecond, "ctrl link must establish with a ticket")

	// Both legs carried the SAME ticket, parsed exactly.
	mock.mu.Lock()
	dataTicket := mock.tickets[a.PubKey()]
	mock.mu.Unlock()
	mock.ctrlMu.Lock()
	ctrlTicket := mock.ctrlTickets[a.PubKey()]
	mock.ctrlMu.Unlock()
	require.Len(t, dataTicket, len(ticket))
	require.Len(t, ctrlTicket, len(ticket))
	assert.True(t, bytes.Equal(dataTicket, ticket))
	assert.True(t, bytes.Equal(ctrlTicket, ticket))
}
