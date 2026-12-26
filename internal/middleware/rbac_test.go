package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRequiredRoleMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		method, path, want string
	}{
		{http.MethodGet, "/api/cameras", "viewer"},
		{http.MethodGet, "/api/audit", "admin"},
		{http.MethodGet, "/api/audit/export.csv", "admin"},
		{http.MethodGet, "/api/settings", "admin"},
		{http.MethodGet, "/api/settings/merge", "admin"},
		{http.MethodGet, "/api/backups", "admin"},
		{http.MethodGet, "/api/p2p/status", "admin"},
		{http.MethodGet, "/api/license", "admin"},
		{http.MethodGet, "/api/auth/users", "admin"},
		{http.MethodGet, "/api/auth/me", "viewer"},
		{http.MethodHead, "/api/recordings/1/download", "viewer"},
		{http.MethodPost, "/api/cameras/cam-1/start", "operator"},
		{http.MethodPut, "/api/cameras/cam-1", "operator"},
		{http.MethodDelete, "/api/cameras/cam-1", "operator"},
		{http.MethodGet, "/api/cameras/cleanup-candidates", "viewer"},
		{http.MethodPost, "/api/cameras/cleanup-unused", "admin"},
		{http.MethodPost, "/api/cameras/cam-1/ptz/move", "operator"},
		{http.MethodPost, "/api/doorbell/calls/1/answer", "operator"},
		{http.MethodPost, "/api/notifications/test", "operator"},
		{http.MethodDelete, "/api/recordings/1", "admin"},
		{http.MethodPut, "/api/settings", "admin"},
		{http.MethodPost, "/api/storage/migrate", "admin"},
		{http.MethodPost, "/api/backup/restore", "admin"},
		{http.MethodDelete, "/api/audit", "admin"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, RequiredRole(tc.method, tc.path), "%s %s", tc.method, tc.path)
	}
}

func TestRBACMiddleware(t *testing.T) {
	t.Parallel()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := RBACMiddleware()(next)

	cases := []struct {
		name, role, method, path string
		want                     int
	}{
		{"viewer reads", "viewer", http.MethodGet, "/api/cameras", 200},
		{"viewer cannot read audit", "viewer", http.MethodGet, "/api/audit", 403},
		{"viewer cannot read settings", "viewer", http.MethodGet, "/api/settings", 403},
		{"operator cannot read audit", "operator", http.MethodGet, "/api/audit", 403},
		{"viewer cannot list users", "viewer", http.MethodGet, "/api/auth/users", 403},
		{"viewer reads own identity", "viewer", http.MethodGet, "/api/auth/me", 200},
		{"viewer cannot write", "viewer", http.MethodPost, "/api/cameras/x/start", 403},
		{"operator controls camera", "operator", http.MethodPost, "/api/cameras/x/start", 200},
		{"operator cannot change settings", "operator", http.MethodPut, "/api/settings", 403},
		{"operator cannot delete recordings", "operator", http.MethodDelete, "/api/recordings/1", 403},
		{"admin deletes recordings", "admin", http.MethodDelete, "/api/recordings/1", 200},
		{"anonymous denied reads", "", http.MethodGet, "/api/cameras", 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.role != "" {
				req = req.WithContext(WithIdentity(req.Context(), "u", tc.role))
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			assert.Equal(t, tc.want, rr.Code)
		})
	}
}
