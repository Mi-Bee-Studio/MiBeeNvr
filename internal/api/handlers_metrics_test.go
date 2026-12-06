package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMetricsEndpointAdminReadable: GET /api/metrics serves the shared
// registry in Prometheus text format (admin), viewers are rejected by the
// RBAC admin-read gate, and an unwired metrics pointer degrades to 503
// instead of a panic.
func TestMetricsEndpointAdminReadable(t *testing.T) {
	SetAPIMetrics(metrics.NewMetrics())
	t.Cleanup(func() { SetAPIMetrics(nil) })

	env := newUsersTestEnv(t, adminUsers())

	res := env.do(t, http.MethodGet, "/api/metrics", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	assert.Contains(t, res.Header().Get("Content-Type"), "text/plain")
	body := res.Body.String()
	assert.Contains(t, body, "# HELP")
	assert.Contains(t, body, "nvr_")

	// Viewer: admin-read surface → 403 (RBAC adminReadPrefixes).
	res = env.do(t, http.MethodGet, "/api/metrics", "", "family", "family-pass-123")
	require.Equal(t, http.StatusForbidden, res.Code)

	// Unwired metrics (e.g. a handler built before app wiring): 503.
	SetAPIMetrics(nil)
	res = env.do(t, http.MethodGet, "/api/metrics", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusServiceUnavailable, res.Code)
	assert.True(t, strings.HasPrefix(res.Body.String(), "metrics unavailable"))
}
