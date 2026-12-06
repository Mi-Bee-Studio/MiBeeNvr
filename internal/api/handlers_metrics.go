package api

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// GET /api/metrics serves the shared in-process Prometheus registry in text
// exposition format — the scrape endpoint the docs have always referenced
// (features.md: "300+ 指标族，/api/metrics 抓取") that never actually existed.
// Admin-readable (RBAC adminReadPrefixes): metric families carry camera IDs
// and operational internals. OTLP push (observability config) stays the
// remote-observability path; this endpoint is for local scrapers.
func (h *Handler) handlePrometheusMetrics(w http.ResponseWriter, r *http.Request) {
	m := currentAPIMetrics()
	if m == nil || m.Registry == nil {
		http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		return
	}
	promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}).ServeHTTP(w, r)
}
