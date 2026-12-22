package livetranscode

import (
	"context"
	"sync"
	"time"
)

// FFmpegEngine adapts the legacy FFmpeg-backed LiveTranscoder to the Engine
// interface. FFmpeg output carries no source timestamps, so the adapter stamps
// each output AU with wall-clock ticks since Start — the same semantic the
// relay used before the native engine existed.
type FFmpegEngine struct {
	lt     *LiveTranscoder
	out    chan TimedAccessUnit
	stopCh chan struct{}
	start  time.Time

	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewFFmpegEngine wraps the existing FFmpeg subprocess transcoder.
func NewFFmpegEngine(cfg TranscoderConfig) *FFmpegEngine {
	return &FFmpegEngine{
		lt:     NewLiveTranscoder(cfg),
		out:    make(chan TimedAccessUnit, 30),
		stopCh: make(chan struct{}),
	}
}

func (e *FFmpegEngine) Start(ctx context.Context) error {
	if err := e.lt.Start(ctx); err != nil {
		return err
	}
	e.start = time.Now()
	e.wg.Add(1)
	go e.pump()
	return nil
}

func (e *FFmpegEngine) pump() {
	defer e.wg.Done()
	defer close(e.out)
	var last int64 = -1
	for {
		select {
		case <-e.stopCh:
			return
		case au, ok := <-e.lt.Output():
			if !ok {
				return
			}
			pts := int64(time.Since(e.start) / (time.Second / 90000))
			if pts <= last {
				pts = last + 1
			}
			last = pts
			select {
			case e.out <- TimedAccessUnit{PTS: pts, AU: au, SourcePTS: -1}:
			case <-e.stopCh:
				return
			}
		}
	}
}

func (e *FFmpegEngine) Stop() error {
	e.stopOnce.Do(func() {
		close(e.stopCh)
		_ = e.lt.Stop()
		e.wg.Wait()
	})
	return nil
}

func (e *FFmpegEngine) WriteInput(_ int64, au AccessUnit) error {
	return e.lt.WriteInput(au)
}

func (e *FFmpegEngine) Output() <-chan TimedAccessUnit { return e.out }

func (e *FFmpegEngine) ParamSets() ParamSets { return e.lt.ParamSets() }

func (e *FFmpegEngine) EncoderName() string { return e.lt.EncoderName() }

func (e *FFmpegEngine) PresetResolution() string { return e.lt.PresetResolution() }

func (e *FFmpegEngine) EngineType() string { return EngineKindFFmpeg }

func (e *FFmpegEngine) Degraded() []string { return nil }

func (e *FFmpegEngine) Done() <-chan struct{} { return e.lt.Done() }

func (e *FFmpegEngine) Err() error { return nil }
