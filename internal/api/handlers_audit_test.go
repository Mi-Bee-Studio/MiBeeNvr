package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuditListAndCSV(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, db.InsertAuditEntries(context.Background(), []storage.AuditEntry{
		{TS: time.Now().UTC(), Actor: "admin", Role: "admin", Action: "DELETE", Target: "/api/cameras/x", Result: "success", IP: "127.0.0.1"},
	}))
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/audit", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), "DELETE")
	assert.Contains(t, rr.Body.String(), "admin")

	csvRR := doRequest(t, h.Routes(), http.MethodGet, "/api/audit/export.csv", nil, "", "")
	require.Equal(t, http.StatusOK, csvRR.Code)
	assert.Contains(t, csvRR.Header().Get("Content-Type"), "text/csv")
	assert.Contains(t, csvRR.Body.String(), "id,ts,actor,role,action,target,result,ip")
	assert.Contains(t, csvRR.Body.String(), "DELETE")
}
