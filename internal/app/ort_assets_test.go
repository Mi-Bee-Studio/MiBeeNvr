package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServeOrtAssetFromDataDir(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ort"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ort", "ort-wasm-simd-threaded.jsep.wasm"), []byte("wasm"), 0o644))

	rr := httptest.NewRecorder()
	ok := serveOrtAsset(rr, httptest.NewRequest(http.MethodGet, "/ort/ort-wasm-simd-threaded.jsep.wasm", nil), dir, "/ort/ort-wasm-simd-threaded.jsep.wasm")
	require.True(t, ok)
	assert.Equal(t, 200, rr.Code)
	assert.Equal(t, "application/wasm", rr.Header().Get("Content-Type"))
	assert.Equal(t, "wasm", rr.Body.String())
}

func TestServeOrtAssetMissFallsBack(t *testing.T) {
	dir := t.TempDir()
	rr := httptest.NewRecorder()
	ok := serveOrtAsset(rr, httptest.NewRequest(http.MethodGet, "/ort/missing.wasm", nil), dir, "/ort/missing.wasm")
	assert.False(t, ok, "missing file must fall through to the embedded static server")
}

func TestServeOrtAssetRejectsTraversalAndUnknownTypes(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"/ort/../secret.wasm", "/ort/notes.txt"} {
		rr := httptest.NewRecorder()
		assert.False(t, serveOrtAsset(rr, httptest.NewRequest(http.MethodGet, p, nil), dir, p), p)
	}
}
