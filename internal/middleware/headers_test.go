package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCOOPHeaders(t *testing.T) {
	t.Parallel()

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("no TLS", func(t *testing.T) {
		t.Parallel()
		handler := COOPHeaders(inner)
		req := httptest.NewRequest(http.MethodGet, "/", nil) // r.TLS == nil
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		for _, h := range []string{"Cross-Origin-Opener-Policy", "Cross-Origin-Embedder-Policy"} {
			if v := w.Header().Get(h); v != "" {
				t.Errorf("%s should not be set without TLS, got %q", h, v)
			}
		}
	})

	t.Run("with TLS", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewTLSServer(COOPHeaders(inner))
		defer srv.Close()
		cli := srv.Client()
		resp, err := cli.Get(srv.URL)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		defer resp.Body.Close()

		tests := []struct{ header, want string }{
			{"Cross-Origin-Opener-Policy", "same-origin"},
			{"Cross-Origin-Embedder-Policy", "require-corp"},
		}
		for _, tt := range tests {
			got := resp.Header.Get(tt.header)
			if got != tt.want {
				t.Errorf("%s = %q, want %q", tt.header, got, tt.want)
			}
		}
	})
}

// /api responses must be uncacheable: the camera-list ETag only covers
// count/ID/status/lastSeen, so a heuristically cached list body survives
// config edits and feeds stale values back to the UI (edited checkboxes
// "reverting" when the edit form reopened). Non-API paths (SPA shell,
// assets) keep their own caching semantics.
func TestNoStoreAPIHeaders(t *testing.T) {
	cases := []struct {
		path   string
		expect bool
	}{
		{"/api/cameras", true},
		{"/api/cameras/cam-1", true},
		{"/api/health", true},
		{"/", false},
		{"/assets/index.js", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			h := NoStoreAPIHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			got := rec.Header().Get("Cache-Control")
			if tc.expect && got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
			if !tc.expect && got != "" {
				t.Fatalf("Cache-Control = %q, want empty for non-API path", got)
			}
		})
	}
}
