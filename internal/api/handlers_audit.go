package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/audioaudit"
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

// mergedAuditRow is the unified view over the persistent HTTP audit_log and
// the process-local audio-access audit ring (#63 item 5).
type mergedAuditRow struct {
	ID     int64  `json:"id,omitempty"`
	TS     string `json:"ts"`
	Actor  string `json:"actor"`
	Role   string `json:"role,omitempty"`
	Action string `json:"action"`
	Target string `json:"target,omitempty"`
	Result string `json:"result,omitempty"`
	IP     string `json:"ip,omitempty"`
	Source string `json:"source"` // "http" | "audio"
	Detail string `json:"detail,omitempty"`
}

// mergedAuditRows loads the filtered HTTP audit log plus the audio-access
// ring, newest first, capped to limit (<=0 means 500).
func mergedAuditRows(r *http.Request, db *storage.DB, f storage.AuditFilter, source string, limit int) ([]mergedAuditRow, error) {
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	rows := make([]mergedAuditRow, 0, limit+64)
	if source == "" || source == "all" || source == "http" {
		entries, err := db.ListAuditEntries(r.Context(), f)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			rows = append(rows, mergedAuditRow{
				ID: e.ID, TS: e.TS.UTC().Format(time.RFC3339),
				Actor: e.Actor, Role: e.Role, Action: e.Action,
				Target: e.Target, Result: e.Result, IP: e.IP,
				Source: "http", Detail: e.Detail,
			})
		}
	}
	if source == "" || source == "all" || source == "audio" {
		for _, a := range audioaudit.Recent(200) {
			if !f.From.IsZero() && a.At.Before(f.From) || !f.To.IsZero() && a.At.After(f.To) {
				continue
			}
			if f.Actor != "" || f.Action != "" || f.Result != "" {
				// HTTP-side text filters do not apply to device audio sessions.
				continue
			}
			target := a.Recording
			if target == "" {
				target = a.CameraID
			}
			rows = append(rows, mergedAuditRow{
				TS:     a.At.UTC().Format(time.RFC3339),
				Action: "audio:" + a.Kind,
				Target: target,
				Result: "success",
				IP:     a.Remote,
				Source: "audio",
				Detail: fmt.Sprintf("camera=%s bytes=%d duration_s=%.1f ua=%s", a.CameraID, a.Bytes, a.DurationS, a.UA),
			})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].TS > rows[j].TS })
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// handleListAudit returns newest-first HTTP + audio-access audit entries
// (admin surface).
//
// GET /api/audit?from=&to=&actor=&action=&result=&source=&limit=
func (h *Handler) handleListAudit(w http.ResponseWriter, r *http.Request) {
	f := parseAuditFilter(r)
	limit := f.Limit
	entries, err := mergedAuditRows(r, h.db, f, r.URL.Query().Get("source"), limit)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "list audit: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "count": len(entries)})
}

// handleAuditCSV exports the same filtered merged view as CSV.
//
// GET /api/audit/export.csv?from=&to=&actor=&action=&result=&source=&limit=
func (h *Handler) handleAuditCSV(w http.ResponseWriter, r *http.Request) {
	f := parseAuditFilter(r)
	entries, err := mergedAuditRows(r, h.db, f, r.URL.Query().Get("source"), f.Limit)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "list audit: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "mibee-nvr-audit-"+time.Now().Format("20060102-150405")+".csv"))
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "ts", "source", "actor", "role", "action", "target", "result", "ip", "detail"})
	for _, e := range entries {
		_ = cw.Write([]string{
			strconv.FormatInt(e.ID, 10),
			e.TS, e.Source,
			e.Actor, e.Role, e.Action, e.Target, e.Result, e.IP, e.Detail,
		})
	}
	cw.Flush()
}
