package middleware

import (
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
)

// CameraGroupResolver maps a camera ID to its configured group names. Installed
// by the app after config load (reading cfg.Cameras live so hot edits apply).
type CameraGroupResolver func(cameraID string) []string

var (
	groupResolverMu sync.RWMutex
	groupResolver   CameraGroupResolver
)

// SetCameraGroupResolver installs (or clears with nil) the group lookup used
// by camera-scoped whitelists.
func SetCameraGroupResolver(fn CameraGroupResolver) {
	groupResolverMu.Lock()
	groupResolver = fn
	groupResolverMu.Unlock()
}

// GroupsForCamera resolves the camera's group names, or nil when no resolver
// is installed.
func GroupsForCamera(cameraID string) []string {
	groupResolverMu.RLock()
	fn := groupResolver
	groupResolverMu.RUnlock()
	if fn == nil || cameraID == "" {
		return nil
	}
	return fn(cameraID)
}

// CameraAllowed reports whether this authenticated principal may access
// cameraID under its camera/group whitelist (#63).
//
// Admins, system/API-key identities and accounts without a whitelist (the
// legacy default) are unrestricted. Scoped accounts must match an exact camera
// ID or one of the camera's groups; empty cameraID is rejected for scoped
// accounts so unscoped listings must be filtered by the handler.
func (id Identity) CameraAllowed(cameraID string) bool {
	if id.Role == "admin" || id.Role == "" {
		return true
	}
	if len(id.Cameras) == 0 && len(id.Groups) == 0 {
		return true
	}
	if cameraID == "" {
		return false
	}
	for _, c := range id.Cameras {
		if c == cameraID {
			return true
		}
	}
	for _, want := range id.Groups {
		for _, have := range GroupsForCamera(cameraID) {
			if have == want {
				return true
			}
		}
	}
	return false
}

// CameraIDFromRequest extracts an unambiguous camera ID from query
// parameters or chi path parameters. Mount CameraScopeMiddleware only on
// routers whose path params are camera IDs (e.g. /api/cameras/{id}), where
// chi has populated URLParams before running the middleware chain.
func CameraIDFromRequest(r *http.Request) (string, bool) {
	for _, key := range []string{"camera_id", "cameraId", "cameraID"} {
		if v := strings.TrimSpace(r.URL.Query().Get(key)); v != "" {
			return v, true
		}
	}
	for _, key := range []string{"cameraID", "camera_id", "id"} {
		if v := strings.TrimSpace(chi.URLParam(r, key)); v != "" {
			return v, true
		}
	}
	return "", false
}

// CameraScopeMiddleware denies (403) single-camera requests outside the
// authenticated principal's camera/group whitelist (#63). List endpoints
// without a camera ID are filtered by their handlers using Identity.CameraAllowed.
func CameraScopeMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := IdentityFrom(r.Context())
		if !ok || (len(id.Cameras) == 0 && len(id.Groups) == 0) {
			next.ServeHTTP(w, r)
			return
		}
		if cam, has := CameraIDFromRequest(r); has && !id.CameraAllowed(cam) {
			http.Error(w, "camera access denied", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
