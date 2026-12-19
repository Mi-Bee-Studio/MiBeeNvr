package camerasapi

// Handler tests for the QR login endpoints. A stub CloudProxy drives
// the status machine; persistence is exercised through the real config
// save path with a throwaway file.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

type stubQRProxy struct {
	startRegion string
	startErr    error
	poll        *QRLoginPoll
	pollErr     error
	startCalls  int
	pollCalls   int
}

func (p *stubQRProxy) SetCloudConfig(context.Context, string, string, string) error { return nil }
func (p *stubQRProxy) SignIn(context.Context, string, string, string) (*CloudAuthResult, *CloudVerificationRequired, error) {
	return nil, nil, nil
}

func (p *stubQRProxy) SubmitCaptcha(context.Context, string, string) (*CloudAuthResult, *CloudVerificationRequired, error) {
	return nil, nil, nil
}

func (p *stubQRProxy) SubmitVerify(context.Context, string, string) (*CloudAuthResult, *CloudVerificationRequired, error) {
	return nil, nil, nil
}
func (p *stubQRProxy) ListDevices(context.Context) ([]CloudDeviceInfo, error) { return nil, nil }
func (p *stubQRProxy) CheckVendor(context.Context, string) (string, error)    { return "cs2", nil }

func (p *stubQRProxy) StartQRLogin(_ context.Context, region string) (*QRLoginStart, error) {
	p.startCalls++
	p.startRegion = region
	if p.startErr != nil {
		return nil, p.startErr
	}
	return &QRLoginStart{SessionID: "sess-1", QR: "https://account.example/qr.png", ExpiresIn: 300}, nil
}

func (p *stubQRProxy) PollQRLogin(context.Context, string) (*QRLoginPoll, error) {
	p.pollCalls++
	if p.pollErr != nil {
		return nil, p.pollErr
	}
	return p.poll, nil
}

func qrTestServer(t *testing.T, proxy CloudAuthProxy) *httptest.Server {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := &config.Config{}
	cfg.ApplyDefaults()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := &server{deps: Deps{CloudProxy: proxy, Config: cfg, ConfigPath: cfgPath}}
		switch {
		case strings.HasSuffix(r.URL.Path, "/qr/start"):
			s.handleXiaomiQRStart(w, r)
		case strings.HasSuffix(r.URL.Path, "/qr/poll"):
			s.handleXiaomiQRPoll(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestXiaomiQRStartHandler(t *testing.T) {
	proxy := &stubQRProxy{}
	srv := qrTestServer(t, proxy)

	res, err := http.Post(srv.URL+"/api/xiaomi/qr/start", "application/json", strings.NewReader(`{"region":"de"}`))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)

	var out QRLoginStart
	require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
	require.Equal(t, "sess-1", out.SessionID)
	require.Equal(t, 300, out.ExpiresIn)
	require.Equal(t, "de", proxy.startRegion)

	// Empty body → default region.
	res2, err := http.Post(srv.URL+"/api/xiaomi/qr/start", "application/json", strings.NewReader(""))
	require.NoError(t, err)
	defer res2.Body.Close()
	require.Equal(t, http.StatusOK, res2.StatusCode)
	require.Equal(t, "", proxy.startRegion)

	// Malformed body → 400.
	res3, err := http.Post(srv.URL+"/api/xiaomi/qr/start", "application/json", strings.NewReader("{"))
	require.NoError(t, err)
	defer res3.Body.Close()
	require.Equal(t, http.StatusBadRequest, res3.StatusCode)
}

func TestXiaomiQRPollHandler(t *testing.T) {
	proxy := &stubQRProxy{poll: &QRLoginPoll{Status: QRStatusWaiting}}
	srv := qrTestServer(t, proxy)

	res, err := http.Get(srv.URL + "/api/xiaomi/qr/poll?session_id=sess-1")
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
	var out map[string]string
	require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
	require.Equal(t, QRStatusWaiting, out["status"])

	// Missing session_id → 400.
	res2, err := http.Get(srv.URL + "/api/xiaomi/qr/poll")
	require.NoError(t, err)
	defer res2.Body.Close()
	require.Equal(t, http.StatusBadRequest, res2.StatusCode)

	// scanned passes through unchanged so the frontend can label it.
	proxyS := &stubQRProxy{poll: &QRLoginPoll{Status: QRStatusScanned}}
	resS, err := http.Get(qrTestServer(t, proxyS).URL + "/api/xiaomi/qr/poll?session_id=sess-1")
	require.NoError(t, err)
	defer resS.Body.Close()
	var scanned map[string]string
	require.NoError(t, json.NewDecoder(resS.Body).Decode(&scanned))
	require.Equal(t, QRStatusScanned, scanned["status"])

	// Success persists the token via the real config save path.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := &config.Config{}
	cfg.ApplyDefaults()
	proxy2 := &stubQRProxy{poll: &QRLoginPoll{
		Status: QRStatusSuccess,
		Result: &CloudAuthResult{UserID: "777", PassToken: "tok", Region: "cn"},
	}}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := &server{deps: Deps{CloudProxy: proxy2, Config: cfg, ConfigPath: cfgPath}}
		s.handleXiaomiQRPoll(w, r)
	}))
	defer srv2.Close()

	res3, err := http.Get(srv2.URL + "/api/xiaomi/qr/poll?session_id=sess-1")
	require.NoError(t, err)
	defer res3.Body.Close()
	require.Equal(t, http.StatusOK, res3.StatusCode)
	var ok map[string]string
	require.NoError(t, json.NewDecoder(res3.Body).Decode(&ok))
	require.Equal(t, "ok", ok["status"])
	require.Equal(t, "777", ok["user_id"])
	require.Equal(t, "tok", cfg.Xiaomi.Token)
	require.Equal(t, "777", cfg.Xiaomi.UserID)

	// Upstream error → 502, never 401 (#1014).
	proxy3 := &stubQRProxy{pollErr: context.DeadlineExceeded}
	srv3 := qrTestServer(t, proxy3)
	res4, err := http.Get(srv3.URL + "/api/xiaomi/qr/poll?session_id=sess-1")
	require.NoError(t, err)
	defer res4.Body.Close()
	require.Equal(t, http.StatusBadGateway, res4.StatusCode)
}
