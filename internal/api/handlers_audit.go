package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/audit"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

var (
	auditMu     sync.RWMutex
	auditLogger *audit.Logger
)

// SetAuditLogger installs the process-wide audit writer (nil disables audit).
func SetAuditLogger(l *audit.Logger) {
	auditMu.Lock()
	auditLogger = l
	auditMu.Unlock()
}

// StopAuditLogger stops the writer and detaches it.
func StopAuditLogger() {
	auditMu.Lock()
	l := auditLogger
	auditLogger = nil
	auditMu.Unlock()
	l.Stop()
}

// AuditMiddleware returns the audit middleware when a logger is installed.
func AuditMiddleware() func(http.Handler) http.Handler {
	auditMu.RLock()
	l := auditLogger
	auditMu.RUnlock()
	if l == nil {
		return nil
	}
	return l.Middleware
}

// parseAuditFilter reads the shared query parameters.
func parseAuditFilter(r *http.Request) storage.AuditFilter {
	f := storage.AuditFilter{
		Actor:  r.URL.Query().Get("actor"),
		Action: r.URL.Query().Get("action"),
		Result: r.URL.Query().Get("result"),
	}
	if v := r.URL.Query().Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = t
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.To = t
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Limit = n
		}
	}
	return f
}

// handleListAudit returns newest-first audit entries (admin surface).
//
// GET /api/audit?from=&to=&actor=&action=&limit=
func (h *Handler) handleListAudit(w http.ResponseWriter, r *http.Request) {
	entries, err := h.db.ListAuditEntries(r.Context(), parseAuditFilter(r))
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "list audit: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "count": len(entries)})
}

// handleAuditCSV exports the same filtered view as CSV.
//
// GET /api/audit/export.csv?from=&to=&actor=&action=&limit=
func (h *Handler) handleAuditCSV(w http.ResponseWriter, r *http.Request) {
	f := parseAuditFilter(r)
	if f.Limit <= 0 || f.Limit > 5000 {
		f.Limit = 5000
	}
	entries, err := h.db.ListAuditEntries(r.Context(), f)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "list audit: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "mibee-nvr-audit-"+time.Now().Format("20060102-150405")+".csv"))
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "ts", "actor", "role", "action", "target", "result", "ip"})
	for _, e := range entries {
		_ = cw.Write([]string{
			strconv.FormatInt(e.ID, 10),
			e.TS.UTC().Format(time.RFC3339),
			e.Actor, e.Role, e.Action, e.Target, e.Result, e.IP,
		})
	}
	cw.Flush()
}
