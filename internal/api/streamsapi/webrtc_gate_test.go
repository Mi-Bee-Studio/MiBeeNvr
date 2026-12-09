package streamsapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/webrtc"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

// TestWHEPLiveEnabledGate pins the hot-toggle contract: the WHEP endpoint
// reads streaming.webrtc.enabled from the live config on every request, so
// flipping it in Settings takes effect without a restart. The manager itself
// is always constructed; only session creation is gated.
func TestWHEPLiveEnabledGate(t *testing.T) {
	db, _ := setupStreamsTestDB(t)
	mgr := webrtc.NewManager()
	defer mgr.StopAll()

	off, on := false, true
	cfg := &config.Config{}
	cfg.Streaming.WebRTC.Enabled = &off

	r := chi.NewRouter()
	Register(r, Deps{DB: db, WebRTC: mgr, Config: cfg})

	post := func() int {
		req := httptest.NewRequest(http.MethodPost, "/api/cameras/c1/stream/webrtc", strings.NewReader("v=0"))
		req.Header.Set("Content-Type", "application/sdp")
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr.Code
	}

	require.Equal(t, http.StatusServiceUnavailable, post(), "disabled in the live config")
	cfg.Streaming.WebRTC.Enabled = &on
	require.Equal(t, http.StatusNotFound, post(), "enabled live → reaches the camera lookup")
}
