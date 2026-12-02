package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRUMPipelineAndHealthPanel(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/rum", strings.NewReader(
		`{"events":[{"type":"first_frame","protocol":"webrtc","value_ms":420},{"type":"long_task","value_ms":90},{"type":"bogus"}]}`), "", "")
	require.Equal(t, http.StatusAccepted, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Body.String(), `"accepted":2`)

	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/rum", strings.NewReader(`{"events":[]}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/rum", strings.NewReader(`not json`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)

	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/system/health-panel", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	assert.Contains(t, body, `"rum_total":2`)
	assert.Contains(t, body, `"rum_by_type"`)
	assert.Contains(t, body, `"first_frame:webrtc":1`)
	assert.Contains(t, body, `"goroutines"`)
	assert.Contains(t, body, `"tier"`)
}
