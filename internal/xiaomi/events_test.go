// SPDX-License-Identifier: MIT

package xiaomi

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCloudRequestGetEncryptedRoundTrip(t *testing.T) {
	t.Helper()
	key := []byte("0123456789abcdef0123456789abcdef")
	const wantParams = `{"did":"d1","limit":5}`
	const wantResponse = `{"data":{"eventList":[{"id":1}]}}`

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "ENCRYPT-RC4", r.Header.Get("MIOT-ENCRYPT-ALGORITHM"))
		require.NotEmpty(t, r.URL.Query().Get("rc4_hash__"))
		require.NotEmpty(t, r.URL.Query().Get("signature"))
		nonce, err := base64.StdEncoding.DecodeString(r.URL.Query().Get("_nonce"))
		require.NoError(t, err)
		signed := genSignedNonce(key, nonce)
		dataEnc, err := base64.StdEncoding.DecodeString(r.URL.Query().Get("data"))
		require.NoError(t, err)
		plaintext, err := crypt(signed, dataEnc)
		require.NoError(t, err)
		require.Equal(t, wantParams, string(plaintext))
		resp, err := crypt(signed, []byte(wantResponse))
		require.NoError(t, err)
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(resp)))
	}))
	defer ts.Close()

	c := &Cloud{client: ts.Client(), ssecurity: key}
	got, err := c.RequestGet(ts.URL, "/common/app/get/eventlist", wantParams)
	require.NoError(t, err)
	require.Equal(t, wantResponse, string(got))
	_ = url.Values{}
}

func TestCloudRequestEventImageAES128CBC(t *testing.T) {
	t.Helper()
	key := []byte("0123456789abcdef0123456789abcdef")
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46}

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce, err := base64.StdEncoding.DecodeString(r.URL.Query().Get("_nonce"))
		require.NoError(t, err)
		signed := genSignedNonce(key, nonce)
		dataEnc, err := base64.StdEncoding.DecodeString(r.URL.Query().Get("data"))
		require.NoError(t, err)
		plaintext, err := crypt(signed, dataEnc)
		require.NoError(t, err)
		var params map[string]string
		require.NoError(t, json.Unmarshal(plaintext, &params))
		iv, err := base64.StdEncoding.DecodeString(params["segmentIv"])
		require.NoError(t, err)
		block, err := aes.NewCipher(key)
		require.NoError(t, err)
		pad := aes.BlockSize - len(jpeg)%aes.BlockSize
		plain := append(append([]byte(nil), jpeg...), bytes.Repeat([]byte{byte(pad)}, pad)...)
		out := make([]byte, len(plain))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, plain)
		_, _ = w.Write(out)
	}))
	defer ts.Close()

	c := &Cloud{client: ts.Client(), ssecurity: key, cookies: "serviceToken=svc"}
	got, err := c.RequestEventImage(ts.URL, "did", "file1", "sto1")
	require.NoError(t, err)
	require.Equal(t, jpeg, got)
	require.Equal(t, "svc", c.serviceToken())
}

func TestXiaomiEventBaseURLs(t *testing.T) {
	t.Helper()
	require.Equal(t, "https://business.smartcamera.api.io.mi.com", cameraEventBaseURL("cn"))
	require.Equal(t, "https://de.business.smartcamera.api.io.mi.com", cameraEventBaseURL("de"))
	require.Equal(t, "https://processor.smartcamera.api.io.mi.com", processorBaseURL(""))
	require.Equal(t, "https://de.processor.smartcamera.api.io.mi.com", processorBaseURL("de"))
}
