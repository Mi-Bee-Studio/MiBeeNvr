package middleware

import (
	"net/http"
	"strings"
)

// COOPHeaders returns a middleware that adds Cross-Origin-Opener-Policy and
// Cross-Origin-Embedder-Policy headers to responses when the connection uses TLS.
// These headers require a secure context (HTTPS) — on plain HTTP they are silently
// ignored by browsers and only produce console warnings.
func COOPHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		}
		next.ServeHTTP(w, r)
	})
}

// NoStoreAPIHeaders pre-set Cache-Control: no-store on /api/ responses so the
// browser HTTP cache never heuristically retains them. The camera list only
// carries an ETag over count/ID/status/lastSeen — a cached list body survives
// config edits and feeds stale values back to the UI, which presented as
// edited checkboxes "reverting" when the edit form reopened. Handlers that
// need their own caching semantics set Cache-Control themselves and override
// this default (headers set before the handler runs are just defaults).
func NoStoreAPIHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}
