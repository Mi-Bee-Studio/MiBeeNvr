package api

import (
	"net/http"
	"path/filepath"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/airuntime"
)

// aiRuntimeDataDir is the data volume that owns sidecar assets: the directory
// holding mibee-nvr.db (data dir in Docker, /mnt/data/nvr on bare metal).
func (h *Handler) aiRuntimeDataDir() string {
	if h.db == nil {
		return ""
	}
	p := h.db.Path()
	if p == "" {
		return ""
	}
	return filepath.Dir(p)
}

// handleAIRuntimeStatus reports whether the on-demand ORT wasm is installed
// (#1220). The browser uses this to explain why AI detection cannot start.
//
// GET /api/ai/runtime
func (h *Handler) handleAIRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, airuntime.Check(h.aiRuntimeDataDir()))
}

// handleAIRuntimeDownload fetches the pinned ORT wasm into the data directory,
// verifying size and SHA-256 before installing it. Body is small; the download
// itself is bounded by airuntime's HTTP client.
//
// POST /api/ai/runtime/download
func (h *Handler) handleAIRuntimeDownload(w http.ResponseWriter, r *http.Request) {
	st, err := airuntime.Fetch(r.Context(), h.aiRuntimeDataDir(), airuntime.BaseURLFromEnv())
	if err != nil {
		WriteError(w, http.StatusBadGateway, "download AI runtime: "+err.Error())
		return
	}
	logger.Info("AI runtime installed", "bytes", st.Bytes, "version", st.Version)
	writeJSON(w, http.StatusOK, st)
}
