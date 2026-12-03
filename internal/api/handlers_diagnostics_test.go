package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiagnosticsBundleIsSafeZip(t *testing.T) {
	db, store := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	h := TestHandler(db, store)

	rr := doRequest(t, h.Routes(), http.MethodGet, "/api/diagnostics/bundle", nil, "", "")
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/zip", rr.Header().Get("Content-Type"))
	assert.Contains(t, rr.Header().Get("Content-Disposition"), "mibee-nvr-diag-")

	body := rr.Body.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	require.NoError(t, err)

	got := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		got[f.Name] = data
	}
	for _, want := range []string{"manifest.json", "system.json", "database.json", "config-summary.json", "README.txt"} {
		assert.Contains(t, got, want)
	}

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(got["manifest.json"], &manifest))
	assert.Equal(t, "mibee-diag/1", manifest["schema"])
	assert.Contains(t, manifest, "uptime_seconds")
	assert.Contains(t, manifest, "spa_build")

	var dbDoc map[string]any
	require.NoError(t, json.Unmarshal(got["database.json"], &dbDoc))
	assert.Contains(t, dbDoc, "counts")
	assert.Contains(t, dbDoc, "file_bytes")

	// The bundle must not contain anything that looks like a credential or an
	// address, even though this test's DB holds camera rows.
	all := string(body)
	for _, forbidden := range []string{"password", "mbv_", "mbs_", "ENC:"} {
		assert.NotContains(t, all, forbidden)
	}
}
