package storage

// ui_state_test.go — contract of the generic UI-state KV store backing the
// surveillance-wall layout (#1207). One row per key; last write wins; a
// missing key is a normal empty state (found=false), never an error.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUIState_MissingKeyIsEmpty(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	value, updatedAt, found, err := db.GetUIState(ctx, "surveillance.layout")
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, value)
	require.True(t, updatedAt.IsZero())
}

func TestUIState_RoundTrip(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	doc := `{"cameraIds":["cam-1","cam-2"],"maxGridCameras":4}`
	before := time.Now().Add(-time.Second)
	savedAt, err := db.SetUIState(ctx, "surveillance.layout", doc)
	require.NoError(t, err)
	require.False(t, savedAt.Before(before), "updated_at must be the write instant")
	require.False(t, savedAt.After(time.Now().Add(time.Second)))

	value, updatedAt, found, err := db.GetUIState(ctx, "surveillance.layout")
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, doc, value)
	require.WithinDuration(t, savedAt, updatedAt, time.Second)
}

func TestUIState_UpsertOverwrites(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	_, err := db.SetUIState(ctx, "surveillance.layout", `{"cameraIds":["cam-1"]}`)
	require.NoError(t, err)
	first := time.Now().Add(-time.Hour)
	// The second write is the only visible value (last write wins — no
	// revision/conflict machinery by design).
	time.Sleep(2 * time.Millisecond)
	_, err = db.SetUIState(ctx, "surveillance.layout", `{"cameraIds":["cam-2"]}`)
	require.NoError(t, err)

	value, updatedAt, found, err := db.GetUIState(ctx, "surveillance.layout")
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, `{"cameraIds":["cam-2"]}`, value)
	require.True(t, updatedAt.After(first))

	// Upsert must not leave duplicate rows behind.
	var rows int
	require.NoError(t, db.readConn().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM ui_state WHERE key = ?", "surveillance.layout").Scan(&rows))
	require.Equal(t, 1, rows)
}

func TestUIState_KeysAreIsolated(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	_, err := db.SetUIState(ctx, "surveillance.layout", `{"a":1}`)
	require.NoError(t, err)
	_, err = db.SetUIState(ctx, "other.key", `{"b":2}`)
	require.NoError(t, err)

	value, _, found, err := db.GetUIState(ctx, "surveillance.layout")
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, `{"a":1}`, value)

	require.NoError(t, db.DeleteUIState(ctx, "surveillance.layout"))
	_, _, found, err = db.GetUIState(ctx, "surveillance.layout")
	require.NoError(t, err)
	require.False(t, found)

	value, _, found, err = db.GetUIState(ctx, "other.key")
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, `{"b":2}`, value)

	// Deleting a missing key is a no-op, not an error.
	require.NoError(t, db.DeleteUIState(ctx, "never-written"))
}
