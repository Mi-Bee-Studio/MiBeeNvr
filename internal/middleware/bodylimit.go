package middleware

import (
	"net/http"
	"strings"
)

// defaultMaxBodyBytes caps request bodies for every handler that doesn't
// opt out. JSON request payloads are tiny (settings, camera forms, PTZ
// commands); without a floor, any holder of a credential (or a leaked
// token/API key) could stream an unbounded body and pressure memory.
// Large-upload endpoints self-cap with their own, bigger limits — they are
// exempt here so their documented cap stays authoritative.
const defaultMaxBodyBytes int64 = 10 << 20 // 10 MB

// bodyLimitExemptPaths lists prefixes whose handlers apply their own larger
// http.MaxBytesReader (backup bundle restore ≈ 2GB, GB28181 snapshot frames
// 8MB). Everything else takes the default cap.
var bodyLimitExemptPaths = []string{
	"/api/backup/restore",
	"/api/gb28181/snapshot/upload",
}

func bodyLimitExempt(path string) bool {
	for _, p := range bodyLimitExemptPaths {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// BodyLimitMiddleware wraps every request body in http.MaxBytesReader with
// the default cap unless the path is exempt. Handlers reading oversized
// bodies get a decode error from the wrapped reader and answer 4xx through
// their existing error paths — no per-handler changes needed.
func BodyLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && !bodyLimitExempt(r.URL.Path) {
			r.Body = http.MaxBytesReader(w, r.Body, defaultMaxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}
