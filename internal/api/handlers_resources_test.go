package api

import (
	"net/http"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSystemResourcesEndpoint(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })

	SetResourceReport(func() resource.Report {
		return resource.BuildReport(resource.Probe{MemTotal: 4 << 30, MemAvailable: 3 << 30, CPUCores: 4}, "tiny", "")
	})
	t.Cleanup(func() { SetResourceReport(nil) })

	h := TestHandler(db, store)
	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/system/resources", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, "\"tier\":\"tiny\"")
	assert.Contains(t, body, "\"source\":\"env\"")
	assert.Contains(t, body, "\"sqlite_cache_mb\":8")
	assert.Contains(t, body, "\"mem_total\":")
}
