package api

import (
	"net/http"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// handleCredProbeStatus exposes confirmed weak-default credentials for UI
// highlighting and one-click remediation (#63). Admin-only via RBAC.
//
// GET /api/credprobe/status
func (h *Handler) handleCredProbeStatus(w http.ResponseWriter, r *http.Request) {
	findings, err := h.db.ListWeakCredentialCameras(r.Context())
	if err != nil {
		logger.Error("list weak credentials failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to list credential findings")
		return
	}
	if findings == nil {
		findings = []storage.WeakCredential{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": findings})
}
