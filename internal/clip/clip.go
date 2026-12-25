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
	// The media is the authority: a requested end past the last sample is
	// clamped, not rejected. The catalogued duration can be longer than the
	// file actually is (rolling merge consumes source segments), so the old
	// hard reject turned "clip the last minute" into an error whenever the
	// media had shrunk underneath the row. The result reports the real span.
	if end > total {
		end = total
	}
	if start >= end {
		return Result{}, fmt.Errorf("clip: empty range after clamping: start %s beyond media duration %s", start, total)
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
		trimmed.HasAudio = len(keptAudio) > 0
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
			if i == 0 {
				return p[:1]
			}
			return p[:i]
		}
	}
	return "."
}

// Part is one source slice for a cross-recording clip: {Path, Start, End} in
// file-relative durations. Only the first part may start mid-file.
type Part struct {
	Path  string
	Start time.Duration
	End   time.Duration
}

// CutSegments renders a clip spanning several recordings (#1277). The first
// part is keyframe-aligned at Start; later parts must start at 0 (the service
// passes whole middle/last segments) so decode references remain complete.
// merge validates codec/SPS/PPS compatibility across parts and rejects
// mismatches without leaving a half-written output.
func CutSegments(ctx context.Context, outPath string, parts []Part) (Result, error) {
	if len(parts) == 0 {
		return Result{}, errors.New("clip: no source parts")
	}
	infos := make([]*merge.SegmentInfo, 0, len(parts))
	var total time.Duration
	var actualStart time.Duration
	codec := ""
	for i, p := range parts {
		info, err := merge.ParseSegment(p.Path)
		if err != nil {
			return Result{}, fmt.Errorf("parse part %d: %w", i, err)
		}
		if info.Codec != "h264" && info.Codec != "h265" {
			return Result{}, fmt.Errorf("clip: codec %q is not supported (H.264/H.265 only)", info.Codec)
		}
		if codec == "" {
			codec = info.Codec
		}
		alignStart := i == 0
		if !alignStart && p.Start != 0 {
			return Result{}, fmt.Errorf("clip: part %d must start at 0 (mid-file starts break the reference chain)", i)
		}
		// DB durations can disagree with the file (live/GB sessions record a
		// longer wall window than the mdat covers); clamp the requested end to
		// the file's own duration instead of failing the whole clip (#1277 M5).
		partEnd := p.End
		if total := fileDuration(info); total > 0 && partEnd > total {
			partEnd = total
		}
		trimmed, actual, kept, err := trimSegment(info, p.Start, partEnd, alignStart)
		if err != nil {
			return Result{}, fmt.Errorf("part %d: %w", i, err)
		}
		if i == 0 {
			actualStart = actual
		}
		total += kept
		infos = append(infos, trimmed)
	}
	if err := os.MkdirAll(dirOf(outPath), 0o755); err != nil {
		return Result{}, err
	}
	if _, err := merge.MergeMP4Segments(ctx, infos, outPath); err != nil {
		_ = os.Remove(outPath)
		return Result{}, fmt.Errorf("render clip: %w", err)
	}
	st, err := os.Stat(outPath)
	if err != nil {
		return Result{}, err
	}
	return Result{Path: outPath, Codec: codec, Duration: total, Size: st.Size(), ActualStart: actualStart, ExpandedHead: actualStart != parts[0].Start}, nil
}

// trimSegment slices one parsed recording to [start,end). alignStart snips the
// head to the nearest IDR at or before start; otherwise the slice begins at
// sample 0. Audio is trimmed to the same window.
func trimSegment(info *merge.SegmentInfo, start, end time.Duration, alignStart bool) (*merge.SegmentInfo, time.Duration, time.Duration, error) {
	if start < 0 || end <= start {
		return nil, 0, 0, fmt.Errorf("invalid range: start=%s end=%s", start, end)
	}
	if info.Timescale == 0 || len(info.Samples) == 0 {
		return nil, 0, 0, errors.New("source has no video samples")
	}
	total := fileDuration(info)
	// Same clamp-as-authority rule as Cut: an end past the last sample clips
	// to the media end instead of erroring (rolling merge can leave the file
	// shorter than the catalogued duration).
	if end > total {
		end = total
	}
	if start >= end {
		return nil, 0, 0, fmt.Errorf("empty range: start %s beyond media duration %s", start, total)
	}
	idx := 0
	var actualStart, cursor time.Duration
	if alignStart {
		idx = -1
		for i, s := range info.Samples {
			if s.IsKeyFrame && cursor <= start {
				idx = i
				actualStart = cursor
			}
			cursor += sampleDur(s.Duration, info.Timescale)
		}
		if idx < 0 {
			return nil, 0, 0, ErrNoKeyframe
		}
	}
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
		return nil, 0, 0, errors.New("empty range after trimming")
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
		trimmed.HasAudio = len(keptAudio) > 0
	}
	return &trimmed, actualStart, keptDur, nil
}

// fileDuration prefers the sample-table sum when mdhd lies: merged/fragmented
// MP4s in the wild carry a stub movie duration (seen 22ms for ~700s) while the
// samples are intact (#1290 M5).
func fileDuration(info *merge.SegmentInfo) time.Duration {
	return info.EffectiveDuration()
}
