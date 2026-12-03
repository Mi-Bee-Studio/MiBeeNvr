package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAIRuntimeStatusReportsMissing(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/ai/runtime", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)

	var st map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &st))
	assert.Equal(t, false, st["installed"])
	assert.Equal(t, "missing", st["source"])
	assert.Contains(t, st, "expected_bytes")
}

func TestAIRuntimeDownloadReportsUpstreamFailure(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	h := TestHandler(db, store)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NVR_ORT_BASE_URL", srv.URL)

	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/ai/runtime/download", nil, "", "")
	assert.Equal(t, http.StatusBadGateway, rr.Code)
	assert.Contains(t, rr.Body.String(), "download AI runtime")
}
