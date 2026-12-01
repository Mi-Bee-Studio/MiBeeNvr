package api

import (
	"net/http"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/resource"
)

// resourceReportFn is replaced at startup with a plan computed once from the
// live probe, the config file and NVR_RESOURCE_TIER (#1221). Keeping it a seam
// lets tests serve a deterministic report without /proc.
var resourceReportFn = func() resource.Report {
	return resource.BuildReport(resource.ReadProbe(), "", "")
}

// SetResourceReport installs the startup report. nil restores the live probe.
func SetResourceReport(fn func() resource.Report) {
	if fn == nil {
		resourceReportFn = func() resource.Report {
			return resource.BuildReport(resource.ReadProbe(), "", "")
		}
		return
	}
	resourceReportFn = fn
}

// handleSystemResources exposes the active budget: which tier, why, and the
// numbers every consumer received at startup.
func (h *Handler) handleSystemResources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, resourceReportFn())
}
