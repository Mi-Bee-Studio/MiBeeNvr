package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// TestCameraScopeEndToEnd verifies internal-account camera/group whitelists
// (#63) across identity stamping, path/query middleware and list filtering.
func TestCameraScopeEndToEnd(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	for _, c := range []struct{ id, group string }{
		{"cam-1", "front"}, {"cam-2", "back"}, {"cam-3", "front"},
	} {
		require.NoError(t, db.UpsertCamera(ctx, c.id, c.id, "rtsp", "h264", "rtsp://127.0.0.1/1", "", "", "", "", "", ""))
		require.NoError(t, db.UpdateCameraGroup(ctx, c.id, c.group))
		require.NoError(t, db.InsertRecording(ctx, &model.Recording{
			ID: "rec-" + c.id, CameraID: c.id, FilePath: "/tmp/" + c.id + ".mp4",
			Format: model.FormatH264, StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC().Add(time.Minute),
			Duration: 60, MergeStatus: model.MergeStatusPending,
		}))
	}
	middleware.SetCameraGroupResolver(func(cameraID string) []string {
		row, err := db.GetCamera(ctx, cameraID)
		if err != nil || row == nil || row.GroupName == "" {
			return nil
		}
		return []string{row.GroupName}
	})
	t.Cleanup(func() { middleware.SetCameraGroupResolver(nil) })

	env := newUsersTestEnvWithDB(t, db, []config.AuthUser{
		{Username: "admin", Password: "admin-pass-123", Role: config.RoleAdmin},
		{
			Username: "family", Password: "family-pass-123", Role: config.RoleViewer,
			Cameras: []string{"cam-1"}, Groups: []string{"front"},
		},
	})

	// /api/auth/me exposes the scoped whitelist.
	res := env.do(t, http.MethodGet, "/api/auth/me", "", "family", "family-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"cam-1"`)
	require.Contains(t, res.Body.String(), `"front"`)

	// Camera list is filtered by exact camera + group membership.
	res = env.do(t, http.MethodGet, "/api/cameras", "", "family", "family-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"cam-1"`)
	require.Contains(t, res.Body.String(), `"cam-3"`)
	require.NotContains(t, res.Body.String(), `"cam-2"`)

	// Single camera path outside whitelist → 403; inside → 200.
	res = env.do(t, http.MethodGet, "/api/cameras/cam-2", "", "family", "family-pass-123")
	require.Equal(t, http.StatusForbidden, res.Code)
	res = env.do(t, http.MethodGet, "/api/cameras/cam-1", "", "family", "family-pass-123")
	require.Equal(t, http.StatusOK, res.Code)

	// Query-scoped recording request outside whitelist → 403.
	res = env.do(t, http.MethodGet, "/api/recordings?camera_id=cam-2", "", "family", "family-pass-123")
	require.Equal(t, http.StatusForbidden, res.Code)
	// Unscoped recording list is filtered.
	res = env.do(t, http.MethodGet, "/api/recordings", "", "family", "family-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), "rec-cam-1")
	require.Contains(t, res.Body.String(), "rec-cam-3")
	require.NotContains(t, res.Body.String(), "rec-cam-2")

	// Admin remains unrestricted.
	res = env.do(t, http.MethodGet, "/api/cameras", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"cam-2"`)
}
