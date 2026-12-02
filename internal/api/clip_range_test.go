package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildClipParts(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	recs := []recordingSpan{
		{ID: "r1", Path: "/a.mp4", Start: base, Duration: 30 * time.Second},
		{ID: "r2", Path: "/b.mp4", Start: base.Add(30 * time.Second), Duration: 30 * time.Second},
		{ID: "r3", Path: "/c.mp4", Start: base.Add(120 * time.Second), Duration: 30 * time.Second},
	}
	parts, first, err := buildClipParts(recs, base.Add(15*time.Second), base.Add(45*time.Second))
	require.NoError(t, err)
	require.Equal(t, "r1", first)
	require.Len(t, parts, 2)
	assert.Equal(t, 15*time.Second, parts[0].Start)
	assert.Equal(t, 30*time.Second, parts[0].End)
	assert.Equal(t, time.Duration(0), parts[1].Start, "later parts start at 0 to keep the reference chain")
	assert.Equal(t, 15*time.Second, parts[1].End)

	parts, _, err = buildClipParts(recs, base.Add(40*time.Second), base.Add(130*time.Second))
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.Equal(t, "/b.mp4", parts[0].Path)
	assert.Equal(t, "/c.mp4", parts[1].Path)

	_, _, err = buildClipParts(recs, base.Add(60*time.Second), base.Add(110*time.Second))
	require.Error(t, err, "a range fully inside a gap has no recordings")
}

func TestCreateClipRangeValidation(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	h := TestHandler(db, store)
	h.SetClipService(NewClipService(db, t.TempDir(), time.Hour))

	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/clips",
		strings.NewReader(`{"camera_id":"cam-1","start_at":"2026-12-02T10:00:00Z"}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/clips",
		strings.NewReader(`{"camera_id":"cam-1","start_at":"not-a-time","end_at":"2026-12-02T10:05:00Z"}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/clips",
		strings.NewReader(`{"camera_id":"cam-1","start_at":"2026-12-02T10:06:00Z","end_at":"2026-12-02T10:05:00Z"}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)
}
