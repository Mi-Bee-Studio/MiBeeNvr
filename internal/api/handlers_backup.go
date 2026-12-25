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

// handleBackupScheduleStatus reports the configured automatic backup schedule
// and the last run result (#63). Admin-only via the /api/backup RBAC prefix.
//
// GET /api/backup/schedule
func (h *Handler) handleBackupScheduleStatus(w http.ResponseWriter, _ *http.Request) {
	if h.backupSched != nil {
		writeJSON(w, http.StatusOK, h.backupSched.Status())
		return
	}
	var st backup.Status
	if h.config != nil {
		st = backup.StatusFromConfig(h.config.BackupSchedule)
	}
	writeJSON(w, http.StatusOK, st)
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
	// ?restart=1 applies the staged bundle immediately: a graceful restart
	// installs it at the next start (main's ApplyPending runs before config/DB
	// open). The trigger tears down this very server, so fire it from a
	// background goroutine after the response has been written.
	restartScheduled := false
	if v := r.URL.Query().Get("restart"); v == "1" || v == "true" {
		if f := getRestartFunc(); f != nil {
			restartScheduled = true
			go func() {
				time.Sleep(750 * time.Millisecond)
				f()
			}()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"restart_required":  true,
		"restart_scheduled": restartScheduled,
		"config_skipped":    result.ConfigSkipped,
		"manifest":          result.Manifest,
	})
}
