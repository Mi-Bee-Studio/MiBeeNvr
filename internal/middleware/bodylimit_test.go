package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBodyLimitCapsOversizedBody(t *testing.T) {
	handler := BodyLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 64<<10)
		total := 0
		for {
			n, err := r.Body.Read(buf)
			total += n
			if err != nil {
				break
			}
		}
		// The cap trips mid-read: the handler saw the first 10MB and then
		// the wrapped reader errored out — never the full 12MB.
		require.Less(t, int64(total), int64(12<<20))
		require.Equal(t, int64(10<<20), int64(total))
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/cameras", strings.NewReader(strings.Repeat("x", 12<<20)))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
}

func TestBodyLimitExemptsUploadPaths(t *testing.T) {
	handler := BodyLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A full read must succeed past the default cap on exempt paths —
		// their handlers apply their own larger limits.
		buf := make([]byte, 64<<10)
		total := 0
		for {
			n, err := r.Body.Read(buf)
			total += n
			if err != nil {
				break
			}
		}
		require.Equal(t, 11<<20, total)
		w.WriteHeader(http.StatusOK)
	}))
	for _, path := range bodyLimitExemptPaths {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("x", 11<<20)))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
	}
}

func TestBodyLimitExemptMatching(t *testing.T) {
	require.True(t, bodyLimitExempt("/api/backup/restore"))
	require.True(t, bodyLimitExempt("/api/gb28181/snapshot/upload"))
	require.False(t, bodyLimitExempt("/api/cameras"))
	require.False(t, bodyLimitExempt("/api/backup/list"))
}
