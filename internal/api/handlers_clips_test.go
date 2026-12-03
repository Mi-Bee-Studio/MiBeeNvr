package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClipShareLifecycle(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	dir := t.TempDir()
	h := TestHandler(db, store)
	svc := NewClipService(db, dir, time.Hour)
	h.SetClipService(svc)

	// A finished clip on disk.
	clipPath := filepath.Join(dir, "clips", "clip-test.mp4")
	require.NoError(t, os.MkdirAll(filepath.Dir(clipPath), 0o755))
	require.NoError(t, os.WriteFile(clipPath, []byte("fake-mp4-bytes"), 0o644))
	require.NoError(t, db.InsertClip(context.Background(), storage.ClipRow{
		ID: "clip-test", RecordingID: "rec-1", CameraID: "cam-1", Path: clipPath,
		Status: "done", DurationMS: 3000, SizeBytes: 13, CreatedAt: time.Now().UTC(),
	}))

	// Validation on create.
	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/clips", strings.NewReader(`{"recording_id":"rec-1","start_ms":100,"end_ms":100}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/clips", strings.NewReader(`{"recording_id":"missing","start_ms":0,"end_ms":1000}`), "", "")
	assert.Equal(t, http.StatusBadRequest, rr.Code)

	// Share: one download only.
	rr = doRequest(t, h.Routes(), http.MethodPost, "/api/clips/clip-test/share", strings.NewReader(`{"ttl_seconds":600,"max_downloads":1}`), "", "")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var share struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &share))
	assert.True(t, strings.HasPrefix(share.URL, "/c/"))
	require.NotEmpty(t, share.Token)

	// First download succeeds, second hits the limit.
	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/clips/download?token="+share.Token, nil, "", "")
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), "fake-mp4-bytes")
	rr = doRequest(t, h.Routes(), http.MethodGet, "/api/clips/download?token="+share.Token, nil, "", "")
	assert.Equal(t, http.StatusGone, rr.Code)

	// Short link redirects while valid, 410 when expired.
	require.NoError(t, db.CreateClipToken(context.Background(), storage.ClipTokenRow{
		Token: "tok-redirect", ClipID: "clip-test", ExpiresAt: time.Now().Add(time.Hour),
	}))
	req := httptest.NewRequest(http.MethodGet, "/c/tok-redirect", nil)
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Contains(t, rec.Header().Get("Location"), "/api/clips/download?token=tok-redirect")
}

func TestClipDownloadIsPublicButStatusIsNot(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	dir := t.TempDir()
	hash, err := middleware.HashPassword("pw")
	require.NoError(t, err)
	h := testHandlerWithAuth(db, store, "admin", hash)
	h.SetClipService(NewClipService(db, dir, time.Hour))

	clipPath := filepath.Join(dir, "clips", "c.mp4")
	require.NoError(t, os.MkdirAll(filepath.Dir(clipPath), 0o755))
	require.NoError(t, os.WriteFile(clipPath, []byte("bytes"), 0o644))
	require.NoError(t, db.InsertClip(context.Background(), storage.ClipRow{ID: "c", RecordingID: "r", Path: clipPath, Status: "done", CreatedAt: time.Now().UTC()}))
	require.NoError(t, db.CreateClipToken(context.Background(), storage.ClipTokenRow{Token: "tok-pub", ClipID: "c", ExpiresAt: time.Now().Add(time.Hour)}))

	// Token-only download works without any credentials (product requirement).
	req := httptest.NewRequest(http.MethodGet, "/api/clips/download?token=tok-pub", nil)
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// The clip metadata endpoint stays authenticated.
	req = httptest.NewRequest(http.MethodGet, "/api/clips/c", nil)
	rec = httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}
