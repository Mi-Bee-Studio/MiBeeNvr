package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func lockoutHandler(t *testing.T, maxFailures int) http.Handler {
	t.Helper()
	hash, err := HashPassword("secret")
	require.NoError(t, err)
	mw, _ := NewAuthMiddleware(staticProvider("user", hash), "", AuthRateLimitConfig{
		Enabled:       true,
		MaxFailures:   maxFailures,
		WindowMinutes: 1,
	})
	return mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
}

func badBasicRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
	return req
}

// Once the lockout is armed, even the CORRECT password is rejected — and the
// response must say so explicitly. The old empty-body 429 left clients (and
// the person behind them) guessing why auth "kept failing": the SPA showed a
// generic error, the user retried, the lockout rolled on for hours. The JSON
// body plus Retry-After is what the SPA's friendly error keys off.
func TestLockoutRespondsJSONWithRetryAfter(t *testing.T) {
	resetAuthFailures()
	t.Cleanup(resetAuthFailures)
	handler := lockoutHandler(t, 2)

	// Two failures arm nothing yet — each is a plain 401.
	for range 2 {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, badBasicRequest())
		require.Equal(t, http.StatusUnauthorized, w.Code)
	}

	// Third attempt — correct password this time — hits the lockout.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "secret"))
	handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusTooManyRequests, w.Code)

	ra, err := strconv.Atoi(w.Header().Get("Retry-After"))
	require.NoError(t, err)
	require.GreaterOrEqual(t, ra, 1)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, "RATE_LIMITED", body["code"])
	secs, ok := body["retry_after_seconds"].(float64)
	require.True(t, ok)
	require.GreaterOrEqual(t, int(secs), 1)
}

// Only credential surfaces (BasicAuth / login) arm the lockout. A session
// token minted under a PREVIOUS password hash fails verification on every
// background poll after a password rotation — those failures must never
// count, or rotating a password would lock the real user out of a system
// their own clients are still correctly polling.
func TestStaleSessionTokenDoesNotArmLockout(t *testing.T) {
	resetAuthFailures()
	t.Cleanup(resetAuthFailures)
	handler := lockoutHandler(t, 3)

	stale, _ := SignSessionToken("user", "stale-pre-rotation-hash", time.Now())
	for i := range 10 {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+stale)
		handler.ServeHTTP(w, req)
		require.Equal(t, http.StatusUnauthorized, w.Code, "stale token attempt %d", i)
	}

	// The lockout never armed: the correct credential still passes.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "secret"))
	handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
}
