package livetranscode

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type soakSample struct {
	AtSeconds  float64 `json:"at_s"`
	RSSMB      float64 `json:"rss_mb"`
	Goroutines int     `json:"goroutines"`
}

type soakStreamResult struct {
	Frames       int64  `json:"frames"`
	WriteErrors  int64  `json:"write_errors"`
	InputAUs     int64  `json:"input_aus"`
	Decoded      int64  `json:"decoded"`
	Encoded      int64  `json:"encoded"`
	Duplicated   int64  `json:"duplicated"`
	Dropped      int64  `json:"dropped"`
	Corrupt      int64  `json:"corrupt"`
	PreSync      int64  `json:"pre_sync"`
	InputDropped int64  `json:"input_dropped"`
	Resyncs      int64  `json:"resyncs"`
	PaceRealigns int64  `json:"pace_realigns"`
	OutputBytes  int64  `json:"output_bytes"`
	EngineError  string `json:"engine_error,omitempty"`
	WriteErrText string `json:"write_error,omitempty"`
}

type soakReport struct {
	DurationSec        float64            `json:"duration_s"`
	ElapsedSec         float64            `json:"elapsed_s"`
	Streams            int                `json:"streams"`
	FramesPerClip      int                `json:"frames_per_clip"`
	FPS                int                `json:"fps"`
	WarmupSec          float64            `json:"warmup_s"`
	SampleIntervalSec  float64            `json:"sample_interval_s"`
	StreamResults      []soakStreamResult `json:"stream_results"`
	Samples            []soakSample       `json:"samples"`
	WarmupRSSMinMB     float64            `json:"warmup_rss_min_mb"`
	WarmupRSSMaxMB     float64            `json:"warmup_rss_max_mb"`
	WarmupRSSMeanMB    float64            `json:"warmup_rss_mean_mb"`
	RSSVariationPct    float64            `json:"rss_variation_pct"`
	GoroutinesWarmup   int                `json:"goroutines_warmup"`
	GoroutinesLast     int                `json:"goroutines_last"`
	GoroutineGrowthPct float64            `json:"goroutine_growth_pct"`
	Failures           []string           `json:"failures"`
}

// TestNativeSoak runs N concurrent native transcode engines on a looped HEVC
// clip, paced at the preset framerate for the requested duration. It samples
// RSS and goroutine counts and evaluates the Phase 1 soak gates (post-warmup
// RSS variation < 10%, goroutine growth < 5%, zero write/engine errors, zero
// dropped/duplicated/corrupt frames). Skipped unless NATIVE_SOAK_HEVC is set.
//
// Env: NATIVE_SOAK_HEVC (clip), NATIVE_SOAK_DURATION (default 2h),
// NATIVE_SOAK_STREAMS (default 2), NATIVE_SOAK_FPS (default 30),
// NATIVE_SOAK_WARMUP (default 1m), NATIVE_SOAK_SAMPLE_INTERVAL (default 15s),
// NATIVE_SOAK_REPORT (path to JSON report),
// NATIVE_SOAK_RES / NATIVE_SOAK_BITRATE / NATIVE_SOAK_GOP / NATIVE_SOAK_FPS.
func TestNativeSoak(t *testing.T) {
	path := os.Getenv("NATIVE_SOAK_HEVC")
	if path == "" {
		t.Skip("set NATIVE_SOAK_HEVC to an Annex-B HEVC clip")
	}
	duration := envDuration(t, "NATIVE_SOAK_DURATION", 2*time.Hour)
	streams := envInt(t, "NATIVE_SOAK_STREAMS", 2)
	fps := envInt(t, "NATIVE_SOAK_FPS", 30)
	warmup := envDuration(t, "NATIVE_SOAK_WARMUP", time.Minute)
	interval := envDuration(t, "NATIVE_SOAK_SAMPLE_INTERVAL", 15*time.Second)
	if warmup > duration/2 {
		warmup = duration / 4
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	aus := groupRawHEVCAUs(t, data)
	require.NotEmpty(t, aus)

	preset := ResolvedPreset{
		Name: "generic", GopSeconds: 2, VideoBitrateKbps: 4000, AudioBitrateKbps: 128,
		Resolution: "1920x1080", Framerate: fps, Profile: "main", Bframes: 0,
	}
	if v := os.Getenv("NATIVE_SOAK_RES"); v != "" {
		preset.Resolution = v
	}
	if v := os.Getenv("NATIVE_SOAK_BITRATE"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			preset.VideoBitrateKbps = n
		}
	}
	if v := os.Getenv("NATIVE_SOAK_GOP"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			preset.GopSeconds = n
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	engines := make([]*NativeTranscoder, streams)
	for i := range engines {
		lt, err := NewNativeTranscoder(TranscoderConfig{
			InputCodec: CodecH265, Preset: preset,
			Native: NativeOptions{QueueSize: 30, OutputQueueSize: 30},
		})
		require.NoError(t, err)
		require.NoError(t, lt.Start(ctx))
		engines[i] = lt
	}

	resultCh := make(chan soakStreamResult, streams)
	var wg sync.WaitGroup
	start := time.Now()
	frameTicks := int64(90000 / fps)
	frameInterval := time.Second / time.Duration(fps)

	for i := range streams {
		lt := engines[i]
		wg.Add(1)
		go func(idx int, eng *NativeTranscoder) {
			defer wg.Done()
			var res soakStreamResult
			readerDone := make(chan struct{})
			go func() {
				defer close(readerDone)
				for range eng.Output() {
					// Output is drained promptly; counters come from Stats().
				}
			}()
			due := time.Now()
			for frame := 0; ; frame++ {
				if time.Since(start) >= duration {
					break
				}
				var realigned bool
				due, realigned = soakNextDue(due, time.Now(), frameInterval)
				if realigned {
					res.PaceRealigns++
				}
				if d := time.Until(due); d > 0 {
					timer := time.NewTimer(d)
					select {
					case <-ctx.Done():
						timer.Stop()
						resultCh <- res
						return
					case <-timer.C:
					}
				}
				due = due.Add(frameInterval)
				au := aus[frame%len(aus)]
				pts := int64(frame) * frameTicks
				if err := eng.WriteInput(pts, au); err != nil {
					res.WriteErrors++
					res.WriteErrText = err.Error()
					res.Frames = int64(frame)
					break
				}
				res.Frames = int64(frame + 1)
			}
			flushCtx, flushCancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if err := eng.Flush(flushCtx); err != nil {
				res.WriteErrText = "flush: " + err.Error()
			}
			flushCancel()
			if err := eng.Stop(); err != nil && res.WriteErrText == "" {
				res.WriteErrText = "stop: " + err.Error()
			}
			<-readerDone
			st := eng.Stats()
			res.InputAUs = st.InputAUs
			res.Decoded = st.DecodedPictures
			res.Encoded = st.EncodedFrames
			res.Duplicated = st.DuplicatedFrames
			res.Dropped = st.DroppedFrames
			res.Corrupt = st.CorruptSkipped
			res.PreSync = st.PreSyncDropped
			res.InputDropped = st.InputDropped
			res.Resyncs = st.Resyncs
			res.OutputBytes = st.OutputBytes
			if e := eng.Err(); e != nil {
				res.EngineError = e.Error()
			}
			resultCh <- res
		}(i, lt)
	}

	var samples []soakSample
	var sampleMu sync.Mutex
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				at := time.Since(start)
				if at > duration {
					return
				}
				sample := soakSample{
					AtSeconds:  at.Seconds(),
					RSSMB:      float64(readProcStatusKB("VmRSS")) / 1024,
					Goroutines: runtime.NumGoroutine(),
				}
				sampleMu.Lock()
				samples = append(samples, sample)
				sampleMu.Unlock()
				if at >= duration-time.Second {
					return
				}
			}
		}
	}()

	wg.Wait()
	cancel()
	<-samplerDone

	streamsOut := make([]soakStreamResult, 0, streams)
	for range streams {
		streamsOut = append(streamsOut, <-resultCh)
	}
	// Keep the attribute order deterministic in the JSON.
	for i := 0; i < len(streamsOut); i++ {
		for j := i + 1; j < len(streamsOut); j++ {
			if streamsOut[j].InputAUs < streamsOut[i].InputAUs {
				streamsOut[i], streamsOut[j] = streamsOut[j], streamsOut[i]
			}
		}
	}

	report := soakReport{
		DurationSec:       duration.Seconds(),
		ElapsedSec:        time.Since(start).Seconds(),
		Streams:           streams,
		FramesPerClip:     len(aus),
		FPS:               fps,
		WarmupSec:         warmup.Seconds(),
		SampleIntervalSec: interval.Seconds(),
		StreamResults:     streamsOut,
		Samples:           samples,
		Failures:          []string{},
	}

	// Post-warmup RSS stability and goroutine growth.
	var post []soakSample
	for _, s := range samples {
		if s.AtSeconds >= warmup.Seconds() {
			post = append(post, s)
		}
	}
	if len(post) >= 2 {
		minRSS, maxRSS, sumRSS := post[0].RSSMB, post[0].RSSMB, 0.0
		for _, s := range post {
			if s.RSSMB < minRSS {
				minRSS = s.RSSMB
			}
			if s.RSSMB > maxRSS {
				maxRSS = s.RSSMB
			}
			sumRSS += s.RSSMB
		}
		meanRSS := sumRSS / float64(len(post))
		report.WarmupRSSMinMB = minRSS
		report.WarmupRSSMaxMB = maxRSS
		report.WarmupRSSMeanMB = meanRSS
		if meanRSS > 0 {
			report.RSSVariationPct = (maxRSS - minRSS) / meanRSS * 100
		}
		report.GoroutinesWarmup = post[0].Goroutines
		report.GoroutinesLast = post[len(post)-1].Goroutines
		if post[0].Goroutines > 0 {
			report.GoroutineGrowthPct = float64(post[len(post)-1].Goroutines-post[0].Goroutines) / float64(post[0].Goroutines) * 100
		}
		if report.RSSVariationPct >= 10 {
			report.Failures = append(report.Failures, "post-warmup RSS variation >= 10%")
		}
		if report.GoroutineGrowthPct >= 5 {
			report.Failures = append(report.Failures, "goroutine growth >= 5%")
		}
	} else {
		report.Failures = append(report.Failures, "insufficient post-warmup samples")
	}
	for i, res := range streamsOut {
		if res.WriteErrors > 0 || res.WriteErrText != "" {
			report.Failures = append(report.Failures, "stream "+strconv.Itoa(i)+" write/flush error: "+res.WriteErrText)
		}
		if res.EngineError != "" {
			report.Failures = append(report.Failures, "stream "+strconv.Itoa(i)+" engine error: "+res.EngineError)
		}
		if res.Dropped > 0 || res.Duplicated > 0 || res.Corrupt > 0 || res.PreSync > 0 {
			report.Failures = append(report.Failures, "stream "+strconv.Itoa(i)+" unexpected frame counters (dropped/duplicated/corrupt/pre-sync)")
		}
		if res.Encoded == 0 {
			report.Failures = append(report.Failures, "stream "+strconv.Itoa(i)+" produced no encoded frames")
		}
	}

	blob, err := json.MarshalIndent(report, "", "  ")
	require.NoError(t, err)
	if reportPath := os.Getenv("NATIVE_SOAK_REPORT"); reportPath != "" {
		require.NoError(t, os.WriteFile(reportPath, blob, 0o644))
	}
	t.Logf("native soak report: duration=%.0fs streams=%d samples=%d post=%d rss=[%.1f,%.1f]MB variation=%.2f%% goroutines=%d->%d growth=%.2f%% failures=%v",
		duration.Seconds(), streams, len(samples), len(post), report.WarmupRSSMinMB, report.WarmupRSSMaxMB,
		report.RSSVariationPct, report.GoroutinesWarmup, report.GoroutinesLast, report.GoroutineGrowthPct, report.Failures)
	require.Empty(t, report.Failures)
}

// soakNextDue keeps the paced feeder on a fixed cadence without catching up
// in a burst after a host scheduler pause. If the next slot is more than one
// frame interval late, realign to one interval from now: the AU sequence stays
// continuous (no HEVC reference-chain break) while the bounded input queue is
// not flooded with missed ticks at once.
func soakNextDue(due, now time.Time, interval time.Duration) (time.Time, bool) {
	if now.Sub(due) > interval {
		return now.Add(interval), true
	}
	return due, false
}

func envInt(t *testing.T, key string, def int) int {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	require.NoError(t, err, key)
	return n
}

func envDuration(t *testing.T, key string, def time.Duration) time.Duration {
	t.Helper()
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	require.NoError(t, err, key)
	return d
}
