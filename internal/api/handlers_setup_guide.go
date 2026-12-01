package api

import (
	"net/http"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/resource"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/setupguide"
)

type setupGuideResponse struct {
	Completed   bool `json:"completed"`
	Environment struct {
		Tier      string `json:"tier"`
		Source    string `json:"source"`
		MemTotal  int64  `json:"mem_total"`
		HeapLimit int64  `json:"heap_limit"`
		CPUs      int    `json:"cpus"`
	} `json:"environment"`
	Cameras struct {
		Count          int    `json:"count"`
		SampleEncoding string `json:"sample_encoding"`
	} `json:"cameras"`
	Storage struct {
		Root       string `json:"root"`
		FreeBytes  int64  `json:"free_bytes"`
		TotalBytes int64  `json:"total_bytes"`
	} `json:"storage"`
	Security struct {
		HTTPSEnabled bool `json:"https_enabled"`
	} `json:"security"`
	Recommendation setupguide.Recommendation `json:"recommendation"`
}

// handleSetupGuide aggregates everything the first-run wizard shows (#1231):
// host tier, camera fleet, storage headroom and the recommended defaults.
func (h *Handler) handleSetupGuide(w http.ResponseWriter, r *http.Request) {
	var cfg *config.Config
	if h.config != nil {
		cfg = h.config
	} else {
		cfg = &config.Config{}
	}
	report := resource.BuildReport(resource.ReadProbe(), "", cfg.Resources.Tier)
	resp := setupGuideResponse{Completed: cfg.Setup.Completed}
	resp.Environment.Tier = report.Tier
	resp.Environment.Source = report.Source
	resp.Environment.MemTotal = report.Probe.MemTotal
	resp.Environment.HeapLimit = report.Budget.GOMEMLIMIT
	resp.Environment.CPUs = report.Probe.CPUCores

	samples := make([]setupguide.CameraSample, 0, len(cfg.Cameras))
	for _, cam := range cfg.Cameras {
		samples = append(samples, setupguide.CameraSample{Encoding: cam.Encoding})
	}
	resp.Cameras.Count = len(samples)
	if len(samples) > 0 {
		resp.Cameras.SampleEncoding = samples[0].Encoding
	}
	resp.Storage.Root = cfg.Storage.RootDir
	resp.Storage.FreeBytes, resp.Storage.TotalBytes = diskFree(cfg.Storage.RootDir)
	resp.Security.HTTPSEnabled = cfg.Server.TLSListen != ""
	resp.Recommendation = setupguide.Recommend(samples, resp.Security.HTTPSEnabled, resp.Storage.FreeBytes, resp.Storage.TotalBytes)
	writeJSON(w, http.StatusOK, resp)
}

// handleSetupComplete persists "wizard done" so it never reappears — whether
// the user finished it or explicitly skipped.
func (h *Handler) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	if h.config == nil {
		WriteError(w, http.StatusServiceUnavailable, "configuration not available")
		return
	}
	h.config.Setup.Completed = true
	if h.configPath != "" {
		if err := config.Save(h.configPath, h.config); err != nil {
			WriteError(w, http.StatusInternalServerError, "failed to save configuration")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"completed": true})
}
