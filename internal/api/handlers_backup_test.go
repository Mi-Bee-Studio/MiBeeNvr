package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"testing"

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
