package middleware

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()
	// A document with no inline scripts must fall back to 'unsafe-inline' —
	// the policy can never brick the UI it protects. Using a synthetic
	// document (rather than nil, which reads whatever is embedded) keeps the
	// exact-match assertion below hermetic across checkouts with/without a
	// built SPA.
	doc := []byte("<!doctype html><html><head><title>x</title></head><body></body></html>")
	handler := SecurityHeaders("", doc)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	tests := []struct {
		header string
		want   string
	}{
		// X-Frame-Options is intentionally absent: replaced by CSP frame-ancestors
		// (which can express a cross-origin allow-list, unlike X-Frame-Options).
		{"X-Frame-Options", ""},
		{"X-XSS-Protection", "1; mode=block"},
		{"Referrer-Policy", "strict-origin-when-cross-origin"},
		{"Permissions-Policy", "camera=(), microphone=(), geolocation=()"},
		{"Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src blob: data: 'self' https://*.githubusercontent.com https://github.com; media-src blob: 'self'; connect-src 'self' ws: wss:; worker-src 'self' blob:; frame-ancestors 'self'"},
	}
	for _, tt := range tests {
		got := w.Header().Get(tt.header)
		if got != tt.want {
			t.Errorf("header %s = %q, want %q", tt.header, got, tt.want)
		}
	}
}

// TestSecurityHeadersCustomFrameAncestors verifies that a configured
// frame-ancestors allow-list (e.g. for embedding in the fnOS desktop, which
// serves the desktop page from a different origin than the NVR) is reflected
// verbatim in the CSP directive.
func TestSecurityHeadersCustomFrameAncestors(t *testing.T) {
	t.Parallel()
	allowed := "http://192.0.2.60 http://192.0.2.50"
	handler := SecurityHeaders(allowed, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	csp := w.Header().Get("Content-Security-Policy")
	wantFragment := "frame-ancestors " + allowed
	if !strings.Contains(csp, wantFragment) {
		t.Errorf("CSP missing %q\ngot CSP: %s", wantFragment, csp)
	}
	// X-Frame-Options must stay absent so it cannot tighten the policy below
	// the allow-list (it is the legacy, less-expressive header).
	if got := w.Header().Get("X-Frame-Options"); got != "" {
		t.Errorf("X-Frame-Options should be absent under custom frame-ancestors, got %q", got)
	}
}

func TestRateLimitBlocksAfterMaxFailures(t *testing.T) {
	resetAuthFailures()
	hash, _ := HashPassword("secret")
	mw, _ := NewAuthMiddleware(staticProvider("user", hash), "", AuthRateLimitConfig{Enabled: true, MaxFailures: 20, WindowMinutes: 1})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Send 20 failed requests
	for i := range 20 {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("request %d: expected 401, got %d", i+1, w.Code)
		}
		// Small delay to ensure proper timing
		time.Sleep(10 * time.Millisecond)
	}

	// Next failed request should be 429 (rate limiter checks BEFORE incrementing)
	// After 20 failures, the 21st request should be blocked
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 20 failures, got %d", w.Code)
	}
}

func TestRateLimitDoesNotBlockValidAuthAfterFailures(t *testing.T) {
	resetAuthFailures()
	hash, _ := HashPassword("secret")
	mw, _ := NewAuthMiddleware(staticProvider("user", hash), "", AuthRateLimitConfig{Enabled: true, MaxFailures: 20, WindowMinutes: 1})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Send some failed requests but don't hit the limit
	for range 15 {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
	}

	// Valid auth should still work
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "secret"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("valid auth should succeed, got %d", w.Code)
	}
}

func TestRateLimitResetsOnSuccess(t *testing.T) {
	resetAuthFailures()
	hash, _ := HashPassword("secret")
	mw, _ := NewAuthMiddleware(staticProvider("user", hash), "", AuthRateLimitConfig{Enabled: true, MaxFailures: 20, WindowMinutes: 1})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Send 15 failures (below limit)
	for range 15 {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		// Small delay to ensure proper timing
		time.Sleep(10 * time.Millisecond)
	}

	// Successful auth resets the counter
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "secret"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("valid auth failed: %d", w.Code)
	}

	// Should be able to try 20 more times
	for i := range 20 {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("after reset, request %d: expected 401, got %d", i+1, w.Code)
		}
	}

	// Now should be 429
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Basic "+basic("user", "wrong"))
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after reset + 20 failures, got %d", w.Code)
	}
}

func TestExtractIP(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"192.168.1.1:12345", "192.168.1.1"},
		{"[::1]:8080", "[::1]"},
		{"10.0.0.1", "10.0.0.1"}, // no port
	}
	for _, tt := range tests {
		got := extractIP(tt.input)
		if got != tt.want {
			t.Errorf("extractIP(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// TestSecurityHeadersHashInjectedBootstrap pins the #399 × #879 interplay:
// gateway deployments inject a window.__NVR_BASE__ bootstrap inline script
// into index.html at serve time. The CSP must be hashed from THAT document —
// a policy hashed from the raw document silently blocks the bootstrap, the
// SPA loses its URL prefix, and the whole gateway deployment (SSO included)
// stops working.
func TestSecurityHeadersHashInjectedBootstrap(t *testing.T) {
	t.Parallel()
	const bootstrap = `window.__NVR_BASE__="/app/mibee-nvr";`
	doc := []byte(`<!doctype html><html><head><title>MiBee NVR</title></head>` +
		`<body><script>` + bootstrap + `</script></body></html>`)
	sum := sha256.Sum256([]byte(bootstrap))
	wantHash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

	handler := SecurityHeaders("", doc)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, wantHash) {
		t.Errorf("CSP missing %s for the injected bootstrap script\ngot CSP: %s", wantHash, csp)
	}
	i := strings.Index(csp, "script-src")
	scriptSrc := csp[i:]
	if j := strings.Index(scriptSrc, ";"); j >= 0 {
		scriptSrc = scriptSrc[:j]
	}
	if strings.Contains(scriptSrc, "'unsafe-inline'") {
		t.Errorf("script-src should not fall back to 'unsafe-inline' when the document has inline scripts\ngot CSP: %s", csp)
	}
}

// TestScriptSrcHashesCRLFNormalized pins the browser-side normalization: the
// HTML input stream converts CRLF (and lone CR) to LF before the parser sees
// script text, and browsers hash that normalized content. A Windows-built SPA
// (CRLF line endings) must therefore hash identically to its LF twin —
// hashing the raw bytes made the policy self-consistent but blocked every
// inline script in real browsers.
func TestScriptSrcHashesCRLFNormalized(t *testing.T) {
	t.Parallel()
	const script = "console.log('x');"
	lf := []byte("<!doctype html><script>\n" + script + "\n</script>")
	crlf := []byte("<!doctype html><script>\r\n" + script + "\r\n</script>")

	lfHash := scriptSrcHashesFor(lf)
	crlfHash := scriptSrcHashesFor(crlf)
	if lfHash != crlfHash {
		t.Errorf("CRLF document hashed differently than its LF twin:\nLF:   %s\nCRLF: %s", lfHash, crlfHash)
	}

	sum := sha256.Sum256([]byte("\n" + script + "\n"))
	want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if !strings.Contains(lfHash, want) {
		t.Errorf("hash should cover the exact script text with LF endings, want %s in %s", want, lfHash)
	}
}
