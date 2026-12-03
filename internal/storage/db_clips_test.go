package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClipRowsAndTokens(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, db.InsertClip(ctx, ClipRow{
		ID: "clip-1", RecordingID: "rec-1", CameraID: "cam-1", Status: "pending",
		StartMS: 1000, EndMS: 4000, CreatedAt: now,
	}))
	got, err := db.GetClip(ctx, "clip-1")
	require.NoError(t, err)
	assert.Equal(t, "pending", got.Status)

	require.NoError(t, db.UpdateClipResult(ctx, "clip-1", "done", "/clips/clip-1.mp4", "", 1200, 3000, 4242))
	got, err = db.GetClip(ctx, "clip-1")
	require.NoError(t, err)
	assert.Equal(t, "done", got.Status)
	assert.Equal(t, int64(4242), got.SizeBytes)

	tok := ClipTokenRow{Token: "tok-1", ClipID: "clip-1", ExpiresAt: now.Add(time.Hour), MaxDownloads: 1}
	require.NoError(t, db.CreateClipToken(ctx, tok))
	id, err := db.ConsumeClipToken(ctx, "tok-1")
	require.NoError(t, err)
	assert.Equal(t, "clip-1", id)
	_, err = db.ConsumeClipToken(ctx, "tok-1")
	require.ErrorIs(t, err, ErrClipTokenInvalid, "max downloads reached")

	require.NoError(t, db.CreateClipToken(ctx, ClipTokenRow{Token: "tok-exp", ClipID: "clip-1", ExpiresAt: now.Add(-time.Minute)}))
	_, err = db.ConsumeClipToken(ctx, "tok-exp")
	require.ErrorIs(t, err, ErrClipTokenInvalid)

	require.NoError(t, db.CreateClipToken(ctx, ClipTokenRow{Token: "tok-old", ClipID: "clip-1", ExpiresAt: now.Add(time.Hour)}))
	paths, err := db.DeleteExpiredClips(ctx, now.Add(time.Minute))
	require.NoError(t, err)
	assert.Len(t, paths, 1)
	_, err = db.GetClip(ctx, "clip-1")
	require.Error(t, err)
}
