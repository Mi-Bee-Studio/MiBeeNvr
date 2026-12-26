package middleware

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Role ranks. Reads need viewer; camera control needs operator; everything
// else defaults to admin — forgetting a route must never silently open it.
var roleRank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

// RoleAtLeast reports whether have satisfies need.
func RoleAtLeast(have, need string) bool {
	return roleRank[have] >= roleRank[need]
}

// adminReadPrefixes are read surfaces that still require admin: they expose
// audit history, configuration, backups, remote-access state or licensing, so a
// viewer must not read them even though they are GETs (#1223).
var adminReadPrefixes = []string{
	"/api/metrics",
	"/api/audit",
	"/api/settings",
	"/api/backups",
	"/api/backup",
	"/api/credprobe", // weak-default credential ledger (#63)
	"/api/p2p",
	"/api/license",
	"/api/diagnostics",
	"/api/auth/users", // account management surface (#1323); /api/auth/me stays viewer-readable
}

// RequiredRole classifies one request. Read methods are viewer-readable except
// for adminReadPrefixes; writes are admin-only unless the path is explicitly
// delegated to operator (#1223).
func RequiredRole(method, path string) string {
	for _, prefix := range adminReadPrefixes {
		if strings.HasPrefix(path, prefix) {
			return "admin"
		}
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return "viewer"
	}
	// Permanent bulk cleanup deletes camera rows and config entries: require
	// admin even though ordinary /api/cameras writes are delegated to operator.
	if method == http.MethodPost && path == "/api/cameras/cleanup-unused" {
		return "admin"
	}
	for _, prefix := range []string{
		"/api/cameras",     // CRUD, start/stop, PTZ, presets, rediscover, activate
		"/api/onvif/probe", // discovery + probing
		"/api/onvif/discover",
		"/api/onvif/n/", // push-event callback token paths
		"/api/onvif/notify/",
		"/api/doorbell/",          // answer/reject/talk
		"/api/notifications/test", // verify the alert sink
	} {
		if strings.HasPrefix(path, prefix) {
			return "operator"
		}
	}
	return "admin"
}

// RBACMiddleware enforces the role matrix. API-key callers keep full access
// (Vision/HA integrations predate roles and are admin-equivalent by design).
func RBACMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if IsAPIKeyAuthenticated(r.Context()) {
				next.ServeHTTP(w, r)
				return
			}
			need := RequiredRole(r.Method, r.URL.Path)
			have := RoleFromContext(r.Context())
			if !RoleAtLeast(have, need) {
				payload, _ := json.Marshal(map[string]string{
					"error":         "forbidden",
					"code":          "FORBIDDEN",
					"required_role": need,
				})
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write(payload)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
