package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/authctx"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/viewer"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"

	"golang.org/x/crypto/bcrypt"
)

var logger = slogx.Component("auth")

// IsLocalIP reports whether addr is a loopback address of this machine
// (127.0.0.1 or ::1). addr may be a bare IP ("127.0.0.1"), an IPv6 address
// with brackets ("[::1]"), or an IP with a port suffix ("127.0.0.1:9090",
// "[::1]:9090").
//
// Deliberately limited to LOOPBACK only. When a request arrives through a
// reverse proxy, a load balancer, or a Docker published port, RemoteAddr
// observes the proxy's connection source IP — commonly 127.0.0.1 or a
// docker-proxy address — so trusting the machine's NIC addresses (or RemoteAddr
// in general) would let any remote client masquerade as "local" and bypass
// authentication. A loopback RemoteAddr combined with the ABSENCE of any
// forwarding headers (see HasProxyHeaders) is the only signal safe enough to
// act on, and even then the middleware only applies the bypass when explicitly
// enabled (AuthProvider.LocalBypass).
func IsLocalIP(addr string) bool {
	host := strings.TrimSpace(addr)
	if host == "" {
		return false
	}
	// Strip an IPv6 bracket pair ("[::1]" from "[::1]:9090").
	if strings.HasPrefix(host, "[") {
		if idx := strings.Index(host, "]"); idx != -1 {
			host = host[1:idx]
		}
	}
	// Strip a trailing ":port" for plain IPv4 ("127.0.0.1:9090"). Bare IPv6
	// with a port but without brackets ("::1:9090") is invalid and fails to
	// parse — callers must bracket it ("[::1]:9090").
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HasProxyHeaders reports whether the request carries evidence of an upstream
// proxy or gateway: X-Forwarded-For, X-Real-IP, or the RFC 7239 Forwarded
// header. When any of these is present, r.RemoteAddr observes the PROXY's
// address rather than the client's, so a loopback RemoteAddr is no longer proof
// of a local browser and the local-auth bypass must not apply.
func HasProxyHeaders(r *http.Request) bool {
	if r == nil {
		return false
	}
	return r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("X-Real-IP") != "" ||
		r.Header.Get("Forwarded") != ""
}

// IsBypassEligible reports whether a request qualifies for the local-access
// bypass. All three conditions must hold:
//
//  1. no proxy/gateway headers (HasProxyHeaders) — blocks reverse proxies,
//     which terminate TLS and forward to loopback with RemoteAddr=127.0.0.1;
//  2. RemoteAddr is an actual loopback connection (IsLocalIP) — the request
//     truly came from a program on this machine;
//  3. the request's Host header names a loopback address (localhost / 127.0.0.1 /
//     ::1) after stripping the port. This blocks two threats that RemoteAddr
//     alone cannot: a malicious web page open in the host's browser (it can
//     reach http://localhost:9090 — especially WebSocket — from any origin;
//     the Host will be its own page's host, not localhost), and DNS rebinding
//     (the browser resolves an attacker domain to 127.0.0.1, keeping Host =
//     attacker.com while RemoteAddr becomes loopback).
//
// The operator additionally opts in via AuthProvider.LocalBypass; this function
// only judges the request's transport/origin characteristics. Kept as one shared
// helper so the middleware and `handleHealth`'s local_access field cannot drift
// apart.
func IsBypassEligible(r *http.Request) bool {
	if r == nil || HasProxyHeaders(r) || !IsLocalIP(r.RemoteAddr) {
		return false
	}
	// A browser request originating from another page (a malicious site the
	// desktop user visited) carries Sec-Fetch-Site: cross-site even when it
	// targets localhost — reject those. Non-browser clients send no
	// Sec-Fetch-Site header and keep the loopback path.
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" &&
		sfs != "none" && sfs != "same-origin" && sfs != "same-site" {
		return false
	}
	host := strings.TrimSpace(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	// Accept the explicit loopback literals AND the "localhost" hostname
	// (browsers opening http://localhost:9090 send Host: localhost:9090).
	// Hostnames are otherwise NOT resolved, so a rebinding / external name
	// never passes.
	return strings.EqualFold(strings.Trim(host, "[]"), "localhost") || IsLocalIP(host)
}

const (
	authCacheTTL = 5 * time.Minute
	// authCacheCleanupInterval is how often authCacheCleanupLoop sweeps expired
	// authCache entries. Set to authCacheTTL so eviction stays ahead of churn;
	// the loop mirrors RateLimiter.cleanupLoop's 2×Window cadence in spirit.
	authCacheCleanupInterval = authCacheTTL
)

type rateLimitEntry struct {
	count       int
	windowStart time.Time
}

var authFailures sync.Map

// AuthRateLimitConfig controls auth failure rate limiting.
type AuthRateLimitConfig struct {
	Enabled       bool
	MaxFailures   int
	WindowMinutes int
}

// AuthProvider returns the current username and effective password hash.
// Used by the auth middleware to dynamically read credentials (e.g. after setup).
//
// LocalBypass, when non-nil and returning true, allows requests originating
// from the NVR host machine's own loopback (and carrying NO proxy/gateway
// headers) to skip credential checks — the "browser on the host machine"
// convenience. It defaults to OFF (nil = disabled) so reverse-proxy and Docker
// published-port deployments can never be tricked into treating a proxied
// connection as local. See NewAuthMiddleware for the full bypass conditions.
// AuthUser is one configured account as the middleware sees it.
type AuthUser struct {
	Username string
	Hash     string
	Role     string
	Cameras  []string
	Groups   []string
}

type AuthProvider struct {
	GetUsername func() string
	GetHash     func() string
	// LocalBypass reports whether the local-access bypass is enabled. Called on
	// every local-looking request; nil means disabled.
	LocalBypass func() bool
	// VerifyViewer validates a viewer session token (mbviewer_…) minted by the
	// share flow (user-tenant-model §7). nil = viewer auth disabled. Viewers
	// get a read-only, camera-scoped surface enforced right here.
	VerifyViewer func(token string) (*viewer.Session, bool)
	// GetUsers supplies multi-user accounts (#1223). nil = legacy single
	// account (GetUsername/GetHash, role admin).
	GetUsers func() []AuthUser
}

// stampIdentity records the authenticated principal for RBAC (request context)
// and for the audit middleware (shared holder filled during the request).
func stampIdentity(r *http.Request, username, role string) *http.Request {
	return stampIdentityScoped(r, username, role, nil, nil)
}

func stampIdentityScoped(r *http.Request, username, role string, cameras, groups []string) *http.Request {
	if h := authctx.HolderFrom(r.Context()); h != nil {
		h.Username, h.Role = username, role
	}
	return r.WithContext(WithIdentityScoped(r.Context(), username, role, cameras, groups))
}

// users returns the configured accounts, falling back to the legacy pair.
func (p AuthProvider) users() []AuthUser {
	if p.GetUsers != nil {
		// Skip unusable entries (no username or no hash): a plaintext-only
		// legacy config synthesises such a placeholder, and the legacy pair
		// below — already fed the auto-hashed value — is the right fallback.
		var out []AuthUser
		for _, u := range p.GetUsers() {
			if u.Username == "" || u.Hash == "" {
				continue
			}
			if u.Role == "" {
				u.Role = "admin"
			}
			out = append(out, u)
		}
		if len(out) > 0 {
			return out
		}
	}
	if p.GetUsername != nil && p.GetHash != nil {
		name, hash := p.GetUsername(), p.GetHash()
		if name != "" && hash != "" {
			return []AuthUser{{Username: name, Hash: hash, Role: "admin"}}
		}
	}
	return nil
}

// lookup resolves one account by exact username.
func (p AuthProvider) lookup(username string) (AuthUser, bool) {
	for _, u := range p.users() {
		if u.Username == username {
			return u, true
		}
	}
	return AuthUser{}, false
}

// NewAuthMiddleware returns a middleware that protects endpoints with HTTP Basic auth.
// If passwordHash is empty but plaintextPassword is non-empty, it is auto-hashed via bcrypt.
// Returns the middleware and the effective hash used (for config persistence).
// If both are empty, all requests return 503 Service Unavailable with setup guidance.
// The provider is called on every request so changes (e.g. setup) take effect immediately.
// rateLimit controls auth failure rate limiting; when .Enabled is false, no limiting is applied.
func NewAuthMiddleware(provider AuthProvider, plaintextPassword string, rateLimit AuthRateLimitConfig) (func(http.Handler) http.Handler, string) {
	// Multi-user providers may leave the legacy accessors nil.
	if provider.GetUsername == nil {
		provider.GetUsername = func() string { return "" }
	}
	if provider.GetHash == nil {
		provider.GetHash = func() string { return "" }
	}
	initialHash := provider.GetHash()
	effectiveHash := initialHash
	if strings.TrimSpace(initialHash) == "" && strings.TrimSpace(plaintextPassword) != "" {
		hash, err := HashPassword(plaintextPassword)
		if err != nil {
			logger.Error("failed to hash plaintext password", "error", err)
		} else {
			logger.Info("auto-hashed plaintext password from config")
			effectiveHash = hash
		}
	}

	// Plaintext-only legacy configs: feed the auto-hashed value back into the
	// provider so per-user lookup (and therefore RBAC identity) works.
	if strings.TrimSpace(initialHash) == "" && strings.TrimSpace(effectiveHash) != "" {
		provider.GetHash = func() string { return effectiveHash }
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// If already authenticated via API Key middleware, skip BasicAuth.
			if IsAPIKeyAuthenticated(r.Context()) {
				// API keys (Vision, Home Assistant) predate roles and stay
				// admin-equivalent, but they must still be identified: without
				// this the audit trail records their writes as "anonymous".
				name := APIKeyNameFromContext(r.Context())
				next.ServeHTTP(w, stampIdentity(r, "api-key:"+name, "admin"))
				return
			}

			// --- Viewer session (mbviewer_…): share-flow read-only access ---
			// Bearer header or ?token= (stream URLs cannot carry headers).
			// Enforced surface: GET/HEAD only + path allowlist + camera scope.
			if provider.VerifyViewer != nil {
				if tok := viewerTokenOf(r); tok != "" {
					if sess, ok := provider.VerifyViewer(tok); ok {
						if !viewerRequestAllowed(r, sess) {
							recordAuthAttempt("failure")
							w.WriteHeader(http.StatusForbidden)
							return
						}
						recordAuthAttempt("success")
						// RBAC (#1223) needs a role on the context; surface and
						// camera scope are already enforced above, so stamping
						// the viewer role only unlocks the read matrix — it
						// cannot widen what this session may touch. Without the
						// stamp every shared-view request failed with 403.
						vr := r.WithContext(WithViewer(r.Context(), sess))
						next.ServeHTTP(w, stampIdentityScoped(vr, "share:"+sess.AccountID, "viewer", sess.Cameras, nil))
						return
					}
				}
			}

			// fnOS unified gateway (issue #394): a request that arrived via the
			// gateway Unix-socket listener with a verified admin identity skips
			// BasicAuth — the NAS already validated the login session. The
			// identity context is only ever set by GatewayAuthMiddleware on the
			// socket listener, never on TCP, so a browser sending forged
			// X-Trim-* headers to :9090 gets no bypass. Non-admin NAS users
			// fall through to the normal auth path (rejected by default).
			if gi := GatewayIdentityFromContext(r.Context()); gi != nil && gi.Admin {
				recordAuthAttempt("success")
				// The identity must be stamped: RBAC reads the role from the
				// request context, and an unstamped request carries no role,
				// so every gateway-authenticated request was rejected with 403
				// (#1335). Same contract as the API-key branch above.
				next.ServeHTTP(w, stampIdentity(r, "gateway:"+gi.Username, "admin"))
				return
			}

			ip := extractIP(r.RemoteAddr)

			// Auth failure rate limiting (optional — enabled via config).
			if rateLimit.Enabled {
				maxFailures := rateLimit.MaxFailures
				windowMin := rateLimit.WindowMinutes
				if maxFailures <= 0 {
					maxFailures = 20
				}
				if windowMin <= 0 {
					windowMin = 1
				}
				if v, ok := authFailures.Load(ip); ok {
					entry := v.(rateLimitEntry)
					if time.Since(entry.windowStart) > time.Duration(windowMin)*time.Minute {
						authFailures.Delete(ip)
					} else if entry.count >= maxFailures {
						logger.Info("rate limited request", "ip", ip, "failures", entry.count)
						recordAuthRateLimited()
						// The lockout used to return an empty body, which left
						// clients (and the person behind them) guessing why
						// even the CORRECT password was rejected — the exact
						// "always auth-failing for hours" upgrade confusion.
						// Tell them explicitly and for how long.
						retryAfter := windowMin*60 - int(time.Since(entry.windowStart).Seconds())
						if retryAfter < 1 {
							retryAfter = 1
						}
						w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusTooManyRequests)
						_ = json.NewEncoder(w).Encode(map[string]any{
							"error":               "too many failed attempts; try again later (correct credentials are also rejected until the lockout expires)",
							"code":                "RATE_LIMITED",
							"retry_after_seconds": retryAfter,
						})
						return
					}
				}
			}

			// Dynamic hash: prefer provider's current value (supports setup),
			// fall back to auto-hashed value from initialization.
			currentHash := provider.GetHash()
			if strings.TrimSpace(currentHash) == "" {
				currentHash = effectiveHash
			}

			if strings.TrimSpace(currentHash) == "" && len(provider.users()) == 0 {
				// No password configured — reject all requests with setup
				// guidance, even local ones: the first-time setup wizard must
				// be shown until a password actually exists.
				recordAuthAttempt("no_password")
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("WWW-Authenticate", `Basic realm="MiBee NVR"`)
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte(`{"error":"setup required","code":"SETUP_REQUIRED"}`))
				return
			}

			// Local-machine access bypass (placed AFTER the setup check so a
			// password-less install still forces the setup wizard). It applies
			// only when:
			//   1. IsBypassEligible — loopback RemoteAddr + loopback Host header
			//      + no proxy/gateway headers. The Host check blocks malicious web
			//      pages open in the host's browser (they can reach
			//      http://localhost:9090, especially WebSocket, from any origin)
			//      and DNS-rebinding attacks whose Host stays attacker-controlled
			//      while RemoteAddr resolves to loopback;
			//   2. the operator explicitly enabled it via AuthProvider
			//      (LocalBypass). Default OFF — reverse-proxy and Docker
			//      published-port deployments must never auto-bypass.
			if IsBypassEligible(r) &&
				provider.LocalBypass != nil && provider.LocalBypass() {
				recordAuthAttempt("success")
				if rateLimit.Enabled {
					authFailures.Delete(ip)
				}
				next.ServeHTTP(w, stampIdentity(r, provider.GetUsername(), "admin"))
				return
			}

			// --- Signed session token (mbs_...) ---
			// Tried BEFORE BasicAuth so already-logged-in browsers (which send a
			// Bearer token) skip the bcrypt path entirely. The token is validated
			// purely by recomputing the HMAC against the current bcrypt hash, so a
			// password change naturally invalidates old tokens.
			if tok := bearerSessionToken(r); tok != "" {
				sub, subOK := SessionTokenSubject(tok)
				account, found := AuthUser{}, false
				if subOK {
					account, found = provider.lookup(sub)
				}
				if !found {
					recordAuthAttempt("failure")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				claims, err := VerifySessionToken(tok, account.Hash, time.Now())
				if err != nil || claims.Sub != account.Username {
					recordAuthAttempt("failure")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				// Sliding renewal: if little lifetime remains, mint a fresh token
				// and hand it back in the response header. The frontend swaps it in.
				expiresAt := time.Unix(claims.EXP, 0)
				if NeedsRenewal(expiresAt, time.Now()) {
					// Mint a fresh token; its expiry is carried inside the token
					// itself, so we discard the returned expiresAt here.
					newTok, newExp := SignSessionToken(claims.Sub, account.Hash, time.Now())
					// It is safe to set the headers before calling next: headers are
					// flushed only when the first Write/WriteHeader happens downstream.
					w.Header().Set(RenewedTokenHeader, newTok)
					w.Header().Set(RenewedTokenExpiresHeader, newExp.UTC().Format(time.RFC3339))
				}
				recordAuthAttempt("success")
				if rateLimit.Enabled {
					authFailures.Delete(ip)
				}
				next.ServeHTTP(w, stampIdentityScoped(r, account.Username, account.Role, account.Cameras, account.Groups))
				return
			}

			user, pass, ok := r.BasicAuth()
			// ?token= accepts mbs_ session tokens only (validated above via
			// the Bearer path). The legacy base64(user:pass) form was removed
			// (#879): it leaked credentials into browser history and proxy logs.
			account, found := AuthUser{}, false
			if ok {
				account, found = provider.lookup(user)
			}
			if !ok || !found || !CheckPassword(pass, account.Hash) {
				recordAuthAttempt("failure")
				// Track auth failure only when rate limiting is enabled.
				if rateLimit.Enabled {
					windowMin := rateLimit.WindowMinutes
					if windowMin <= 0 {
						windowMin = 1
					}
					if v, ok := authFailures.Load(ip); ok {
						entry := v.(rateLimitEntry)
						if time.Since(entry.windowStart) > time.Duration(windowMin)*time.Minute {
							authFailures.Store(ip, rateLimitEntry{count: 1, windowStart: time.Now()})
						} else {
							entry.count++
							authFailures.Store(ip, entry)
						}
					} else {
						authFailures.Store(ip, rateLimitEntry{count: 1, windowStart: time.Now()})
					}
				}

				w.WriteHeader(http.StatusUnauthorized)
				return
			}

			if rateLimit.Enabled {
				authFailures.Delete(ip)
			}
			recordAuthAttempt("success")
			next.ServeHTTP(w, stampIdentityScoped(r, account.Username, account.Role, account.Cameras, account.Groups))
		})
	}, effectiveHash
}

// HashPassword generates a bcrypt hash from a plaintext password.
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

type authCacheEntry struct {
	hash       string
	verifiedAt time.Time
}

var authCache sync.Map

// authCacheCleanupStarted ensures the background eviction goroutine for
// authCache is launched at most once per process. Stale entries are otherwise
// only evicted lazily on re-lookup (CheckPassword), so cache keys that are
// never revisited (e.g. a one-time login from a transient client) would
// accumulate indefinitely. The cleanup loop mirrors RateLimiter.cleanupLoop.
var authCacheCleanupStarted sync.Once

// startAuthCacheCleanup launches a background goroutine that periodically
// evicts expired authCache entries. It is safe to call concurrently; the first
// caller wins via authCacheCleanupStarted and subsequent calls are no-ops.
// The goroutine runs for the lifetime of the process (authCache is process-
// global), so it intentionally does NOT take a cancellable context — mirroring
// the package-level authFailures rate-limiter, which is likewise never stopped.
// The interval is a multiple of authCacheTTL so eviction stays ahead of churn
// without excessive scanning.
func startAuthCacheCleanup() {
	authCacheCleanupStarted.Do(func() {
		go authCacheCleanupLoop()
	})
}

// authCacheCleanupLoop walks authCache every authCacheCleanupInterval and
// deletes entries older than authCacheTTL.
func authCacheCleanupLoop() {
	ticker := time.NewTicker(authCacheCleanupInterval)
	defer ticker.Stop()
	for range ticker.C {
		evictExpiredAuthCache(time.Now())
	}
}

// evictExpiredAuthCache deletes every authCache entry whose verifiedAt is older
// than authCacheTTL relative to now. Extracted from authCacheCleanupLoop so the
// eviction logic is unit-testable without waiting on the ticker. Returns the
// number of entries removed (useful for assertions).
func evictExpiredAuthCache(now time.Time) int {
	removed := 0
	authCache.Range(func(k, v any) bool {
		entry, ok := v.(authCacheEntry)
		if !ok {
			// Malformed entry (should never happen) — drop defensively.
			authCache.Delete(k)
			removed++
			return true
		}
		if now.Sub(entry.verifiedAt) >= authCacheTTL {
			authCache.Delete(k)
			removed++
		}
		return true
	})
	return removed
}

// CheckPassword compares a plaintext password against a bcrypt hash.
// Results are cached for authCacheTTL to avoid repeated bcrypt overhead.
func CheckPassword(password, hash string) bool {
	// Lazily start the periodic eviction goroutine on first use. Idempotent via
	// sync.Once; subsequent calls are essentially free.
	startAuthCacheCleanup()

	if strings.TrimSpace(hash) == "" {
		return false
	}

	// Key by digest, not by the plaintext: the key outlives the call for the
	// full cache TTL in a global map, and keeping raw passwords resident
	// widens the blast radius of any memory disclosure. A SHA-256 over
	// (password, hash) preserves the password-change invalidation the plain
	// concat key had — different hash ⇒ different key (#1005).
	keySum := sha256.Sum256([]byte(password + "\x00" + hash))
	cacheKey := string(keySum[:])

	if v, ok := authCache.Load(cacheKey); ok {
		entry := v.(authCacheEntry)
		if entry.hash == hash && time.Since(entry.verifiedAt) < authCacheTTL {
			return true
		}
		authCache.Delete(cacheKey)
	}

	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	if err == nil {
		authCache.Store(cacheKey, authCacheEntry{hash: hash, verifiedAt: time.Now()})
	}
	return err == nil
}

func extractIP(remoteAddr string) string {
	if idx := strings.LastIndex(remoteAddr, "]"); idx != -1 {
		return remoteAddr[:idx+1]
	}
	if idx := strings.LastIndex(remoteAddr, ":"); idx != -1 {
		return remoteAddr[:idx]
	}
	return remoteAddr
}

func resetAuthFailures() {
	authFailures.Range(func(key, _ interface{}) bool {
		authFailures.Delete(key)
		return true
	})
}

// RateLimiterConfig defines parameters for a per-IP rate limiter.
type RateLimiterConfig struct {
	MaxRequests int
	Window      time.Duration
}

// RateLimiter provides per-IP rate limiting with automatic stale entry cleanup.
type RateLimiter struct {
	mu      sync.Mutex
	entries map[string]*rateLimitEntry
	cfg     RateLimiterConfig
}

// NewRateLimiter creates a new RateLimiter and starts a background cleanup goroutine.
// The cleanup goroutine exits when ctx is cancelled.
// Every 2×Window period, stale entries (older than Window) are evicted.
func NewRateLimiter(ctx context.Context, cfg RateLimiterConfig) *RateLimiter {
	rl := &RateLimiter{
		entries: make(map[string]*rateLimitEntry),
		cfg:     cfg,
	}
	go rl.cleanupLoop(ctx)
	return rl
}

// Handler returns an HTTP middleware that rate limits per client IP.
func (rl *RateLimiter) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := extractIP(r.RemoteAddr)

		rl.mu.Lock()
		entry, ok := rl.entries[ip]
		now := time.Now()

		if !ok || now.Sub(entry.windowStart) > rl.cfg.Window {
			rl.entries[ip] = &rateLimitEntry{count: 1, windowStart: now}
			rl.mu.Unlock()
			next.ServeHTTP(w, r)
			return
		}

		entry.count++
		if entry.count > rl.cfg.MaxRequests {
			rl.mu.Unlock()
			// Same explicit-body treatment as the auth-failure lockout above:
			// this limiter fronts /api/auth/login (10 req/min), so it is the
			// FIRST responder to credential hammering — an empty-bodied 429
			// here read as "auth keeps failing" to clients mid-retry-spiral.
			retryAfter := int((rl.cfg.Window - time.Since(entry.windowStart) + time.Second - 1) / time.Second)
			if retryAfter < 1 {
				retryAfter = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":               "too many requests; slow down",
				"code":                "RATE_LIMITED",
				"retry_after_seconds": retryAfter,
			})
			return
		}
		rl.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

// cleanupLoop runs a ticker that evicts entries with expired windows.
// It exits when ctx is cancelled.
func (rl *RateLimiter) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * rl.cfg.Window)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			rl.evictStale()
		case <-ctx.Done():
			return
		}
	}
}

// evictStale removes all entries whose window has expired.
func (rl *RateLimiter) evictStale() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	for ip, entry := range rl.entries {
		if now.Sub(entry.windowStart) > rl.cfg.Window {
			delete(rl.entries, ip)
		}
	}
}

// entryCount returns the number of tracked entries (for testing).
func (rl *RateLimiter) entryCount() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.entries)
}

// ── Viewer sessions (share flow, user-tenant-model §7) ──────────────────────

type viewerCtxKey struct{}

// viewerTokenOf extracts an mbviewer_ token from the Bearer header or the
// ?token= query (stream URLs cannot carry headers).
func viewerTokenOf(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer "+viewer.TokenPrefix) {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	if tok := r.URL.Query().Get("token"); strings.HasPrefix(tok, viewer.TokenPrefix) {
		return tok
	}
	return ""
}

// WithViewer attaches a verified viewer session to the request context.
func WithViewer(ctx context.Context, s *viewer.Session) context.Context {
	return context.WithValue(ctx, viewerCtxKey{}, s)
}

// ViewerFromContext returns the viewer session when the request authenticates
// as one (nil = admin/API-key path).
func ViewerFromContext(ctx context.Context) *viewer.Session {
	s, _ := ctx.Value(viewerCtxKey{}).(*viewer.Session)
	return s
}

// viewerAllowedSubpaths lists the per-camera read-only surface a viewer may
// reach under /api/cameras/{id}/… (live streams, snapshots, events, protocol
// probing for player selection). Configuration/mutation stays admin-only.
var viewerAllowedSubpaths = map[string]bool{
	"stream":       true, // HLS catch-all /stream/*
	"stream.flv":   true,
	"stream.mjpeg": true,
	"latest-frame": true,
	"snapshot":     true,
	"snapshot/uri": true,
	"events":       true,
	"protocols":    true,
}

// viewerRequestAllowed enforces the viewer surface on one request:
//  1. method GET/HEAD only (WS upgrades are GET);
//  2. path allowlist: /api/viewer/* plus the per-camera read-only subpaths;
//  3. camera scope: the camera id segment must be inside the session grant
//     (empty grant = whole device).
//
// ownerViewerReadAllowed lists the read-only GET prefix surface an owner
// (or #178 bound-account) viewer session may reach. Caller already enforces
// GET/HEAD-only; this widens the path allowlist beyond the shared-guest
// per-camera subset without exposing settings/auth/audit.
func ownerViewerReadAllowed(path string) bool {
	allowed := []string{
		"/api/cameras", "/api/recordings", "/api/events", "/api/ai/events",
		"/api/stats", "/api/health", "/api/version",
	}
	for _, prefix := range allowed {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func viewerRequestAllowed(r *http.Request, sess *viewer.Session) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	path := r.URL.Path
	// Base-path deployments may carry a prefix; normalize by finding /api/.
	if i := strings.Index(path, "/api/"); i > 0 {
		path = path[i:]
	}
	if strings.HasPrefix(path, "/api/viewer/") || path == "/api/viewer" {
		return true
	}
	// #178 multi-account binding: bound App accounts get the device owner's
	// passwordless viewer session — grant the read-only GET surface needed for
	// remote viewing/playback (cameras/groups/recordings/events), mutations
	// stay admin-only.
	if sess.IsOwner && ownerViewerReadAllowed(path) {
		return true
	}
	const camPrefix = "/api/cameras/"
	if !strings.HasPrefix(path, camPrefix) {
		return false
	}
	rest := strings.TrimPrefix(path, camPrefix)
	rest = strings.TrimSuffix(rest, "/")
	segments := strings.SplitN(rest, "/", 2)
	if len(segments) < 1 || segments[0] == "" {
		return false
	}
	cameraID := segments[0]
	// /api/cameras/{id}（无子路径）只读可见（App 拉单机详情）。
	if len(segments) == 1 {
		return sess.CameraAllowed(cameraID)
	}
	sub := segments[1]
	if sub == "" {
		return sess.CameraAllowed(cameraID)
	}
	subRoot := strings.SplitN(sub, "/", 2)[0]
	if !viewerAllowedSubpaths[subRoot] {
		return false
	}
	return sess.CameraAllowed(cameraID)
}
