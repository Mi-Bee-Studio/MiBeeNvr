package health

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/metrics"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
)

// Manager orchestrates all health monitoring layers:
//   - Layer 1: ConnectionMonitor — detects camera connection loss/restoration
//   - Layer 2: StreamStatsCollector — detects bitrate/FPS/IDR anomalies
//   - Layer 2.5: FreezeDetector — detects frozen video streams
//   - AlertPipeline — deduplicates and dispatches events to storage + MQTT
//
// StatusFunc returns current camera statuses as map[cameraID]status.

// streamAnomalyRetention bounds how long stream_anomaly events are kept at
// startup cleanup (#83): history stays answerable across restarts, stale rows
// still expire.
const streamAnomalyRetention = 7 * 24 * time.Hour

type (
	StatusFunc func() map[string]string
	Manager    struct {
		cfg config.HealthConfig

		conn                *ConnectionMonitor
		collector           *StreamStatsCollector
		freeze              *FreezeDetector
		pipeline            *AlertPipeline
		autoRemediate       *AutoRemediator
		qualityTracker      *QualityTracker // 24h rolling window
		qualityTrackerShort *QualityTracker // 1h rolling window for trend

		// metricsOnly is true when health.Enabled=false. In this mode only the
		// StreamStatsCollector runs (for Prometheus gauges); alerts/freeze/auto-remediation
		// are skipped.
		metricsOnly bool

		statusFn      StatusFunc
		knownStatuses map[string]string

		cancel context.CancelFunc
		done   chan struct{}
		mu     sync.Mutex

		store HealthStorage
	}
)

// NewManager creates a health manager.
//
// When cfg.Enabled is false, health monitoring (alerts, auto-remediation, freeze
// detection) is disabled, but a lightweight manager is still returned so that
// the StreamStatsCollector can publish stream metrics (nvr_stream_fps,
// nvr_stream_bitrate_kbps, nvr_stream_idr_interval_seconds). These gauges are
// basic observability and should always be available regardless of the health
// alert toggle.
func NewManager(cfg config.HealthConfig, store HealthStorage) *Manager {
	// Parse durations from config
	offlineThreshold, _ := time.ParseDuration(cfg.Layer1.OfflineThreshold)
	maxIDRInterval, _ := time.ParseDuration(cfg.Layer2.MaxIDRInterval)
	freezeTimeout, _ := time.ParseDuration(cfg.Layer2_5.FreezeTimeout)

	// StreamStatsCollector is always created — stream metrics are basic observability.
	collector := NewStreamStatsCollector(
		cfg.Layer2.BitrateChangeThreshold,
		float64(cfg.Layer2.MinFPS),
		maxIDRInterval,
		30*time.Second, // check window
		nil,            // no alert handler when disabled
	)

	if !cfg.Enabled {
		// Lightweight manager: only runs the collector loop for metrics.
		// No alerts, no freeze detection, no auto-remediation.
		return &Manager{
			cfg:                 cfg,
			collector:           collector,
			qualityTracker:      NewQualityTracker(24 * time.Hour),
			qualityTrackerShort: NewQualityTracker(1 * time.Hour),
			knownStatuses:       make(map[string]string),
			done:                make(chan struct{}),
			store:               store,
			metricsOnly:         true,
		}
	}

	cooldown, _ := time.ParseDuration(cfg.Alerts.Cooldown)

	// Create alert pipeline with storage (MQTT injected later via SetMQTTClient)
	pipeline := NewAlertPipeline(cooldown, cfg.Alerts.MQTT, store, nil, "mibee-nvr")

	// Event handler that routes through pipeline
	handler := func(cameraID string, event model.HealthEvent) {
		_ = pipeline.HandleEvent(cameraID, event)
	}

	// Recreate collector with the alert handler (the metrics-only one above had nil handler).
	collector = NewStreamStatsCollector(
		cfg.Layer2.BitrateChangeThreshold,
		float64(cfg.Layer2.MinFPS),
		maxIDRInterval,
		30*time.Second, // check window
		handler,
	)
	conn := NewConnectionMonitor(offlineThreshold, handler)
	freeze := NewFreezeDetector(freezeTimeout, handler)

	// Create auto-remediator if enabled (functions injected later via SetRestarter/SetCameraEnabledFn)
	var remediator *AutoRemediator
	if cfg.AutoRemediation.Enabled {
		remediator = NewAutoRemediator(cfg.AutoRemediation, nil, nil)
	}

	return &Manager{
		cfg:                 cfg,
		conn:                conn,
		collector:           collector,
		freeze:              freeze,
		pipeline:            pipeline,
		autoRemediate:       remediator,
		qualityTracker:      NewQualityTracker(24 * time.Hour),
		qualityTrackerShort: NewQualityTracker(1 * time.Hour),

		knownStatuses: make(map[string]string),
		done:          make(chan struct{}),
		store:         store,
	}
}

// Start begins the periodic health check loop.
func (m *Manager) Start(ctx context.Context) error {
	if m == nil {
		return nil
	}

	// Idempotent: a second Start while running must not spawn another loop —
	// it would overwrite m.cancel/m.done and orphan the first goroutine
	// forever (leak caught by the package goleak TestMain).
	if m.cancel != nil {
		return nil
	}

	// Metrics-only mode: just run the collector loop, no alert cleanup.
	if m.metricsOnly {
		childCtx, cancel := context.WithCancel(ctx)
		m.cancel = cancel
		m.done = make(chan struct{})
		go m.run(childCtx)
		slog.Info("health manager started (metrics-only mode — stream stats active, alerts disabled)")
		return nil
	}

	// Retain stream_anomaly history across restarts (#83): the blanket
	// time.Now() wipe dated from a long-fixed IDR detection bug but also
	// erased genuine anomaly history on every boot, leaving "when did the
	// anomalies start" unanswerable (it blocked the 12-03 investigation).
	// Old rows now expire through a fixed retention window instead.
	if m.store != nil {
		deleted, err := m.store.DeleteHealthEventsByType(
			ctx, string(model.HealthEventStreamAnomaly), time.Now().Add(-streamAnomalyRetention))
		if err != nil {
			slog.Warn("failed to clean up old health events", "error", err)
		} else if deleted > 0 {
			slog.Info("cleaned up old health events", "type", "stream_anomaly", "deleted", deleted)
		}
	}

	childCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.done = make(chan struct{})

	// Wire offline-duration lookup so auto-remediation can gate reconnecting-
	// triggered restarts on ReconnectingTimeoutMinutes (m.conn is set in the
	// constructor).
	if m.autoRemediate != nil && m.conn != nil {
		m.autoRemediate.SetOfflineDurationFn(m.conn.GetOfflineDuration)
	}

	go m.run(childCtx)
	slog.Info("health manager started")
	return nil
}

func (m *Manager) run(ctx context.Context) {
	defer close(m.done)

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// StreamStatsCollector always runs (metrics gauges).
			m.collector.CheckAndReset()
			if m.metricsOnly {
				continue // skip alerts/freeze/auto-remediation
			}
			m.conn.Check()
			m.freeze.Check()
			m.pipeline.CleanStaleAnomalies()
			m.pollStatuses()
			if m.autoRemediate != nil {
				m.autoRemediate.CheckAll(m.knownStatuses)
			}
		}
	}
}

// Stop shuts down the health manager.
func (m *Manager) Stop() {
	if m == nil || m.cancel == nil {
		return
	}
	m.cancel()
	<-m.done
	m.cancel = nil // allow Start-after-Stop restart (run() re-arms done)
	slog.Info("health manager stopped")
}

// SetStatusFunc sets the function used to poll camera statuses.
func (m *Manager) SetStatusFunc(fn StatusFunc) {
	if m == nil {
		return
	}
	m.statusFn = fn
}

// SetMQTTClient injects the MQTT client for health event publishing.
// Call after MQTT initialization if alerts.MQTT is enabled.
func (m *Manager) SetMQTTClient(client MQTTPublisher) {
	if m == nil || m.pipeline == nil {
		return
	}
	m.pipeline.mqttClient = client
}

// SetAlertSink injects the external notification forwarder (internal/notify).
// Health events (offline/frozen/recovered) do not travel the event bus — the
// pipeline is their only dispatch point, so the webhook dispatcher hooks in
// here. No-op in metrics-only mode (no pipeline exists there).
func (m *Manager) SetAlertSink(sink AlertSink) {
	if m == nil || m.pipeline == nil {
		return
	}
	m.pipeline.alertSink = sink
}

// HasAlertSink reports whether a notification forwarder is wired into the
// pipeline (wiring-test assertion surface; mirrors mqtt.Client's
// HasActionHandler).
func (m *Manager) HasAlertSink() bool {
	return m != nil && m.pipeline != nil && m.pipeline.alertSink != nil
}

// SetMetrics injects the Prometheus metrics instance into the stream stats collector.
// Without this call, nvr_stream_fps / nvr_stream_bitrate_kbps / nvr_stream_idr_interval_seconds
// gauges are never written (collector.m stays nil and the nil-guard short-circuits).
func (m *Manager) SetMetrics(metricsInstance *metrics.Metrics) {
	if m == nil || m.collector == nil {
		return
	}
	m.collector.SetMetrics(metricsInstance)
}

// SetRestarter injects the function used to restart camera recorders for auto-remediation.
func (m *Manager) SetRestarter(fn RestartRecorderFunc) {
	if m == nil || m.autoRemediate == nil {
		return
	}
	m.autoRemediate.restartFn = fn
}

// SetCameraEnabledFn injects the function used to check if a camera is enabled for auto-remediation.
func (m *Manager) SetCameraEnabledFn(fn IsCameraEnabledFunc) {
	if m == nil || m.autoRemediate == nil {
		return
	}
	m.autoRemediate.isEnabledFn = fn
}

// SetRediscoverer injects the IP re-discovery callback invoked when a camera is
// blacklisted after persistent reconnection failure. The callback should decide
// per-camera whether re-discovery applies (e.g. ONVIF only). Optional: when not
// called, blacklisted cameras are left alone (legacy behavior).
func (m *Manager) SetRediscoverer(fn RediscoverFunc) {
	if m == nil || m.autoRemediate == nil {
		return
	}
	m.autoRemediate.SetRediscoverer(fn)
}

// OnCameraAdded starts monitoring a newly added camera.
// If overrides is non-nil, per-camera thresholds are applied.
func (m *Manager) OnCameraAdded(cameraID string, recorder model.Recorder, overrides *config.ResolvedHealthOverrides) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	// Apply per-camera overrides if provided
	if overrides != nil {
		maxIDR, _ := time.ParseDuration(overrides.MaxIDRInterval)
		m.collector.SetCameraOverride(cameraID, overrides.BitrateChangeThreshold, float64(overrides.MinFPS), maxIDR)
		if !m.metricsOnly {
			offlineThreshold, _ := time.ParseDuration(overrides.OfflineThreshold)
			freezeTimeout, _ := time.ParseDuration(overrides.FreezeTimeout)
			m.conn.SetCameraOverride(cameraID, offlineThreshold)
			m.freeze.SetCameraOverride(cameraID, freezeTimeout)
		}
	}

	// Audio-only source devices (independent microphones) carry no video
	// frames: frame-driven probes (freeze detection, FPS/bitrate stats)
	// would false-alarm on them forever. Connection monitoring still applies.
	audioOnly := false
	if ao, ok := recorder.(interface{ AudioOnly() bool }); ok {
		audioOnly = ao.AudioOnly()
	}

	// Subscribe to StreamHub for stream stats (always) and freeze detection (full mode only)
	if hub := getHub(recorder); hub != nil && !audioOnly {
		statsCallback := m.collector.OnFrame(cameraID)
		_ = hub.Subscribe("health-stats-"+cameraID, statsCallback)

		if !m.metricsOnly {
			freezeCallback := m.freeze.OnFrame(cameraID)
			_ = hub.Subscribe("health-freeze-"+cameraID, freezeCallback)
		}
	}

	if !m.metricsOnly {
		// Initialize connection / freeze / pipeline monitoring
		m.conn.OnStatusChange(cameraID, string(model.StatusRecording))
		if !audioOnly {
			m.freeze.SetRecording(cameraID, true)
		}
		m.pipeline.SetCameraStatus(cameraID, string(model.HealthStatusHealthy))
	}

	m.knownStatuses[cameraID] = string(model.StatusRecording)
	if m.metricsOnly {
		slog.Debug("stream stats collection started for camera", "camera_id", cameraID)
	} else {
		slog.Info("health monitoring started for camera", "camera_id", cameraID)
	}
}

// OnCameraRemoved stops monitoring a removed camera.
func (m *Manager) OnCameraRemoved(cameraID string, recorder model.Recorder) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	// Unsubscribe from StreamHub
	if hub := getHub(recorder); hub != nil {
		hub.Unsubscribe("health-stats-" + cameraID)
		if !m.metricsOnly {
			hub.Unsubscribe("health-freeze-" + cameraID)
		}
	}

	m.collector.RemoveCamera(cameraID)
	m.qualityTracker.RemoveCamera(cameraID)
	m.qualityTrackerShort.RemoveCamera(cameraID)
	if !m.metricsOnly {
		m.conn.RemoveCamera(cameraID)
		m.freeze.RemoveCamera(cameraID)
		m.pipeline.SetCameraStatus(cameraID, "")
	}
	delete(m.knownStatuses, cameraID)

	slog.Debug("health monitoring stopped for camera", "camera_id", cameraID)
}

// OnStatusChange handles recorder status changes.
func (m *Manager) OnStatusChange(cameraID string, status string) {
	if m == nil {
		return
	}
	if m.metricsOnly {
		// Metrics-only mode: just track quality and reset collector.
		isRecording := status == string(model.StatusRecording)
		if isRecording {
			m.qualityTracker.OnOnline(cameraID)
			m.qualityTrackerShort.OnOnline(cameraID)
			m.collector.ResetCameraState(cameraID)
		} else {
			m.qualityTracker.OnOffline(cameraID)
			m.qualityTrackerShort.OnOffline(cameraID)
		}
		m.knownStatuses[cameraID] = status
		return
	}
	m.conn.OnStatusChange(cameraID, status)

	// Update freeze detector recording state
	isRecording := status == string(model.StatusRecording)
	m.freeze.SetRecording(cameraID, isRecording)

	// Track quality via QualityTracker
	if isRecording {
		m.qualityTracker.OnOnline(cameraID)
		m.qualityTrackerShort.OnOnline(cameraID)
	} else {
		m.qualityTracker.OnOffline(cameraID)
		m.qualityTrackerShort.OnOffline(cameraID)
	}

	// Update pipeline status for API queries and reset collector on reconnect
	if isRecording {
		m.pipeline.SetCameraStatus(cameraID, string(model.HealthStatusHealthy))
		m.collector.ResetCameraState(cameraID)
	}
}

// GetCameraHealth returns the current health status for a camera.
func (m *Manager) GetCameraHealth(cameraID string) *model.CameraHealth {
	if m == nil {
		return nil
	}
	if m.metricsOnly {
		// Metrics-only mode: no alert pipeline, return minimal info.
		return &model.CameraHealth{
			CameraID:     cameraID,
			LatestStatus: string(model.HealthStatusHealthy),
			Score:        100.0,
		}
	}
	status := m.pipeline.GetCameraStatus(cameraID)
	// Map pipeline health status to recorder status for score computation
	recorderStatus := m.knownRecorderStatus(cameraID)
	offlineDur := m.conn.GetOfflineDuration(cameraID)
	anomalyCount := m.pipeline.GetAnomalyCount(cameraID)
	score := ComputeHealthScore(recorderStatus, offlineDur, anomalyCount, m.uptimeForScore(cameraID))
	return &model.CameraHealth{
		CameraID:     cameraID,
		LatestStatus: status,
		Score:        score.Score,
		ScoreFactors: formatFactors(score.Factors),
	}
}

// uptimeForScore returns the QualityTracker's real 24h uptime percentage for
// the health score (#469 Phase 4 — was hardcoded 100.0, so the low_uptime
// factor could never fire). Cameras with no tracker data yet (status
// "unknown") get a neutral 100% instead of the raw 0% — a brand-new camera
// must not be penalized as if it had been down all day.
func (m *Manager) uptimeForScore(cameraID string) float64 {
	q := m.qualityTracker.GetQuality(cameraID)
	if q.CurrentStatus == "unknown" {
		return 100.0
	}
	return q.UptimePercent
}

// GetAllHealth returns health status for all monitored cameras.
func (m *Manager) GetAllHealth() map[string]*model.CameraHealth {
	if m == nil {
		return map[string]*model.CameraHealth{}
	}
	if m.metricsOnly {
		result := make(map[string]*model.CameraHealth)
		for camID := range m.knownStatuses {
			result[camID] = &model.CameraHealth{
				CameraID:     camID,
				LatestStatus: string(model.HealthStatusHealthy),
				Score:        100.0,
			}
		}
		return result
	}
	statuses := m.pipeline.GetAllStatuses()
	result := make(map[string]*model.CameraHealth, len(statuses))
	for camID, status := range statuses {
		recorderStatus := m.knownRecorderStatus(camID)
		offlineDur := m.conn.GetOfflineDuration(camID)
		anomalyCount := m.pipeline.GetAnomalyCount(camID)
		score := ComputeHealthScore(recorderStatus, offlineDur, anomalyCount, m.uptimeForScore(camID))
		result[camID] = &model.CameraHealth{
			CameraID:     camID,
			LatestStatus: status,
			Score:        score.Score,
			ScoreFactors: formatFactors(score.Factors),
		}
	}
	return result
}

// getHub extracts the StreamHub from a recorder via type assertion.
func getHub(recorder model.Recorder) *streamhub.StreamHub {
	type hubber interface {
		GetHub() *streamhub.StreamHub
	}
	if h, ok := recorder.(hubber); ok {
		return h.GetHub()
	}
	return nil
}

// pollStatuses checks camera statuses and forwards transitions to connection monitor.
// Also proactively recovers pipeline status for cameras that are recording
// but whose pipeline status is stale (e.g., brief reconnect resolved between polls
// on limited-ONVIF cameras).
func (m *Manager) pollStatuses() {
	if m.statusFn == nil {
		return
	}
	statuses := m.statusFn()
	for cameraID, status := range statuses {
		if prev, ok := m.knownStatuses[cameraID]; ok && prev != status {
			m.OnStatusChange(cameraID, status)
		} else if status == string(model.StatusRecording) {
			// Proactively recover: if camera is recording but pipeline shows
			// non-healthy, reset to healthy. This handles cases where brief
			// reconnects complete between 10s poll ticks on limited devices.
			if pipelineStatus := m.pipeline.GetCameraStatus(cameraID); pipelineStatus != string(model.HealthStatusHealthy) {
				m.pipeline.SetCameraStatus(cameraID, string(model.HealthStatusHealthy))
				m.conn.OnStatusChange(cameraID, status)
				m.collector.ResetCameraState(cameraID)
			}
		}
		m.knownStatuses[cameraID] = status
	}
}

// knownRecorderStatus returns the last known recorder status for a camera.
// Falls back to the pipeline health status if no recorder status is tracked.
func (m *Manager) knownRecorderStatus(cameraID string) string {
	if s, ok := m.knownStatuses[cameraID]; ok {
		return s
	}
	return m.pipeline.GetCameraStatus(cameraID)
}

// formatFactors converts ScoreFactor slice to human-readable strings.
func formatFactors(factors []ScoreFactor) []string {
	if len(factors) == 0 {
		return nil
	}
	result := make([]string, len(factors))
	for i, f := range factors {
		result[i] = fmt.Sprintf("%s: %+d (%s)", f.Name, f.Impact, f.Detail)
	}
	return result
}

// StabilityData represents the stability quality metrics for a single camera,
// including a computed trend based on short vs long window comparison.
type StabilityData struct {
	UptimePercent float64 `json:"uptime_percent"`
	TotalFailures int     `json:"total_failures"`
	MTBF          string  `json:"mtbf"`
	AvgSession    string  `json:"avg_session"`
	LastFailure   string  `json:"last_failure,omitempty"`
	CurrentStatus string  `json:"current_status"`
	Trend         string  `json:"trend"` // "stable", "degrading", "improving"
}

// GetStability returns stability quality data for a single camera.
func (m *Manager) GetStability(cameraID string) *StabilityData {
	if m == nil {
		return nil
	}
	q := m.qualityTracker.GetQuality(cameraID)
	if q.CurrentStatus == "unknown" {
		return nil
	}
	trend := m.computeTrend(cameraID)
	return qualityToStabilityData(q, trend)
}

// GetAllStability returns stability quality data for all tracked cameras.
func (m *Manager) GetAllStability() map[string]*StabilityData {
	if m == nil {
		return nil
	}
	all := m.qualityTracker.GetAllQuality()
	result := make(map[string]*StabilityData, len(all))
	for camID := range all {
		q := m.qualityTracker.GetQuality(camID)
		trend := m.computeTrend(camID)
		result[camID] = qualityToStabilityData(q, trend)
	}
	return result
}

// computeTrend compares 1h short window uptime vs 24h long window uptime.
func (m *Manager) computeTrend(cameraID string) string {
	longQ := m.qualityTracker.GetQuality(cameraID)
	shortQ := m.qualityTrackerShort.GetQuality(cameraID)

	// If camera is unknown in either window, can't determine trend
	if longQ.CurrentStatus == "unknown" || shortQ.CurrentStatus == "unknown" {
		return "stable"
	}

	// Compare uptime percentages with a 5% threshold
	delta := shortQ.UptimePercent - longQ.UptimePercent
	switch {
	case delta > 5:
		return "improving"
	case delta < -5:
		return "degrading"
	default:
		return "stable"
	}
}

// qualityToStabilityData converts a ConnectionQuality to a StabilityData.
func qualityToStabilityData(q ConnectionQuality, trend string) *StabilityData {
	data := &StabilityData{
		UptimePercent: q.UptimePercent,
		TotalFailures: q.TotalFailures,
		MTBF:          q.MTBF.String(),
		AvgSession:    q.AvgSessionDuration.String(),
		CurrentStatus: q.CurrentStatus,
		Trend:         trend,
	}
	if !q.LastFailure.IsZero() {
		data.LastFailure = q.LastFailure.Format(time.RFC3339)
	}
	return data
}
