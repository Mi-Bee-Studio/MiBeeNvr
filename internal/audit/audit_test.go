package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/authctx"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "audit.db"))
	require.NoError(t, err)
	require.NoError(t, db.Init(context.Background()))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestLoggerFlushesOnStop(t *testing.T) {
	db := testDB(t)
	l := New(db, time.Hour)
	l.Record(storage.AuditEntry{Actor: "admin", Role: "admin", Action: "DELETE", Target: "/api/cameras/x", Result: "success"})
	l.Record(storage.AuditEntry{Actor: "viewer", Role: "viewer", Action: "POST", Target: "/api/x", Result: "denied"})
	l.Stop()

	n, err := db.CountAuditEntries(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)
	assert.Equal(t, uint64(2), l.Written())
	assert.Zero(t, l.Dropped())
}

func TestMiddlewareRecordsWritesOnly(t *testing.T) {
	db := testDB(t)
	l := New(db, time.Hour)
	h := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/cameras", nil))
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/cameras?token=secret", nil))
	l.Stop()

	entries, err := db.ListAuditEntries(context.Background(), storage.AuditFilter{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	e := entries[0]
	assert.Equal(t, "POST", e.Action)
	assert.Equal(t, "/api/cameras", e.Target)
	assert.Equal(t, "denied", e.Result)
	assert.NotContains(t, e.Target, "token", "query strings must never be stored")
}

func TestMiddlewareActorFromBasicAuth(t *testing.T) {
	db := testDB(t)
	l := New(db, time.Hour)
	h := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	req := httptest.NewRequest(http.MethodPut, "/api/settings", nil)
	req.SetBasicAuth("family", "pw")
	h.ServeHTTP(httptest.NewRecorder(), req)
	l.Stop()

	entries, err := db.ListAuditEntries(context.Background(), storage.AuditFilter{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "family", entries[0].Actor)
}

func TestMiddlewareReadsRoleFromAuthHolder(t *testing.T) {
	db := testDB(t)
	l := New(db, time.Hour)
	// Stand-in for the auth middleware: fills the holder the audit middleware
	// created, so the entry carries the real role (#1223).
	h := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if holder := authctx.HolderFrom(r.Context()); holder != nil {
			holder.Username, holder.Role = "family", "viewer"
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/cameras/x/start", nil))
	l.Stop()

	entries, err := db.ListAuditEntries(context.Background(), storage.AuditFilter{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "family", entries[0].Actor)
	assert.Equal(t, "viewer", entries[0].Role)
}
