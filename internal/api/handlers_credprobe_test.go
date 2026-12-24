package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/require"
)

func TestCredProbeStatus(t *testing.T) {
	db, _ := setupTestDB(t)
	ctx := context.Background()
	if _, err := db.ClaimCredentialProbe(ctx, "cam-weak"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCredentialProbeResult(ctx, "cam-weak", storage.CredProbeStatusMatched, "admin", false); err != nil {
		t.Fatal(err)
	}
	env := newUsersTestEnvWithDB(t, db, []config.AuthUser{
		{Username: "admin", Password: "admin-pass-123", Role: config.RoleAdmin},
		{Username: "viewer", Password: "viewer-pass-123", Role: config.RoleViewer},
	})

	// Admin sees the weak-default finding.
	rr := env.do(t, http.MethodGet, "/api/credprobe/status", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, rr.Code)
	var body struct {
		Findings []storage.WeakCredential `json:"findings"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Len(t, body.Findings, 1)
	require.Equal(t, "cam-weak", body.Findings[0].CameraID)

	// Viewer is blocked by admin RBAC prefix.
	rr = env.do(t, http.MethodGet, "/api/credprobe/status", "", "viewer", "viewer-pass-123")
	require.Equal(t, http.StatusForbidden, rr.Code)
}
