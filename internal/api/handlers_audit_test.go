package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/audioaudit"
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
	assert.Contains(t, csvRR.Body.String(), "id,ts,source,actor,role,action,target,result,ip,detail")
	assert.Contains(t, csvRR.Body.String(), "DELETE")
}

// TestAuditMergesAudioAccess pins #63 item 5: audio-access ring entries appear
// in the unified audit viewer and CSV, and can be filtered by source.
func TestAuditMergesAudioAccess(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	audioaudit.Record(audioaudit.Entry{
		At: time.Now().UTC(), Kind: "wav", Recording: "rec-42",
		CameraID: "cam-1", Remote: "192.0.2.5", UA: "test-agent", Bytes: 4096,
	})
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/audit", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"source":"audio"`)
	require.Contains(t, rr.Body.String(), "audio:wav")
	require.Contains(t, rr.Body.String(), "rec-42")

	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/audit?source=audio", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"count":1`)

	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/audit?source=http", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	require.NotContains(t, rr.Body.String(), "audio:wav")

	csvRR := doRequest(t, h.Routes(), http.MethodGet, "/api/audit/export.csv", nil, "", "")
	require.Equal(t, http.StatusOK, csvRR.Code)
	require.Contains(t, csvRR.Body.String(), ",audio,,,audio:wav,")
}
