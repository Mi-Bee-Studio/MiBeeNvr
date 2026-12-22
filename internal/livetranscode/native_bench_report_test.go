package livetranscode

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// nativeBenchReport holds the env-gated benchmark evidence for the native
// live transcode engine (latency, RSS, CPU, bitrate buckets). See
// docs/architecture/live-transcode-native.md for the reference runs.
type nativeBenchReport struct {
	Mode             string  `json:"mode"`
	Frames           int     `json:"frames"`
	Encoded          int     `json:"encoded"`
	Duplicated       int     `json:"duplicated"`
	Dropped          int     `json:"dropped"`
	WallSeconds      float64 `json:"wall_s"`
	CPUSeconds       float64 `json:"cpu_s"`
	FirstOutputMS    float64 `json:"first_output_ms"`
	LatencyP50MS     float64 `json:"latency_p50_ms"`
	LatencyP95MS     float64 `json:"latency_p95_ms"`
	LatencyMaxMS     float64 `json:"latency_max_ms"`
	OutputBytes      int64   `json:"output_bytes"`
	AvgKbps          float64 `json:"avg_kbps"`
	Peak1sKbps       float64 `json:"peak_1s_kbps"`
	RSSBeforeMB      float64 `json:"rss_before_mb"`
	RSSAfterMB       float64 `json:"rss_after_mb"`
	RSSPeakMB        float64 `json:"rss_peak_mb"`
	RSSDeltaMB       float64 `json:"rss_delta_mb"`
	QueueSize        int     `json:"queue_size"`
	OutputQueueSize  int     `json:"output_queue_size"`
	InputQueueDepth  int64   `json:"input_queue_depth"`
	OutputQueueDepth int64   `json:"output_queue_depth"`
}

func readProcStatusKB(field string) int64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, field+":") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, field+":"))
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return 0
		}
		n, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	return 0
}

func readProcCPUSeconds() float64 {
	data, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0
	}
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return 0
	}
	fields := strings.Fields(string(data)[i+1:])
	// After comm+state (field 3 at index 0), utime is field 14 (index 11)
	// and stime is field 15 (index 12).
	if len(fields) <= 12 {
		return 0
	}
	utime, _ := strconv.ParseInt(fields[11], 10, 64)
	stime, _ := strconv.ParseInt(fields[12], 10, 64)
	// Linux USER_HZ is 100 on every supported architecture.
	return float64(utime+stime) / 100
}

func percentileMS(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	idx := int(float64(len(values)-1) * p)
	return values[idx]
}

// TestNativeBenchmarkReport measures the native pipeline on a pre-generated
// HEVC Annex-B clip. It reports first-output latency, per-frame input→output
// latency (when paced), output bytes, average and 1-second peak bitrate,
// process RSS delta/peak and process CPU. Skipped unless NATIVE_BENCH_HEVC is
// set. NATIVE_BENCH_PACE=1 paces input at the preset framerate; otherwise
// AUs are written as fast as the bounded queue accepts them. Optional env:
// NATIVE_BENCH_OUT (write Annex-B H.264), NATIVE_BENCH_REPORT (JSON report),
// NATIVE_BENCH_RES / _BITRATE / _FPS / _GOP as in BenchmarkNativeTranscode1080p.
func TestNativeBenchmarkReport(t *testing.T) {
	path := os.Getenv("NATIVE_BENCH_HEVC")
	if path == "" {
		t.Skip("set NATIVE_BENCH_HEVC to an Annex-B HEVC clip")
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	aus := groupRawHEVCAUs(t, data)
	require.NotEmpty(t, aus)

	preset := ResolvedPreset{
		Name: "generic", GopSeconds: 2, VideoBitrateKbps: 4000, AudioBitrateKbps: 128,
		Resolution: "1920x1080", Framerate: 30, Profile: "main", Bframes: 0,
	}
	if v := os.Getenv("NATIVE_BENCH_RES"); v != "" {
		preset.Resolution = v
	}
	if v := os.Getenv("NATIVE_BENCH_BITRATE"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			preset.VideoBitrateKbps = n
		}
	}
	if v := os.Getenv("NATIVE_BENCH_FPS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			preset.Framerate = n
		}
	}
	if v := os.Getenv("NATIVE_BENCH_GOP"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			preset.GopSeconds = n
		}
	}
	opts := NativeOptions{QueueSize: len(aus) + 5, OutputQueueSize: 64}
	if os.Getenv("NATIVE_BENCH_PACE") == "1" {
		// Bounded production-sized queues are part of the paced latency test.
		opts.QueueSize = 30
		opts.OutputQueueSize = 30
	}
	if v := os.Getenv("NATIVE_BENCH_QP_MIN"); v != "" {
		opts.QPMin, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NATIVE_BENCH_QP_MAX"); v != "" {
		opts.QPMax, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NATIVE_BENCH_SPEED"); v != "" {
		opts.EncodeSpeed, _ = strconv.Atoi(v)
	}

	rssBeforeKB := readProcStatusKB("VmRSS")
	cpuBefore := readProcCPUSeconds()

	lt, err := NewNativeTranscoder(TranscoderConfig{
		InputCodec: CodecH265, Preset: preset, Native: opts,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, lt.Start(ctx))

	type outSample struct {
		tau TimedAccessUnit
		at  time.Time
	}
	var mu sync.Mutex
	var samples []outSample
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for tau := range lt.Output() {
			now := time.Now()
			mu.Lock()
			samples = append(samples, outSample{tau: tau, at: now})
			mu.Unlock()
		}
	}()

	frameInterval := time.Second / time.Duration(preset.Framerate)
	writeAt := make(map[int64]time.Time, len(aus))
	pace := os.Getenv("NATIVE_BENCH_PACE") == "1"
	start := time.Now()
	for i, au := range aus {
		if pace {
			target := start.Add(time.Duration(i) * frameInterval)
			if d := time.Until(target); d > 0 {
				time.Sleep(d)
			}
		}
		pts := int64(i) * 3000
		writeAt[pts] = time.Now()
		require.NoError(t, lt.WriteInput(pts, au))
	}
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer flushCancel()
	require.NoError(t, lt.Flush(flushCtx))
	require.NoError(t, lt.Stop())
	cancel()
	<-readerDone
	wall := time.Since(start)
	rssAfterKB := readProcStatusKB("VmRSS")
	rssPeakKB := readProcStatusKB("VmHWM")
	cpuAfter := readProcCPUSeconds()

	stats := lt.Stats()
	report := nativeBenchReport{
		Mode:             "burst",
		Frames:           len(aus),
		Encoded:          int(stats.EncodedFrames),
		Duplicated:       int(stats.DuplicatedFrames),
		Dropped:          int(stats.DroppedFrames),
		WallSeconds:      wall.Seconds(),
		CPUSeconds:       cpuAfter - cpuBefore,
		RSSBeforeMB:      float64(rssBeforeKB) / 1024,
		RSSAfterMB:       float64(rssAfterKB) / 1024,
		RSSPeakMB:        float64(rssPeakKB) / 1024,
		RSSDeltaMB:       float64(rssAfterKB-rssBeforeKB) / 1024,
		QueueSize:        opts.QueueSize,
		OutputQueueSize:  opts.OutputQueueSize,
		InputQueueDepth:  stats.InputQueueDepth,
		OutputQueueDepth: stats.OutputQueueDepth,
	}
	if pace {
		report.Mode = "paced"
	}

	// Write the Annex-B output (optional) and account bytes/buckets from the
	// actual emitted NAL lengths, mirroring NativeStats.OutputBytes.
	var outFile *os.File
	if outPath := os.Getenv("NATIVE_BENCH_OUT"); outPath != "" {
		outFile, err = os.Create(outPath)
		require.NoError(t, err)
		defer outFile.Close()
	}
	buckets := map[int64]int64{}
	var latencies []float64
	var firstOut time.Time
	for _, s := range samples {
		if firstOut.IsZero() {
			firstOut = s.at
		}
		var n int64
		for _, nalu := range s.tau.AU {
			n += int64(len(nalu))
			if outFile != nil {
				_, err := outFile.Write([]byte{0, 0, 0, 1})
				require.NoError(t, err)
				_, err = outFile.Write(nalu)
				require.NoError(t, err)
			}
		}
		report.OutputBytes += n
		buckets[s.tau.PTS/90000] += n
		if s.tau.SourcePTS >= 0 && !s.tau.Duplicated {
			if wt, ok := writeAt[s.tau.SourcePTS]; ok {
				latencies = append(latencies, float64(s.at.Sub(wt).Microseconds())/1000)
			}
		}
	}
	require.NotEmpty(t, samples, "native engine produced no output")
	if !firstOut.IsZero() {
		report.FirstOutputMS = float64(firstOut.Sub(writeAt[0]).Microseconds()) / 1000
	}
	report.LatencyP50MS = percentileMS(append([]float64(nil), latencies...), 0.50)
	report.LatencyP95MS = percentileMS(append([]float64(nil), latencies...), 0.95)
	report.LatencyMaxMS = percentileMS(append([]float64(nil), latencies...), 1.0)

	var peak int64
	for _, b := range buckets {
		if b > peak {
			peak = b
		}
	}
	report.Peak1sKbps = float64(peak) * 8 / 1000
	duration := float64(len(samples)) / float64(preset.Framerate)
	if duration > 0 {
		report.AvgKbps = float64(report.OutputBytes) * 8 / 1000 / duration
	}

	t.Logf("native benchmark report: %+v", report)
	if reportPath := os.Getenv("NATIVE_BENCH_REPORT"); reportPath != "" {
		blob, err := json.MarshalIndent(report, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(reportPath, blob, 0o644))
	}
}
