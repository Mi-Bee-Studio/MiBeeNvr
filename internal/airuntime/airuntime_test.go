package airuntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withExpectations(t *testing.T, payload []byte) {
	t.Helper()
	oldSize, oldSHA := expectedSize, expectedSHA256
	sum := sha256.Sum256(payload)
	expectedSize = int64(len(payload))
	expectedSHA256 = hex.EncodeToString(sum[:])
	t.Cleanup(func() { expectedSize, expectedSHA256 = oldSize, oldSHA })
}

func TestCheckMissing(t *testing.T) {
	st := Check(t.TempDir())
	assert.False(t, st.Installed)
	assert.Equal(t, "missing", st.Source)
	assert.Equal(t, WasmFile, st.File)
	assert.Equal(t, WasmSize, st.ExpectedBytes)
}

func TestFetchInstallsVerifiedFile(t *testing.T) {
	payload := []byte("fake wasm payload")
	withExpectations(t, payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/"+WasmFile, r.URL.Path)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	st, err := Fetch(context.Background(), dir, srv.URL)
	require.NoError(t, err)
	assert.True(t, st.Installed)
	assert.Equal(t, int64(len(payload)), st.Bytes)
	assert.Equal(t, "data-dir", st.Source)

	got, err := os.ReadFile(Path(dir))
	require.NoError(t, err)
	assert.Equal(t, payload, got)
}

func TestFetchRejectsChecksumMismatchAndKeepsOldFile(t *testing.T) {
	good := []byte("good payload")
	withExpectations(t, good)

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(Dir(dir), 0o755))
	require.NoError(t, os.WriteFile(Path(dir), []byte("previous good file"), 0o644))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("tampered payload"))
	}))
	t.Cleanup(srv.Close)

	_, err := Fetch(context.Background(), dir, srv.URL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mismatch")

	got, readErr := os.ReadFile(Path(dir))
	require.NoError(t, readErr)
	assert.Equal(t, []byte("previous good file"), got, "a failed fetch must not clobber the installed file")

	entries, _ := os.ReadDir(Dir(dir))
	assert.Len(t, entries, 1, "temp file must be cleaned up")
}

func TestFetchRejectsWrongSize(t *testing.T) {
	payload := []byte("expected")
	withExpectations(t, payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("short"))
	}))
	t.Cleanup(srv.Close)

	_, err := Fetch(context.Background(), t.TempDir(), srv.URL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "size mismatch")
}

func TestFetchHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	_, err := Fetch(context.Background(), t.TempDir(), srv.URL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 404")
}

func TestFetchRequiresDataDir(t *testing.T) {
	_, err := Fetch(context.Background(), "  ", "")
	require.Error(t, err)
}

func TestPathLayout(t *testing.T) {
	assert.Equal(t, filepath.Join("/data", "ort", WasmFile), Path("/data"))
}
