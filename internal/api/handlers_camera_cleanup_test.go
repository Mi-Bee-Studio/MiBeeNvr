package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

func TestManualUnusedCameraCleanup(t *testing.T) {
	h := setupDedupHandler(t)
	ctx := context.Background()
	upsert := func(id, name, state string, archived bool) {
		t.Helper()
		require.NoError(t, h.db.UpsertCamera(ctx, id, name, "onvif", "", "", "", "",
			"http://192.0.2.9/onvif/device_service", "", "", ""))
		require.NoError(t, h.db.UpdateCameraActivationState(ctx, id, state))
		if archived {
			require.NoError(t, h.db.ArchiveCameraDB(ctx, id))
		}
	}

	upsert("cam-unused", "Unused", "pending_activation", false)
	upsert("cam-archived-unused", "Archived Unused", "pending_activation", true)
	upsert("cam-with-rec", "Has Recording", "pending_activation", false)
	upsert("cam-active", "Active", "active", false)
	seedRecording(t, h.db, &model.Recording{
		ID: "rec-1", CameraID: "cam-with-rec", FilePath: "/tmp/rec-1.mp4",
		Format: model.Format("h264"), StartedAt: time.Now().Add(-time.Hour),
		EndedAt: time.Now(), MergeStatus: model.MergeStatusPending,
	})

	// Preview returns only the two candidates (active + archived).
	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/cameras/cleanup-candidates", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var preview struct {
		Count   int `json:"count"`
		Cameras []struct {
			ID       string `json:"id"`
			Archived bool   `json:"archived"`
		} `json:"cameras"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &preview))
	require.Equal(t, 2, preview.Count)
	require.Equal(t, "cam-archived-unused", preview.Cameras[0].ID)
	require.True(t, preview.Cameras[0].Archived)
	require.Equal(t, "cam-unused", preview.Cameras[1].ID)

	// Execute permanent cleanup.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/cameras/cleanup-unused", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var result struct {
		Deleted int      `json:"deleted"`
		Failed  int      `json:"failed"`
		IDs     []string `json:"ids"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &result))
	require.Equal(t, 2, result.Deleted)
	require.Equal(t, 0, result.Failed)
	require.ElementsMatch(t, []string{"cam-unused", "cam-archived-unused"}, result.IDs)

	// Candidates are permanently gone (not just archived), other cameras intact.
	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/cameras", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	var active []map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &active))
	require.Len(t, active, 2)

	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/archives", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	var archives struct {
		Archives []map[string]any `json:"archives"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &archives))
	require.Empty(t, archives.Archives)

	for _, id := range []string{"cam-unused", "cam-archived-unused"} {
		cam, err := h.db.GetCamera(ctx, id)
		require.NoError(t, err)
		require.Nil(t, cam, "permanently deleted camera should not exist in DB")
	}

	// Idempotent second call does nothing.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/cameras/cleanup-unused", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"deleted":0`)
}
