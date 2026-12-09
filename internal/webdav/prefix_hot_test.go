package webdav

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/require"
)

func TestValidatePathPrefix(t *testing.T) {
	got, err := ValidatePathPrefix("/files/")
	require.NoError(t, err)
	require.Equal(t, "/files", got)

	for _, bad := range []string{"", "dav", "/", "/api", "/api/v1", "/metrics", "/debug/pprof", "/assets/x", "/ort", "/uploads"} {
		_, err := ValidatePathPrefix(bad)
		require.Error(t, err, "expected error for %q", bad)
	}
}

func TestServerSetPrefixHotSwap(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "hello.txt"), []byte("ok"), 0o644))
	store, err := storage.NewManager(root)
	require.NoError(t, err)

	srv := NewServer(store, "/dav", nil, nil, false)
	h := srv.Handler()

	require.True(t, srv.MatchesPath("/dav"))
	require.True(t, srv.MatchesPath("/dav/hello.txt"))
	require.False(t, srv.MatchesPath("/dav2/hello.txt"))

	// Initial prefix serves file.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dav/hello.txt", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "ok", w.Body.String())

	// Hot-swap prefix: old stops matching, new immediately serves the file.
	srv.SetPrefix("/files")
	require.False(t, srv.MatchesPath("/dav/hello.txt"))
	require.True(t, srv.MatchesPath("/files/hello.txt"))

	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/files/hello.txt", nil))
	require.Equal(t, http.StatusOK, w2.Code)
	require.Equal(t, "ok", w2.Body.String())
}
