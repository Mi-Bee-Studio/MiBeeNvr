package livetranscode

import (
	"context"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// BenchmarkNativeTranscode1080p measures the real decode→normalize→scale→
// encode pipeline over a pre-generated HEVC Annex-B clip (set NATIVE_BENCH_HEVC
// to a bframes=0 clip and optionally NATIVE_BENCH_RES / _BITRATE / _FPS / _GOP).
// It is skipped when the env is absent so ordinary go test runs stay hermetic.
//
// Typical x86_64 reference run:
//
//	ffmpeg -y -f lavfi -i testsrc2=size=1920x1080:rate=30:duration=10 //	  -c:v libx265 -preset fast -x265-params log-level=error:keyint=60:scenecut=0:bframes=0 //	  -pix_fmt yuv420p -f hevc /tmp/bench1080.h265
//	NATIVE_BENCH_HEVC=/tmp/bench1080.h265 go test -bench BenchmarkNativeTranscode1080p //	  -benchtime=1x -run '^$' ./internal/livetranscode
func BenchmarkNativeTranscode1080p(b *testing.B) {
	path := os.Getenv("NATIVE_BENCH_HEVC")
	if path == "" {
		b.Skip("set NATIVE_BENCH_HEVC to an Annex-B HEVC clip")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatalf("read %s: %v", path, err)
	}
	aus := groupRawHEVCAUs(b, data)
	if len(aus) == 0 {
		b.Fatal("source clip has no access units")
	}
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
	if v := os.Getenv("NATIVE_BENCH_QP_MIN"); v != "" {
		opts.QPMin, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NATIVE_BENCH_QP_MAX"); v != "" {
		opts.QPMax, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("NATIVE_BENCH_SPEED"); v != "" {
		opts.EncodeSpeed, _ = strconv.Atoi(v)
	}
	if os.Getenv("NATIVE_BENCH_FINE_RC") == "1" {
		opts.FineRateControl = true
	}
	if os.Getenv("NATIVE_BENCH_PREFER_SKIP") == "1" {
		opts.PreferSkip = true
	}
	if os.Getenv("NATIVE_BENCH_SKIP_SAD") == "1" {
		opts.SkipSAD = true
	}
	if os.Getenv("NATIVE_BENCH_NO_DEBLOCK") == "1" {
		opts.DisableDeblock = true
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lt, err := NewNativeTranscoder(TranscoderConfig{
			InputCodec: CodecH265, Preset: preset,
			// Benchmark harness preloads the whole clip; production hub input
			// is paced in real time and overflow remains fatal.
			Native: opts,
		})
		if err != nil {
			b.Fatalf("new engine: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		if err := lt.Start(ctx); err != nil {
			b.Fatalf("start: %v", err)
		}
		var got atomic.Int64
		readerDone := make(chan struct{})
		go func() {
			defer close(readerDone)
			for range lt.Output() {
				got.Add(1)
			}
		}()
		start := time.Now()
		for j, au := range aus {
			if err := lt.WriteInput(int64(j)*3000, au); err != nil {
				b.Fatalf("write %d: %v", j, err)
			}
		}
		fctx, fcancel := context.WithTimeout(context.Background(), 2*time.Minute)
		if err := lt.Flush(fctx); err != nil {
			fcancel()
			b.Fatalf("flush: %v", err)
		}
		fcancel()
		_ = lt.Stop()
		cancel()
		<-readerDone
		elapsed := time.Since(start)
		if got.Load() == 0 {
			b.Fatal("no encoded frames")
		}
		b.ReportMetric(float64(got.Load())/elapsed.Seconds(), "enc_fps")
		b.ReportMetric(elapsed.Seconds(), "clip_s")
	}
}
