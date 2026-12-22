package timelapse

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mediaprobe"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// checkSegmentCompatibility checks if all segments have compatible resolution
// and codec using the pure-Go mediaprobe (no external binaries).
func checkSegmentCompatibility(_ context.Context, segments []model.Recording) (bool, error) {
	if len(segments) < 2 {
		return true, nil
	}

	refWidth, refHeight, refCodec, err := probeSegmentMetadata(segments[0].FilePath)
	if err != nil {
		return false, fmt.Errorf("probe reference segment %s: %w", segments[0].ID, err)
	}

	for i := 1; i < len(segments); i++ {
		width, height, codec, err := probeSegmentMetadata(segments[i].FilePath)
		if err != nil {
			return false, fmt.Errorf("probe segment %s: %w", segments[i].ID, err)
		}

		if width != refWidth || height != refHeight {
			slog.Warn(
				"merge: segment resolution mismatch",
				"segment_id", segments[i].ID,
				"expected", fmt.Sprintf("%dx%d", refWidth, refHeight),
				"got", fmt.Sprintf("%dx%d", width, height),
			)
			return false, nil
		}

		if codec != refCodec {
			slog.Warn(
				"merge: segment codec mismatch",
				"segment_id", segments[i].ID,
				"expected", refCodec,
				"got", codec,
			)
			return false, nil
		}
	}

	return true, nil
}

// probeSegmentMetadata extracts video resolution and codec from an MP4 via
// the pure-Go mediaprobe. The returned codec uses legacy-compatible names
// ("h264", "hevc") so compatibility comparisons behave as before.
func probeSegmentMetadata(filePath string) (width, height int, codec string, err error) {
	if !mediaprobe.IsLikelyMP4(filePath) {
		return 0, 0, "", fmt.Errorf("mediaprobe: not an MP4 file: %s", filePath)
	}
	info, err := mediaprobe.ProbeMP4(filePath)
	if err != nil {
		return 0, 0, "", fmt.Errorf("mediaprobe failed: %w", err)
	}
	return info.Width, info.Height, info.CodecName, nil
}

// probeVideoFrameCount returns the total number of video frames in an MP4 via
// the pure-Go mediaprobe (reads stsz SampleCount — no decoding, no ffprobe).
func probeVideoFrameCount(filePath string) (int, error) {
	if !mediaprobe.IsLikelyMP4(filePath) {
		return 0, fmt.Errorf("mediaprobe: not an MP4 file: %s", filePath)
	}
	info, err := mediaprobe.ProbeMP4(filePath)
	if err != nil {
		return 0, fmt.Errorf("mediaprobe frame count failed: %w", err)
	}
	return info.FrameCount, nil
}

// defaultExtractionInterval is the frame-sampling fallback when the camera's
// timelapse.interval is not wired (legacy constructions / tests).
const defaultExtractionInterval = 30 * time.Second

// extractRecordingFrames queries video-format recordings in the merge window
// and extracts frames into per-codec temporary directories using ONE shared
// absolute-time FrameSampler per codec group — so fragmented recordings
// (disconnect-heavy MJPEG cameras) sample continuously across segments without
// overwriting each other's frame numbering.
//
// Returns synthetic Recording entries for each codec group, the temp dirs to
// clean up, and the source recordings per codec group (used by the opt-in
// delete_recordings_after_merge cleanup after a successful merge).
//
// Supported formats for frame extraction:
//   - H264 ✅ (keyframe-sync H.264 IDR samples from MP4)
//   - H265 ✅ (IRAP NAL type 19/20 sync samples from MP4)
//   - AVI ✅  (MJPEG JPEG frames via internal/avi demuxer)
//   - MJPEG ✅ (timestamped JPEG directory — frame times from filenames)
//   - MPEG-TS ✗ (no moov/stss boxes, too expensive to probe)
func (m *PeriodicMergeManager) extractRecordingFrames(ctx context.Context, cameraID string, startTime, endTime time.Time) ([]model.Recording, []string, map[string][]model.Recording, error) {
	videoFormats := []model.Format{model.FormatH264, model.FormatH265, model.FormatAVI, model.FormatMJPEG}
	recs, err := m.store.ListRecordings(ctx, model.RecordingFilter{
		CameraID:  cameraID,
		Formats:   videoFormats,
		StartTime: startTime,
		EndTime:   endTime,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list video recordings: %w", err)
	}
	if len(recs) == 0 {
		return nil, nil, nil, nil
	}

	// Chronological order is load-bearing: the shared sampler walks recordings
	// in time order, and continuing frame numbering must not go backwards.
	sort.Slice(recs, func(i, j int) bool { return recs[i].StartedAt.Before(recs[j].StartedAt) })

	// MJPEG/AVI recordings both yield JPEG frames — join them into one
	// suffix-less "jpeg" group (same mapping runPerCodecMerge applies to
	// timelapse segments), so the output is periodic_<window>.mp4.
	codecKey := func(f model.Format) model.Format {
		if f == model.FormatMJPEG || f == model.FormatAVI {
			return model.FormatTimelapse
		}
		return f
	}

	// Group recordings by codec for per-codec extraction.
	codecRecordings := make(map[model.Format][]model.Recording)
	for _, r := range recs {
		ck := codecKey(r.Format)
		codecRecordings[ck] = append(codecRecordings[ck], r)
	}

	extractor := NewRecordingFrameExtractor()
	// Sampling cadence = per-camera timelapse.interval (the timelapse
	// compression knob), NOT 1/output-fps — sampling every frame would just
	// copy the whole window instead of producing a timelapse.
	interval := m.extractionInterval
	if interval <= 0 {
		interval = defaultExtractionInterval
	}

	var segments []model.Recording
	var tmpDirs []string
	sourcesByGroup := make(map[string][]model.Recording)

	for codec, codecRecs := range codecRecordings {
		tmpDir, err := m.mkdirTemp(fmt.Sprintf("%s%s_*", periodicTempExtractPrefix, codec))
		if err != nil {
			// Clean up previously created dirs on error.
			for _, d := range tmpDirs {
				os.RemoveAll(d)
			}
			return nil, nil, nil, fmt.Errorf("create temp dir for %s: %w", codec, err)
		}
		tmpDirs = append(tmpDirs, tmpDir)

		// One shared window sampler + continuing frame index across ALL
		// recordings in the group — fixes the frame_000001 overwrite that
		// destroyed all but the last recording's frames.
		sampler := NewFrameSampler(interval, startTime, endTime)
		frameIdx := 0
		groupSources := make([]model.Recording, 0, len(codecRecs))

		for _, rec := range codecRecs {
			n, err := extractor.ExtractWindowFrames(ctx, rec.FilePath, rec.Format, rec.StartedAt, sampler, frameIdx, tmpDir)
			if err != nil {
				slog.Warn("periodic merge: frame extraction failed, skipping recording",
					"recording_id", rec.ID, "format", rec.Format, "error", err)
				continue
			}
			frameIdx += n
			groupSources = append(groupSources, rec)
			slog.Debug("periodic merge: extracted frames from recording",
				"recording_id", rec.ID, "format", rec.Format, "frames", n, "dir", tmpDir)
		}

		// Check if any frames were actually extracted.
		entries, err := os.ReadDir(tmpDir)
		if err != nil || len(entries) == 0 {
			slog.Warn("periodic merge: no frames extracted for codec, skipping",
				"codec", codec, "camera_id", cameraID)
			continue
		}

		// Create a synthetic Recording entry for this codec's extracted frame directory.
		// MergeStatus is empty (unmerged), so runMergePipeline's hasUnmergedRawSegments
		// check will route through Go keyframe merge path (Tier 4) as a raw frame dir.
		segments = append(segments, model.Recording{
			ID:          fmt.Sprintf("extracted_%s_%s", cameraID, string(codec)),
			CameraID:    cameraID,
			FilePath:    tmpDir,
			Format:      codec,
			MergeStatus: "", // unmerged raw segment
		})
		sourcesByGroup[codecGroupName(codec)] = groupSources
	}

	return segments, tmpDirs, sourcesByGroup, nil
}

// runPerCodecMerge groups segments by codec type and runs a separate merge
// pipeline for each group. This prevents mixing incompatible codecs (e.g.
// H264 + H265) in a single merge output.
//
// Codec grouping:
//   - Timelapse + AVI/MJPEG extracted frames → "jpeg" group
//   - H264 extracted frames → "h264" group
//   - H265 extracted frames → "h265" group
//
// Output naming:
//   - JPEG group: periodic_WINDOW.mp4
//   - H264 group: periodic_WINDOW_h264.mp4
//   - H265 group: periodic_WINDOW_h265.mp4
