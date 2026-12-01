package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuditInsertListDelete(t *testing.T) {
	db, err := New(filepath.Join(t.TempDir(), "audit.db"))
	require.NoError(t, err)
	require.NoError(t, db.Init(context.Background()))
	t.Cleanup(func() { _ = db.Close() })

	now := time.Now().UTC()
	require.NoError(t, db.InsertAuditEntries(context.Background(), []AuditEntry{
		{TS: now.Add(-2 * time.Hour), Actor: "admin", Role: "admin", Action: "DELETE", Target: "/api/a", Result: "success", IP: "127.0.0.1"},
		{TS: now.Add(-time.Hour), Actor: "family", Role: "viewer", Action: "POST", Target: "/api/b", Result: "denied", IP: "127.0.0.1"},
		{TS: now, Actor: "admin", Role: "admin", Action: "PUT", Target: "/api/c", Result: "success", IP: "127.0.0.1"},
	}))

	all, err := db.ListAuditEntries(context.Background(), AuditFilter{})
	require.NoError(t, err)
	require.Len(t, all, 3)
	assert.Equal(t, "PUT", all[0].Action, "newest first")

	byActor, err := db.ListAuditEntries(context.Background(), AuditFilter{Actor: "family"})
	require.NoError(t, err)
	require.Len(t, byActor, 1)
	assert.Equal(t, "denied", byActor[0].Result)

	byAction, err := db.ListAuditEntries(context.Background(), AuditFilter{Action: "DE"})
	require.NoError(t, err)
	require.Len(t, byAction, 1)

	from, err := db.ListAuditEntries(context.Background(), AuditFilter{From: now.Add(-90 * time.Minute)})
	require.NoError(t, err)
	assert.Len(t, from, 2)

	n, err := db.DeleteAuditBefore(context.Background(), now.Add(-30*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)
}
