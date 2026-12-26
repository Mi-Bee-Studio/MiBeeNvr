package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestListUnusedCameraCandidates(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	upsert := func(id, name, state string, archived bool) {
		t.Helper()
		require.NoError(t, db.UpsertCamera(ctx, id, name, "onvif", "", "", "", "",
			"http://192.0.2.9/onvif/device_service", "", "", ""))
		require.NoError(t, db.UpdateCameraActivationState(ctx, id, state))
		if archived {
			require.NoError(t, db.ArchiveCameraDB(ctx, id))
		}
	}

	upsert("cam-unused", "Unused", "pending_activation", false)
	upsert("cam-archived-unused", "Archived Unused", "pending_activation", true)
	upsert("cam-has-rec", "Has Recording", "pending_activation", false)
	upsert("cam-has-archived-rec", "Has Archived Recording", "pending_activation", true)
	upsert("cam-active", "Active No Rec", "active", false)
	upsert("cam-default", "Default State", "", false)

	seedRec(t, db, &recSeed{id: "rec-1", camera: "cam-has-rec", format: "h264", started: time.Now().Add(-time.Hour)})
	seedRec(t, db, &recSeed{id: "rec-2", camera: "cam-has-archived-rec", format: "h264", started: time.Now().Add(-time.Hour)})

	cands, err := db.ListUnusedCameraCandidates(ctx)
	require.NoError(t, err)
	require.Len(t, cands, 2)
	require.Equal(t, "cam-archived-unused", cands[0].ID)
	require.True(t, cands[0].Archived)
	require.Equal(t, "cam-unused", cands[1].ID)
	require.False(t, cands[1].Archived)
	for _, c := range cands {
		require.Equal(t, "pending_activation", c.ActivationState)
	}
}
