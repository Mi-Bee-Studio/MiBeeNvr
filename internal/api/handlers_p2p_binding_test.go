package api

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2p"
)

type bindingPlatformStub struct {
	mu                sync.Mutex
	accessToken       string
	bindings          []map[string]any
	quota             int
	unbindCalls       []string
	unbindStatus      int
	lastUnbindAuth    string
	deviceID          string
	productID         string
	url               string
	reEnrollInitCalls int
	reEnrollCalls     int
	reEnrollTTL       int
}

func newBindingPlatformStub(t *testing.T, wantPub ed25519.PublicKey) *bindingPlatformStub {
	t.Helper()
	stub := &bindingPlatformStub{
		accessToken: "dev-tok-1", quota: 4,
		bindings: []map[string]any{
			{"nvr_local_account": "admin", "app_account_id": "alice", "authorized_by": "nvr:admin"},
			{"nvr_local_account": "guest1", "app_account_id": "bob"},
		},
		unbindStatus: http.StatusOK,
		reEnrollTTL:  3600,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/device/re-enroll/init":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			stub.mu.Lock()
			stub.deviceID = body["device_id"]
			stub.productID = body["product_id"]
			stub.reEnrollInitCalls++
			challenge := "chal-1"
			_ = challenge
			stub.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": "chal-1"})
		case "/device/re-enroll":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			sig, err := base64.StdEncoding.DecodeString(body["signature"])
			require.NoError(t, err)
			msg := "mibee-re-enroll:v1:" + body["product_id"] + ":" + body["device_id"] + ":" + body["challenge"]
			require.True(t, ed25519.Verify(wantPub, []byte(msg), sig))
			stub.mu.Lock()
			stub.reEnrollCalls++
			tok := stub.accessToken
			ttl := stub.reEnrollTTL
			stub.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": tok, "expires_in": ttl})
		case "/api/device/bindings":
			require.Equal(t, "Bearer "+stub.accessToken, r.Header.Get("Authorization"))
			stub.mu.Lock()
			payload := map[string]any{
				"bindings": stub.bindings, "quota": stub.quota,
				"bound_count": len(stub.bindings),
			}
			stub.mu.Unlock()
			_ = json.NewEncoder(w).Encode(payload)
		case "/api/device/bindings/unbind":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			stub.mu.Lock()
			stub.unbindCalls = append(stub.unbindCalls, body["nvr_account"])
			stub.lastUnbindAuth = r.Header.Get("Authorization")
			status := stub.unbindStatus
			stub.mu.Unlock()
			if status == http.StatusNotFound {
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "binding_not_found"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"unbound": true, "nvr_account": body["nvr_account"],
				"remaining": 1, "device_removed": false,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	// stored on the stub via closure URL substitution (see helper below)
	stub.url = srv.URL
	return stub
}

// url is added via embedding-free field patch below.

func TestP2PBindingQRAndPlatformProjection(t *testing.T) {
	h, cfg, _ := setupP2PTestHandler(t)
	keyPath := filepath.Join(t.TempDir(), "p2p-binding.key")
	priv, err := p2p.LoadDeviceKey(keyPath)
	require.NoError(t, err)
	pub := priv.Public().(ed25519.PublicKey)
	stub := newBindingPlatformStub(t, pub)
	cfg.P2P = config.P2PConfig{
		ProductID: "mibeenvr", PeerID: "nvr-test-01",
		ServerURL:     "ws" + strings.TrimPrefix(stub.url, "http") + "/signal",
		DeviceKeyPath: keyPath,
	}
	r := h.Routes()

	rr := doRequest(t, r, "GET", "/api/p2p/binding", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var view p2pBindingView
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &view))
	require.Equal(t, "mibeenvr", view.ProductID)
	require.Equal(t, "nvr-test-01", view.DeviceID)
	require.Equal(t, "admin", view.NvrAccount)
	require.True(t, view.Enrolled)
	require.True(t, view.PlatformOK, view.PlatformError)
	require.Equal(t, 2, view.BoundCount)
	require.Equal(t, 4, view.Quota)
	require.Equal(t, 2, view.Remaining)
	require.Len(t, view.Bindings, 2)
	require.Equal(t, "guest1", view.Bindings[1].NvrLocalAccount)

	payload, err := p2p.ParseBindingQRPayload(view.QrPayload)
	require.NoError(t, err)
	require.Equal(t, "nvr-test-01", payload.DeviceID)
	require.Equal(t, "mibeenvr", payload.ProductID)
	require.Equal(t, "admin", payload.NvrAccount)
	require.Equal(t, []byte(pub), payload.Pubkey)

	// Refreshing yields a new QR payload (new nonce).
	rr2 := doRequest(t, r, "POST", "/api/p2p/binding/qr", nil, "", "")
	require.Equal(t, http.StatusOK, rr2.Code, rr2.Body.String())
	var view2 p2pBindingView
	require.NoError(t, json.Unmarshal(rr2.Body.Bytes(), &view2))
	require.NotEqual(t, view.QrPayload, view2.QrPayload)

	// Token cache: two consecutive binding reads must mint the device access
	// token only once (re-enroll is rate limited per device — polling must not
	// trigger it again).
	stub.mu.Lock()
	initCalls := stub.reEnrollInitCalls
	reEnrollCalls := stub.reEnrollCalls
	stub.mu.Unlock()
	require.Equal(t, 1, initCalls, "re-enroll init must be cached across polls")
	require.Equal(t, 1, reEnrollCalls)

	// A platform 401 invalidates the cache and retries once with a fresh token.
	stub.mu.Lock()
	stub.accessToken = "dev-tok-2"
	stub.mu.Unlock()
	h.invalidateBindingAccessToken()
	rr3 := doRequest(t, r, "GET", "/api/p2p/binding/status", nil, "", "")
	require.Equal(t, http.StatusOK, rr3.Code, rr3.Body.String())
	var view3 p2pBindingView
	require.NoError(t, json.Unmarshal(rr3.Body.Bytes(), &view3))
	require.True(t, view3.PlatformOK, view3.PlatformError)
	stub.mu.Lock()
	require.Equal(t, 2, stub.reEnrollCalls)
	stub.mu.Unlock()
}

func TestP2PBindingUnbindCallsPlatform(t *testing.T) {
	h, cfg, _ := setupP2PTestHandler(t)
	keyPath := filepath.Join(t.TempDir(), "p2p-binding.key")
	priv, err := p2p.LoadDeviceKey(keyPath)
	require.NoError(t, err)
	pub := priv.Public().(ed25519.PublicKey)
	stub := newBindingPlatformStub(t, pub)
	cfg.P2P = config.P2PConfig{
		ProductID: "mibeenvr", PeerID: "nvr-test-01",
		ServerURL:     "ws" + strings.TrimPrefix(stub.url, "http") + "/signal",
		DeviceKeyPath: keyPath,
	}
	r := h.Routes()

	rr := doPostJSON(t, r, "/api/p2p/binding/unbind", map[string]any{"nvr_account": "guest1"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, []string{"guest1"}, stub.unbindCalls)
	require.Equal(t, "Bearer dev-tok-1", stub.lastUnbindAuth)
	var out map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	require.Equal(t, true, out["unbound"])

	// Platform 404 maps to 404 (no silent success).
	stub.unbindStatus = http.StatusNotFound
	rr = doPostJSON(t, r, "/api/p2p/binding/unbind", map[string]any{"nvr_account": "ghost"})
	require.Equal(t, http.StatusNotFound, rr.Code)

	// Missing account -> 400.
	rr = doPostJSON(t, r, "/api/p2p/binding/unbind", map[string]any{})
	require.Equal(t, http.StatusBadRequest, rr.Code)
}
