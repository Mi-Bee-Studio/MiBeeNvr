package api

// Tests for duration AI events (v47): started_at/ended_at on creation and
// POST /api/ai/events/{id}/end closing an open event.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func createAIEvent(t *testing.T, routes http.Handler, payload map[string]interface{}) int64 {
	t.Helper()
	b, _ := json.Marshal(payload)
	rr := doRequest(t, routes, "POST", "/api/ai/events", bytes.NewBuffer(b), "admin", "p")
	require.Equal(t, http.StatusCreated, rr.Code, "body=%s", rr.Body.String())
	var resp struct {
		ID int64 `json:"id"`
	}
	parseJSON(t, rr, &resp)
	return resp.ID
}

func TestAI_CreateEvent_WithStartAndEnd(t *testing.T) {
	t.Parallel()
	h, routes := aiTestHandler(t, "admin", "p", "vision")

	id := createAIEvent(t, routes, map[string]interface{}{
		"camera_id":  "cam-1",
		"event_type": "motion",
		"started_at": "2026-12-08T10:00:01.250+08:00",
		"ended_at":   "2026-12-08T10:00:46.5+08:00",
	})
	evt, err := h.db.GetAIEvent(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, "2026-12-08T02:00:01.25Z", evt.CreatedAt, "started_at overrides created_at, normalized to UTC")
	require.Equal(t, "2026-12-08T02:00:46.5Z", evt.EndedAt)
}

func TestAI_CreateEvent_PointEventHasNoEnd(t *testing.T) {
	t.Parallel()
	h, routes := aiTestHandler(t, "admin", "p", "vision")
	id := createAIEvent(t, routes, map[string]interface{}{"camera_id": "cam-1", "event_type": "motion"})
	evt, err := h.db.GetAIEvent(context.Background(), id)
	require.NoError(t, err)
	require.Empty(t, evt.EndedAt)
	require.NotEmpty(t, evt.CreatedAt)

	// ended_at must be omitted from the JSON of a point event.
	rr := doRequest(t, routes, "GET", fmt.Sprintf("/api/ai/events/%d", id), nil, "admin", "p")
	require.Equal(t, http.StatusOK, rr.Code)
	require.NotContains(t, rr.Body.String(), "ended_at")
}

func TestAI_CreateEvent_DurationValidation(t *testing.T) {
	t.Parallel()
	_, routes := aiTestHandler(t, "admin", "p", "vision")
	cases := []map[string]interface{}{
		{"camera_id": "c", "event_type": "motion", "started_at": "yesterday"},
		{"camera_id": "c", "event_type": "motion", "started_at": "2026-12-08T10:00:00Z", "ended_at": "soon"},
		{"camera_id": "c", "event_type": "motion", "ended_at": "2026-12-08T10:00:00Z"}, // end without start
		{"camera_id": "c", "event_type": "motion", "started_at": "2026-12-08T10:00:10Z", "ended_at": "2026-12-08T10:00:00Z"},
	}
	for i, c := range cases {
		b, _ := json.Marshal(c)
		rr := doRequest(t, routes, "POST", "/api/ai/events", bytes.NewBuffer(b), "admin", "p")
		require.Equal(t, http.StatusBadRequest, rr.Code, "case %d body=%s", i, rr.Body.String())
	}
}

func TestAI_EndEvent(t *testing.T) {
	t.Parallel()
	h, routes := aiTestHandler(t, "admin", "p", "vision")
	id := createAIEvent(t, routes, map[string]interface{}{
		"camera_id": "cam-1", "event_type": "motion", "started_at": "2026-12-08T02:00:00Z",
	})

	// Explicit end.
	rr := doRequest(t, routes, "POST", fmt.Sprintf("/api/ai/events/%d/end", id),
		bytes.NewBufferString(`{"ended_at":"2026-12-08T02:00:30Z"}`), "admin", "p")
	require.Equal(t, http.StatusOK, rr.Code, "body=%s", rr.Body.String())
	var got struct {
		ID      int64  `json:"id"`
		EndedAt string `json:"ended_at"`
	}
	parseJSON(t, rr, &got)
	require.Equal(t, id, got.ID)
	require.Equal(t, "2026-12-08T02:00:30Z", got.EndedAt)

	// Calling again extends the event.
	rr = doRequest(t, routes, "POST", fmt.Sprintf("/api/ai/events/%d/end", id),
		bytes.NewBufferString(`{"ended_at":"2026-12-08T02:01:00Z"}`), "admin", "p")
	require.Equal(t, http.StatusOK, rr.Code, "body=%s", rr.Body.String())
	evt, err := h.db.GetAIEvent(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, "2026-12-08T02:01:00Z", evt.EndedAt)

	// Empty body = end now.
	id2 := createAIEvent(t, routes, map[string]interface{}{"camera_id": "cam-1", "event_type": "motion"})
	rr = doRequest(t, routes, "POST", fmt.Sprintf("/api/ai/events/%d/end", id2), nil, "admin", "p")
	require.Equal(t, http.StatusOK, rr.Code, "body=%s", rr.Body.String())
	evt, err = h.db.GetAIEvent(context.Background(), id2)
	require.NoError(t, err)
	end, err := time.Parse(time.RFC3339Nano, evt.EndedAt)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), end, 5*time.Second)

	// The list endpoint surfaces ended_at too.
	rr = doRequest(t, routes, "GET", "/api/ai/events?camera_id=cam-1&asc=true&limit=10", nil, "admin", "p")
	require.Equal(t, http.StatusOK, rr.Code)
	var list struct {
		Events []struct {
			ID      int64  `json:"id"`
			EndedAt string `json:"ended_at"`
		} `json:"events"`
	}
	parseJSON(t, rr, &list)
	require.Len(t, list.Events, 2)
	require.Equal(t, "2026-12-08T02:01:00Z", list.Events[0].EndedAt)
}

func TestAI_EndEvent_Errors(t *testing.T) {
	t.Parallel()
	h, routes := aiTestHandler(t, "admin", "p", "vision")
	id := createAIEvent(t, routes, map[string]interface{}{
		"camera_id": "cam-1", "event_type": "motion", "started_at": "2026-12-08T02:00:00Z",
	})
	path := fmt.Sprintf("/api/ai/events/%d/end", id)

	rr := doRequest(t, routes, "POST", "/api/ai/events/999999/end", nil, "admin", "p")
	require.Equal(t, http.StatusNotFound, rr.Code)
	rr = doRequest(t, routes, "POST", "/api/ai/events/abc/end", nil, "admin", "p")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, routes, "POST", path, bytes.NewBufferString(`{bad`), "admin", "p")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, routes, "POST", path, bytes.NewBufferString(`{"ended_at":"later"}`), "admin", "p")
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, routes, "POST", path, bytes.NewBufferString(`{"ended_at":"2026-12-08T01:59:59Z"}`), "admin", "p")
	require.Equal(t, http.StatusBadRequest, rr.Code, "end before start must be rejected")

	// Without an API key (user BasicAuth only) the write is refused.
	rr = doRequest(t, h.Routes(), "POST", path, nil, "admin", "wrong")
	require.Equal(t, http.StatusUnauthorized, rr.Code)
}
