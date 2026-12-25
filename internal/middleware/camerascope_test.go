package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestIdentityCameraAllowed(t *testing.T) {
	groups := map[string][]string{"cam-1": {"front"}, "cam-2": {"back"}}
	SetCameraGroupResolver(func(id string) []string { return groups[id] })
	t.Cleanup(func() { SetCameraGroupResolver(nil) })

	admin := Identity{Username: "admin", Role: "admin"}
	require.True(t, admin.CameraAllowed("cam-99"))
	legacyViewer := Identity{Username: "v", Role: "viewer"}
	require.True(t, legacyViewer.CameraAllowed("cam-99"), "empty whitelist must stay unrestricted")

	camScoped := Identity{Username: "v", Role: "viewer", Cameras: []string{"cam-1"}}
	require.True(t, camScoped.CameraAllowed("cam-1"))
	require.False(t, camScoped.CameraAllowed("cam-2"))
	require.False(t, camScoped.CameraAllowed(""), "scoped user must not pass unscoped requests")

	groupScoped := Identity{Username: "op", Role: "operator", Groups: []string{"back"}}
	require.True(t, groupScoped.CameraAllowed("cam-2"))
	require.False(t, groupScoped.CameraAllowed("cam-1"))
}

func TestCameraScopeMiddleware(t *testing.T) {
	SetCameraGroupResolver(func(id string) []string {
		if id == "cam-1" {
			return []string{"front"}
		}
		return []string{"back"}
	})
	t.Cleanup(func() { SetCameraGroupResolver(nil) })

	r := chi.NewRouter()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r.Route("/api/cameras/{id}", func(r chi.Router) {
		r.Use(CameraScopeMiddleware)
		r.Get("/", ok)
		r.Get("/stream.flv", ok)
	})
	r.With(CameraScopeMiddleware).Get("/api/recordings", ok)
	r.Get("/api/onboarding/jobs/{id}", ok)

	scoped := func(req *http.Request) *http.Request {
		return req.WithContext(WithIdentityScoped(req.Context(), "family", "viewer", []string{"cam-1"}, nil))
	}

	req := httptest.NewRequest(http.MethodGet, "/api/cameras/cam-1", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, scoped(req))
	require.Equal(t, http.StatusOK, rr.Code)

	// Query-param camera ID outside whitelist.
	req = httptest.NewRequest(http.MethodGet, "/api/recordings?camera_id=cam-2", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, scoped(req))
	require.Equal(t, http.StatusForbidden, rr.Code)

	// Path-param outside whitelist.
	req = httptest.NewRequest(http.MethodGet, "/api/cameras/cam-2/stream.flv", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, scoped(req))
	require.Equal(t, http.StatusForbidden, rr.Code)

	// Unscoped list passes middleware (handler filters results).
	req = httptest.NewRequest(http.MethodGet, "/api/recordings", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, scoped(req))
	require.Equal(t, http.StatusOK, rr.Code)

	// /api/onboarding/jobs/{id}: {id} is a job ID, NOT a camera ID.
	req = httptest.NewRequest(http.MethodGet, "/api/onboarding/jobs/job-99", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, scoped(req))
	require.Equal(t, http.StatusOK, rr.Code)

	// Unauthenticated context is handled by auth middleware before scope.
	req = httptest.NewRequest(http.MethodGet, "/api/cameras/cam-2", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	_ = context.Background()
}
