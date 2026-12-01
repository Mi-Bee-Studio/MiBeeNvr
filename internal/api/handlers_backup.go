package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/backup"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// handleBackupExport streams a transaction-consistent bundle (#1216).
// include_secrets=1 keeps the raw YAML; the default redacts credentials.
//
// GET /api/backup[?include_secrets=1]
func (h *Handler) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	name := fmt.Sprintf("mibee-nvr-backup-%s.tar.gz", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	include := r.URL.Query().Get("include_secrets") == "1"
	if _, err := backup.ExportTo(r.Context(), w, h.db.Path(), h.configPath, diagAppVersion(), include); err != nil {
		// Headers are already sent; the client sees a truncated archive and a
		// logged error rather than a misleading 200 JSON body.
		logger.Error("backup export failed", "error", err)
		return
	}
	logger.Info("backup exported", "secrets", include)
}

// handleBackupRestore validates an uploaded bundle and stages it for the next
// start. Nothing live is replaced, so a failed restore cannot corrupt a running
// installation.
//
// POST /api/backup/restore (multipart, field "backup")
func (h *Handler) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, backup.MaxDBBytes+64<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	file, _, err := r.FormFile("backup")
	if err != nil {
		WriteError(w, http.StatusBadRequest, "missing backup file field")
		return
	}
	defer file.Close()

	dataDir := backup.ResolveDataDir(h.configPath)
	result, err := backup.Stage(r.Context(), file, dataDir, h.db.Path(), h.configPath, storage.CurrentSchemaVersion())
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	logger.Warn("backup staged; restart required",
		"created_at", result.Manifest.CreatedAt,
		"db_schema", result.Manifest.DBSchemaVersion,
		"config_skipped", result.ConfigSkipped)
	writeJSON(w, http.StatusOK, map[string]any{
		"restart_required": true,
		"config_skipped":   result.ConfigSkipped,
		"manifest":         result.Manifest,
	})
}
