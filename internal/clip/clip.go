// Package clip cuts a short, shareable MP4 out of one recording without
// re-encoding (#1218). It reuses the merge/mediaprobe sample tables: video is
// trimmed from the nearest IDR at or before the requested start (players would
// otherwise show black until the next IDR), audio is trimmed to the same
// window, and merge re-muxes the samples into a fresh moov.
package clip

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
)

// ErrNoKeyframe means the requested start precedes the first IDR, so no
// decodable clip can begin there.
var ErrNoKeyframe = errors.New("no keyframe at or before the requested start")

// Result describes the generated file and how far it deviates from the request.
type Result struct {
	Path         string
	Codec        string
	Duration     time.Duration
	Size         int64
	ActualStart  time.Duration `json:"actual_start_ms"`
	ExpandedHead bool          `json:"expanded_to_keyframe"`
}

// Cut renders src[start:end] into outPath. MJPEG/AVI sources are rejected with
// a clear error rather than producing an unplayable file.
func Cut(ctx context.Context, src, outPath string, start, end time.Duration) (Result, error) {
	if start < 0 || end <= start {
		return Result{}, fmt.Errorf("invalid range: start=%s end=%s", start, end)
	}
	info, err := merge.ParseSegment(src)
	if err != nil {
		return Result{}, fmt.Errorf("parse source: %w", err)
	}
	if info.Codec != "h264" && info.Codec != "h265" {
		return Result{}, fmt.Errorf("clip: codec %q is not supported (H.264/H.265 only)", info.Codec)
	}
	if info.Timescale == 0 || len(info.Samples) == 0 {
		return Result{}, errors.New("clip: source has no video samples")
	}
	total := info.TotalDuration
	if total <= 0 {
		for _, s := range info.Samples {
			total += time.Duration(float64(s.Duration) / float64(info.Timescale) * float64(time.Second))
		}
	}
	if end > total+time.Second {
		return Result{}, fmt.Errorf("clip: end %s exceeds recording duration %s", end, total)
	}
	if end > total {
		end = total
	}

	// Expand the head to the nearest IDR at or before start.
	idx := -1
	var actualStart, cursor time.Duration
	for i, s := range info.Samples {
		if s.IsKeyFrame && cursor <= start {
			idx = i
			actualStart = cursor
		}
		cursor += sampleDur(s.Duration, info.Timescale)
	}
	if idx < 0 {
		return Result{}, ErrNoKeyframe
	}

	// Keep samples whose start falls inside [actualStart, end).
	keptVideo := make([]merge.SampleEntry, 0, len(info.Samples)-idx)
	cursor = actualStart
	var keptDur time.Duration
	for _, s := range info.Samples[idx:] {
		if cursor >= end {
			break
		}
		keptVideo = append(keptVideo, s)
		d := sampleDur(s.Duration, info.Timescale)
		keptDur += d
		cursor += d
	}
	if len(keptVideo) == 0 {
		return Result{}, errors.New("clip: empty range after keyframe alignment")
	}

	trimmed := *info
	trimmed.Samples = keptVideo
	trimmed.SampleCount = len(keptVideo)
	trimmed.TotalDuration = keptDur
	if info.HasAudio && len(info.AudioSamples) > 0 && info.AudioTimescale > 0 {
		audioEnd := actualStart + keptDur
		keptAudio := make([]merge.SampleEntry, 0, len(info.AudioSamples))
		var ac time.Duration
		for _, s := range info.AudioSamples {
			d := sampleDur(s.Duration, info.AudioTimescale)
			if ac+d > actualStart && ac < audioEnd {
				keptAudio = append(keptAudio, s)
			}
			ac += d
		}
		trimmed.AudioSamples = keptAudio
		trimmed.AudioSampleCount = len(keptAudio)
	}

	if err := os.MkdirAll(dirOf(outPath), 0o755); err != nil {
		return Result{}, err
	}
	if _, err := merge.MergeMP4Segments(ctx, []*merge.SegmentInfo{&trimmed}, outPath); err != nil {
		_ = os.Remove(outPath)
		return Result{}, fmt.Errorf("render clip: %w", err)
	}
	st, err := os.Stat(outPath)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Path:         outPath,
		Codec:        info.Codec,
		Duration:     keptDur,
		Size:         st.Size(),
		ActualStart:  actualStart,
		ExpandedHead: actualStart != start,
	}, nil
}

func sampleDur(units uint32, timescale uint32) time.Duration {
	if timescale == 0 {
		return 0
	}
	return time.Duration(float64(units) / float64(timescale) * float64(time.Second))
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[:i]
		}
	}
	return "."
}
