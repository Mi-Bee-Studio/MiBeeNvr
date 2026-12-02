package api

import (
	"encoding/json"
	"net/http"
	"runtime"
	"sort"
	"sync"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// rumStats keeps the anonymous front-end telemetry counters (#1233). It is
// deliberately tiny: the UI only needs "how often did playback degrade", and
// Prometheus scraping is not required for the panel to work.
type rumStats struct {
	mu     sync.Mutex
	counts map[string]int64
	sums   map[string]int64 // milliseconds, for events that carry value_ms
	total  int64
}

func newRUMStats() *rumStats {
	return &rumStats{counts: map[string]int64{}, sums: map[string]int64{}}
}

func (r *rumStats) add(kind string, valueMS int) {
	r.mu.Lock()
	r.counts[kind]++
	r.sums[kind] += int64(valueMS)
	r.total++
	r.mu.Unlock()
}

func (r *rumStats) snapshot() (map[string]int64, int64, map[string]float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int64, len(r.counts))
	for k, v := range r.counts {
		out[k] = v
	}
	avg := make(map[string]float64, len(r.sums))
	for k, sum := range r.sums {
		if sum > 0 && out[k] > 0 {
			avg[k] = float64(sum) / float64(out[k])
		}
	}
	return out, r.total, avg
}

var rumKinds = map[string]bool{
	"first_frame": true, "stall": true, "protocol_fallback": true,
	"decode_degrade": true, "long_task": true,
}

// handleRUM ingests a batch of anonymous playback events. No camera IDs, IPs
// or segment contents are accepted — only event kind, protocol and a duration.
func (h *Handler) handleRUM(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Events []struct {
			Type     string `json:"type"`
			Protocol string `json:"protocol"`
			ValueMS  int    `json:"value_ms"`
		} `json:"events"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(req.Events) == 0 || len(req.Events) > 50 {
		WriteError(w, http.StatusBadRequest, "events must contain 1..50 entries")
		return
	}
	accepted := 0
	for _, ev := range req.Events {
		if !rumKinds[ev.Type] {
			continue
		}
		kind := ev.Type
		if ev.Protocol != "" {
			kind += ":" + ev.Protocol
		}
		h.rum.add(kind, ev.ValueMS)
		accepted++
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"accepted": accepted})
}

// systemHealthPanel aggregates the read-only data the "system health" card
// shows (#1233): tier/budget, process, disk, cameras and RUM counters. All
// values come from cheap sources — no heavy queries.
func (h *Handler) handleSystemHealthPanel(w http.ResponseWriter, r *http.Request) {
	report := resourceReportFn()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var free, total int64
	root := ""
	if h.config != nil {
		root = h.config.Storage.RootDir
	}
	free, total = diskFree(root)

	cameras := map[string]int{}
	totalCams := 0
	if h.camMgr != nil {
		for _, st := range h.camMgr.Status() {
			cameras[string(st)]++
			totalCams++
		}
	}
	// Include cameras that exist in config but have no recorder (stopped).
	if h.config != nil && totalCams < len(h.config.Cameras) {
		cameras[string(model.StatusStopped)] += len(h.config.Cameras) - totalCams
		totalCams = len(h.config.Cameras)
	}

	rum, rumTotal, rumAvg := h.rum.snapshot()
	rumKeys := make([]string, 0, len(rum))
	for k := range rum {
		rumKeys = append(rumKeys, k)
	}
	sort.Strings(rumKeys)

	writeJSON(w, http.StatusOK, map[string]any{
		"tier": report.Tier, "source": report.Source, "budget": report.Budget,
		"mem_total": report.Probe.MemTotal, "mem_available": report.Probe.MemAvailable,
		"rss_bytes": ms.Sys, "goroutines": runtime.NumGoroutine(),
		"disk_free_bytes": free, "disk_total_bytes": total, "storage_root": root,
		"cameras_total": totalCams, "cameras_by_status": cameras,
		"rum_total": rumTotal, "rum_by_type": rum, "rum_avg_ms": rumAvg,
	})
}
