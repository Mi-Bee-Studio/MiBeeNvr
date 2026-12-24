package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupExportStreamsValidBundle(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/backup", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/gzip", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Header().Get("Content-Disposition"), "mibee-nvr-backup-")

	gz, err := gzip.NewReader(bytes.NewReader(rr.Body.Bytes()))
	require.NoError(t, err)
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := map[string]bool{}
	var manifest map[string]any
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		seen[hdr.Name] = true
		if hdr.Name == "manifest.json" {
			raw, readErr := io.ReadAll(tr)
			require.NoError(t, readErr)
			require.NoError(t, json.Unmarshal(raw, &manifest))
		}
	}
	assert.True(t, seen["manifest.json"])
	assert.True(t, seen["mibee-nvr.db"])
	require.NotNil(t, manifest)
	assert.Equal(t, "mibee-backup/1", manifest["schema"])
	assert.Contains(t, manifest, "db_schema_version")
}

func TestBackupRestoreRejectsGarbage(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	h := TestHandler(db, store)

	body := &bytes.Buffer{}
	body.WriteString("this is not a tar.gz")
	rr := doRequest(t, h.Routes(), http.MethodPost, "/api/backup/restore", body, "multipart/form-data; boundary=x", "")
	// A malformed multipart body is a 400; a well-formed multipart with a
	// broken archive is covered by the backup package's Stage tests.
	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

// TestBackupRestoreSchedulesRestart pins the "apply and restart" path: a
// restore with ?restart=1 must report restart_scheduled and fire the injected
// restart trigger (main then shuts down gracefully and re-execs, applying the
// staged bundle at startup).
func TestBackupRestoreSchedulesRestart(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	cfgPath := filepath.Join(t.TempDir(), "mibee-nvr.yaml")
	h := NewHandler(db, store, noopAuthMW(), nil, nil, nil, cfgPath, nil, nil, nil, nil, nil, nil)

	// A real bundle exported by this instance is a valid restore payload.
	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/backup", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("backup", "backup.tar.gz")
	require.NoError(t, err)
	_, err = fw.Write(rr.Body.Bytes())
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	restarted := make(chan struct{}, 1)
	prev := getRestartFunc()
	SetRestartFunc(func() { restarted <- struct{}{} })
	t.Cleanup(func() { SetRestartFunc(prev) })

	// doRequest takes credentials, not a Content-Type; the multipart header
	// must ride the request explicitly.
	req := httptest.NewRequest(http.MethodPost, "/api/backup/restore?restart=1", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr = httptest.NewRecorder()
	h.Routes().ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	require.Equal(t, true, out["restart_scheduled"])

	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("restart trigger was not fired")
	}
}

func TestBackupScheduleStatus(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/backup/schedule", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	var st map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &st))
	assert.Equal(t, false, st["enabled"])
}
