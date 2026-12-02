package peer

// Caps advertising: the server treats a peer with no caps as
// capability-unknown and anchors cross-node relay sessions on that side.
// These tests pin the wire contract so Go clients stop being invisible to
// the capability-gated assigner.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestHelloAdvertisesRelayRepoint(t *testing.T) {
	// The token is additive: a server that predates capability advertisement ignores the field.
	h := Hello{ProductID: "p", PeerID: "d", Role: "device", JWT: "j"}
	h.Caps = ClientCapabilities()
	raw, err := json.Marshal(h)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	caps, ok := decoded["caps"].([]any)
	require.True(t, ok, "hello must carry a caps array, got %s", raw)
	require.Len(t, caps, 1)
	require.Equal(t, "relay_repoint", caps[0])
}

func TestSyncStateEchoesRelayRepoint(t *testing.T) {
	s := SyncState{SessionID: "s", LastSeenSeq: 7}
	s.Caps = ClientCapabilities()
	raw, err := json.Marshal(s)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	caps, ok := decoded["caps"].([]any)
	require.True(t, ok, "resume must echo caps so the capability plane survives a resume")
	require.Len(t, caps, 1)
	require.Equal(t, "relay_repoint", caps[0])
}

func TestClientCapabilitiesIsStableSingleton(t *testing.T) {
	// A returned slice that callers can mutate would let one session's
	// accidental append silently change every later session's advertisement.
	a := ClientCapabilities()
	a[0] = "corrupted"
	require.Equal(t, []string{"relay_repoint"}, ClientCapabilities(),
		"callers must not be able to mutate the shared capability list")
}

// extractCapsPayload pulls the advertised caps out of a hello or
// signal_resume frame; ok=false for any other message type or a bad payload.
func extractCapsPayload(msg *Message) (caps []string, ok bool) {
	if msg.Type == MessageTypeHello {
		var h Hello
		if err := UnmarshalPayload(msg, &h); err != nil {
			return nil, false
		}
		return h.Caps, true
	}
	if msg.Type == MessageTypeSignalResume {
		var s SyncState
		if err := UnmarshalPayload(msg, &s); err != nil {
			return nil, false
		}
		return s.Caps, true
	}
	return nil, false
}

func TestSignalingClientSendsCapsOnConnectAndResume(t *testing.T) {
	upgrader := websocket.Upgrader{
		CheckOrigin: func(_ *http.Request) bool { return true },
	}
	var (
		mu         sync.Mutex
		helloCaps  [][]string
		resumeCaps []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		msg, err := ParseAndValidate(raw)
		if err != nil {
			return
		}
		caps, known := extractCapsPayload(msg)
		if !known {
			return
		}
		mu.Lock()
		if msg.Type == MessageTypeHello {
			helloCaps = append(helloCaps, caps)
		} else {
			resumeCaps = caps
		}
		mu.Unlock()

		welcomeData, merr := Marshal(MessageTypeWelcome, Welcome{
			SessionID:    "sess-caps-1",
			PeerID:       "dev-1",
			Capabilities: map[string]any{CapRelayRepoint: true},
		})
		if merr != nil {
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, welcomeData)
		// Keep socket open until client closes.
		for {
			if _, _, rerr := conn.ReadMessage(); rerr != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	cfg := SignalingConfig{
		ServerURL: wsURL,
		ProductID: "mibeenvr",
		PeerID:    "dev-1",
		Role:      "device",
		JWT:       "tok",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Initial connect() -> Hello.Caps & Welcome.Capabilities echo
	sc := newSignalingClient(cfg)
	welcome, err := sc.connect(ctx)
	require.NoError(t, err)
	require.Equal(t, "sess-caps-1", welcome.SessionID)
	require.Equal(t, true, welcome.Capabilities[CapRelayRepoint])
	go sc.recvLoop()
	sc.close()

	// 2. Reconnect helloReconnect() -> Hello.Caps
	scRe := newSignalingClient(cfg)
	reConn, reResp, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	require.NoError(t, err)
	if reResp != nil && reResp.Body != nil {
		_ = reResp.Body.Close()
	}
	require.True(t, scRe.helloReconnect(reConn))
	scRe.close()

	// 3. Resume tryResume() -> SyncState.Caps
	scRes := newSignalingClient(cfg)
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	require.NoError(t, err)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	scRes.lastSessionID = "sess-caps-1"
	scRes.lastSeq = 3
	require.True(t, scRes.tryResume(conn))
	scRes.close()

	mu.Lock()
	require.Len(t, helloCaps, 2)
	require.Equal(t, []string{CapRelayRepoint}, helloCaps[0])
	require.Equal(t, []string{CapRelayRepoint}, helloCaps[1])
	require.Equal(t, []string{CapRelayRepoint}, resumeCaps)
	mu.Unlock()
}
