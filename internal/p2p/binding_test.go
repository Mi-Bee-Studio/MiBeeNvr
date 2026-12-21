package p2p

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildBindingQRParseVerify(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "device.key")
	priv, err := LoadDeviceKey(keyPath)
	require.NoError(t, err)
	deviceID := StableDeviceID("", priv)
	require.True(t, strings.HasPrefix(deviceID, "nvr-"))
	require.Equal(t, deviceID, StableDeviceID("", priv), "key-derived id must be stable")
	require.Equal(t, "nvr-custom-1", StableDeviceID("nvr-custom-1", priv))

	raw, exp, err := BuildBindingQR(priv, "mibeenvr", deviceID, "admin", time.Minute)
	require.NoError(t, err)
	require.Greater(t, exp, time.Now().Unix())
	require.True(t, strings.HasPrefix(raw, "mibee://bind?"))
	p, err := ParseBindingQRPayload(raw)
	require.NoError(t, err)
	require.Equal(t, "mibeenvr", p.ProductID)
	require.Equal(t, deviceID, p.DeviceID)
	require.Equal(t, "admin", p.NvrAccount)
	require.Equal(t, exp, p.ExpiresAt)
	require.True(t, p.Verify())

	// Any tampered field breaks the Ed25519 signature.
	tampered := strings.Replace(raw, "u=admin", "u=guest", 1)
	_, err = ParseBindingQRPayload(tampered)
	require.Error(t, err)

	raw2, _, err := BuildBindingQR(priv, "mibeenvr", deviceID, "admin", time.Minute)
	require.NoError(t, err)
	require.NotEqual(t, raw, raw2, "fresh nonce per QR")
}

func TestMintDeviceAccessToken(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	keyPath := filepath.Join(t.TempDir(), "device.key")
	require.NoError(t, os.WriteFile(keyPath, priv.Seed(), 0o600))

	var gotSig, gotChallenge, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/device/re-enroll/init":
			gotPath = r.URL.Path
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": "chal-1"})
		case "/device/re-enroll":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotSig = body["signature"]
			gotChallenge = body["challenge"]
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "dev-access-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tok, err := MintDeviceAccessToken(context.Background(), srv.URL, "mibeenvr", "nvr-x", keyPath)
	require.NoError(t, err)
	require.Equal(t, "dev-access-1", tok)
	require.Equal(t, "/device/re-enroll/init", gotPath)
	require.Equal(t, "chal-1", gotChallenge)
	msg := "mibee-re-enroll:v1:mibeenvr:nvr-x:chal-1"
	sigBytes, err := base64.StdEncoding.DecodeString(gotSig)
	require.NoError(t, err)
	require.True(t, ed25519.Verify(pub, []byte(msg), sigBytes))
}
