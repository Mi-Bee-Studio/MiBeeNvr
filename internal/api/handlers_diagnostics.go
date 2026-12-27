package api

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/diagnostics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/resource"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/ui"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/update"
)

// processStartedAt approximates the boot time for the bundle's uptime field.
// The API package is initialised at process start, so this is close enough for
// support triage (no need to plumb the real start time through every layer).
var processStartedAt = time.Now()

// handleDiagnosticsBundle streams a support bundle that is safe to publish
// (#1224). Everything inside is counts, versions and redacted text; see
// internal/diagnostics for the exact policy.
//
// GET /api/diagnostics/bundle (authenticated)
func (h *Handler) handleDiagnosticsBundle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	probe := resource.ReadProbe()

	var diskTotal, diskUsed int64
	if h.store != nil {
		if total, used, err := h.store.GetDiskUsage(); err == nil {
			diskTotal, diskUsed = total, used
		}
	}

	in := diagnostics.Input{
		AppVersion:    diagAppVersion(),
		SPABuild:      ui.SPABuildInfo(),
		Deployment:    update.Deployment(),
		StartedAt:     processStartedAt,
		DiskTotal:     uint64(max(diskTotal, 0)),
		DiskUsed:      uint64(max(diskUsed, 0)),
		MemTotal:      probe.MemTotal,
		MemAvail:      probe.MemAvailable,
		CgroupLimit:   probe.CgroupLimit,
		CPUCores:      probe.CPUCores,
		DBPath:        h.dbPathForDiagnostics(),
		DBCounts:      h.diagnosticsCounts(ctx),
		ConfigSummary: h.diagnosticsConfigSummary(),
	}

	in.ExtraFiles = h.p2pDiagnosticFiles()
	files, err := diagnostics.Collect(time.Now(), in)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "build diagnostics bundle: "+err.Error())
		return
	}

	name := fmt.Sprintf("mibee-nvr-diag-%s.zip", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	zw := zip.NewWriter(w)
	for _, f := range files {
		fw, err := zw.Create(f.Name)
		if err != nil {
			logger.Warn("diagnostics: zip entry failed", "file", f.Name, "error", err)
			break
		}
		if _, err := fw.Write(f.Data); err != nil {
			logger.Warn("diagnostics: zip write failed", "file", f.Name, "error", err)
			break
		}
	}
	if err := zw.Close(); err != nil {
		logger.Warn("diagnostics: zip finalize failed", "error", err)
	}
}

func diagAppVersion() string {
	if updateChecker == nil {
		return ""
	}
	return updateChecker.Status().Current
}

func (h *Handler) dbPathForDiagnostics() string {
	if h.db == nil {
		return ""
	}
	return h.db.Path()
}

// diagnosticsCounts reads a handful of aggregate counts. Individual failures
// are skipped rather than failing the bundle: an older schema without one
// table should still produce a useful report.
func (h *Handler) diagnosticsCounts(ctx context.Context) map[string]int64 {
	out := map[string]int64{}
	if h.db == nil {
		return out
	}
	queries := []struct {
		name string
		sql  string
	}{
		{"cameras", "SELECT COUNT(*) FROM cameras"},
		{"cameras_archived", "SELECT COUNT(*) FROM cameras WHERE archived = 1"},
		{"recordings", "SELECT COUNT(*) FROM recordings"},
		{"ai_events", "SELECT COUNT(*) FROM ai_events"},
		{"timelapse_merges", "SELECT COUNT(*) FROM timelapse_merges"},
	}
	for _, q := range queries {
		var n int64
		if err := h.db.DB().QueryRowContext(ctx, q.sql).Scan(&n); err == nil {
			out[q.name] = n
		}
	}
	return out
}

// diagnosticsConfigSummary deliberately contains no camera names, URLs,
// credentials or paths. Redact runs over it again before it is written.
func (h *Handler) diagnosticsConfigSummary() map[string]any {
	if h.config == nil {
		return map[string]any{}
	}
	cfg := h.config

	protocols := map[string]int{}
	recordingEnabled := 0
	for i := range cfg.Cameras {
		cam := &cfg.Cameras[i]
		if cam.Protocol != "" {
			protocols[cam.Protocol]++
		}
		if cam.RecordingEnabled != nil && *cam.RecordingEnabled {
			recordingEnabled++
		}
	}

	boolOr := func(p *bool) bool { return p != nil && *p }

	return map[string]any{
		"cameras_total":             len(cfg.Cameras),
		"cameras_by_protocol":       protocols,
		"cameras_recording":         recordingEnabled,
		"cleanup_retention_days":    cfg.Cleanup.RetentionDays,
		"disk_threshold_percent":    cfg.Cleanup.DiskThresholdPercent,
		"hls_max_streams":           cfg.HLS.MaxStreams,
		"storage_durability":        cfg.Storage.Durability,
		"rtsp_output_enabled":       boolOr(cfg.Server.RTSP.Enabled),
		"ftp_enabled":               boolOr(cfg.FTP.Enabled),
		"srt_enabled":               boolOr(cfg.SRT.Enabled),
		"rtmp_enabled":              boolOr(cfg.RTMP.Enabled),
		"io_budget_bytes_per_sec":   cfg.IO.BudgetBytesPerSec,
		"memory_soft_limit_bytes":   cfg.Memory.SoftLimitBytes,
		"memory_disable_auto_limit": cfg.Memory.DisableAutoLimit,
	}
}

// p2pDiagnosticFiles returns the remote-access troubleshooting section:
// heartbeat/per-account quality series, authoritative binding mirror and link
// events. No credentials, server URLs, peer addresses or commercial data.
func (h *Handler) p2pDiagnosticFiles() []diagnostics.File {
	m := h.bindingMirrorSnapshot()
	p2pMetrics.mu.Lock()
	hb := append([]p2pHeartbeatSample{}, p2pMetrics.heartbeat...)
	accounts := make([]p2pAccountMetrics, 0, len(p2pMetrics.accounts))
	for _, a := range p2pMetrics.accounts {
		accounts = append(accounts, *a)
	}
	p2pMetrics.mu.Unlock()
	doc := map[string]any{
		"enabled":   h.config != nil && h.config.P2P.Enabled,
		"bound":     m.BoundCount,
		"quota":     m.Quota,
		"bindings":  m.Bindings,
		"heartbeat": hb,
		"accounts":  accounts,
		"events":    h.p2pLinkEvents(),
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil
	}
	return []diagnostics.File{{Name: "p2p-remote-metrics.json", Data: append(raw, '\n')}}
}
