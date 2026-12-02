package mediaprobe

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/abema/go-mp4"
)

var logger = slog.Default().With("component", "mediaprobe")

// ErrNoVideoTrack reports an MP4 whose tracks are all non-video (an audio-only
// segment — e.g. a pickup/mic channel). Callers that record video integrity
// must tell this apart from a corrupt file: an audio-only segment is the
// expected product of such a channel, not a probe failure.
var ErrNoVideoTrack = errors.New("no video track found")

// SegmentInfo contains parsed metadata and sample table from an MP4 segment.
// EffectiveDuration returns the playable span of the segment: the larger of
// the movie-header duration and the sum of the sample-table durations. Merged
// or fragmented outputs occasionally carry a stub mdhd (seen on M5: 22ms for a
// row that claims 698s) while their sample table is intact (#1297), so the
// header alone under-reports what a player can actually reach.
func (s *SegmentInfo) EffectiveDuration() time.Duration {
	if s == nil {
		return 0
	}
	var sum time.Duration
	if s.Timescale > 0 {
		for _, smp := range s.Samples {
			sum += time.Duration(float64(smp.Duration) / float64(s.Timescale) * float64(time.Second))
		}
	}
	if sum > s.TotalDuration {
		return sum
	}
	return s.TotalDuration
}

type SegmentInfo struct {
	Codec         string // "h264" or "h265"
	SPS           []byte // H.264 only
	PPS           []byte // H.264 only
	VPS           []byte // H.265 only
	Timescale     uint32
	SampleCount   int
	TotalDuration time.Duration
	Width, Height uint32 // display dimensions in pixels (tkhd); 0 when absent
	MdatOffset    int64  // file offset of mdat box header
	MdatSize      int64  // total mdat box size including header
	Samples       []SampleEntry
	FilePath      string // source file path for data reading
	// KeyframesFromStss reports that Samples' IsKeyFrame flags were populated
	// from the file's sync-sample table (complete + exact). False means the
	// flags were NOT probed (ParseSegmentNoProbe on an stss-less file) and the
	// caller must derive keyframes itself.
	KeyframesFromStss bool

	// Audio track fields (populated when segment contains audio).
	HasAudio         bool
	AudioConfig      []byte // AAC AudioSpecificConfig bytes (empty for G.711)
	AudioCodec       string // "aac" or "g711" (empty if unknown/legacy)
	G711MULaw        bool   // true=μ-law, false=A-law (only valid when AudioCodec=="g711")
	AudioTimescale   uint32
	AudioSampleCount int
	AudioSamples     []SampleEntry
}

// SampleEntry describes a single media sample within mdat.
type SampleEntry struct {
	Offset     int64  // absolute file offset of sample data
	Size       uint32 // size of sample data
	Duration   uint32 // in timescale units
	IsKeyFrame bool
}

// trackAccum collects per-track data during MP4 box structure walking.
type trackAccum struct {
	handlerType [4]byte // 'vide' or 'soun'
	timescale   uint32

	// Video codec fields
	codec    string
	sps, pps []byte
	vps      []byte

	// Audio codec fields
	audioConfig []byte
	audioCodec  string // "g711" if detected from ulaw/alaw sample entry
	g711MULaw   bool   // true=μ-law, false=A-law

	// Track display dimensions from tkhd (raw 16.16 fixed-point).
	width, height uint32

	// Sample table fields
	sttsEntries []mp4.SttsEntry
	stszSizes   []uint32 // per-sample sizes (used when SampleSize == 0)
	stszUniform uint32   // uniform size (when SampleSize != 0)
	sampleCount uint32
	stscEntries []mp4.StscEntry
	stcoOffsets []uint32
	co64Offsets []uint64
	stssSamples []uint32 // sync-sample numbers (1-indexed), when present
}

// ParseSegment reads an MP4 file and extracts codec config, sample tables,
// and mdat location, including per-sample keyframe flags (from stss when the
// file has one, else by probing each sample's first NAL header byte).
// Uses file seeking — does not load the entire file.
func ParseSegment(filePath string) (*SegmentInfo, error) {
	return parseSegment(filePath, true)
}

// ParseSegmentNoProbe is ParseSegment WITHOUT the byte-probing keyframe pass:
// IsKeyFrame is only filled when the file carries a sync-sample table (stss).
// For stss-less files the caller owns keyframe detection (e.g. the VOD
// fragmenter probes lazily at candidate cut points instead of scanning the
// whole media data — a full probe pass costs minutes on slow spinning disks).
func ParseSegmentNoProbe(filePath string) (*SegmentInfo, error) {
	return parseSegment(filePath, false)
}

func parseSegment(filePath string, probeKeyframes bool) (*SegmentInfo, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	// Get file size for validation against corrupted box headers.
	fileInfo, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat: %w", err)
	}
	fileSize := fileInfo.Size()

	// Log at DEBUG if segment was recently modified — may still be actively written.
	// This is extremely common (merge scans run frequently) and not actionable; demoted
	// from WARN to avoid 400+/hour log noise. The parser handles it correctly by reading
	// what's available.
	if time.Since(fileInfo.ModTime()) < 2*time.Second {
		logger.Debug("segment appears to be actively written, parsing may be unsafe",
			"file_path", filePath, "mod_time", fileInfo.ModTime())
	}

	// Per-track accumulators.
	var (
		mdatOffset int64
		mdatSize   int64
		tracks     []*trackAccum
		current    *trackAccum
	)

	_, err = mp4.ReadBoxStructure(f, func(h *mp4.ReadHandle) (interface{}, error) {
		boxType := h.BoxInfo.Type.String()

		// Skip mdat at any nesting level — it can be very large and must
		// never be loaded into memory. Record its offset/size for later seeking.
		if boxType == "mdat" {
			if len(h.Path) == 1 { // top-level mdat
				mdatOffset = int64(h.BoxInfo.Offset)
				mdatSize = int64(h.BoxInfo.Size)
			}
			return nil, nil
		}

		// Track new trak boxes — creates a new accumulator per trak.
		// DFS order ensures children of trak N are processed before trak N+1.
		if boxType == "trak" {
			current = &trackAccum{}
			tracks = append(tracks, current)
			return h.Expand()
		}

		// Validate box size against file size to catch corrupted headers.
		if h.BoxInfo.Size > uint64(fileSize) {
			return nil, fmt.Errorf("box %q claims size %d but file is only %d bytes",
				boxType, h.BoxInfo.Size, fileSize)
		}

		// Detect G.711 audio sample entry types (ulaw/alaw are not registered
		// in go-mp4, so IsSupportedType would skip them). Do NOT call Expand()
		// on these — they are unregistered box types and expanding them makes
		// go-mp4 try ReadPayload on children, which returns ErrBoxInfoNotFound
		// and aborts the entire box traversal (breaking stco/co64 reads for the
		// same track). Returning nil,nil skips this box and continues parsing
		// siblings, which is all we need (codec is already recorded above).
		if current != nil && (boxType == "ulaw" || boxType == "alaw") {
			current.audioCodec = "g711"
			current.g711MULaw = boxType == "ulaw"
			return nil, nil
		}
		// Detect Opus audio sample entry ("Opus" is registered in go-mp4 as
		// an AnyTypeBoxDef, so IsSupportedType returns true. But the dOps
		// child box doesn't populate audioConfig, so we mark it manually.)
		// Do NOT Expand() — dOps may be unregistered and Expand would abort
		// traversal with ErrBoxInfoNotFound (same class of bug as ulaw above).
		if current != nil && boxType == "Opus" {
			current.audioCodec = "opus"
			return nil, nil
		}
		if !h.BoxInfo.IsSupportedType() {
			return nil, nil
		}

		box, _, err := h.ReadPayload()
		if err != nil {
			return nil, err
		}

		// Only accumulate data when inside a trak.
		if current == nil {
			return h.Expand()
		}

		switch b := box.(type) {
		case *mp4.Hdlr:
			current.handlerType = b.HandlerType

		case *mp4.Tkhd:
			current.width = b.Width   // 16.16 fixed-point
			current.height = b.Height // 16.16 fixed-point

		case *mp4.Mdhd:
			current.timescale = b.Timescale

		case *mp4.Stts:
			current.sttsEntries = b.Entries

		case *mp4.Stsz:
			current.sampleCount = b.SampleCount
			if b.SampleSize != 0 {
				current.stszUniform = b.SampleSize
			} else {
				current.stszSizes = b.EntrySize
			}

		case *mp4.Stsc:
			current.stscEntries = b.Entries

		case *mp4.Stss:
			current.stssSamples = b.SampleNumber

		case *mp4.Stco:
			current.stcoOffsets = b.ChunkOffset

		case *mp4.Co64:
			current.co64Offsets = b.ChunkOffset

		case *mp4.AVCDecoderConfiguration:
			current.codec = "h264"
			if len(b.SequenceParameterSets) > 0 {
				current.sps = make([]byte, len(b.SequenceParameterSets[0].NALUnit))
				copy(current.sps, b.SequenceParameterSets[0].NALUnit)
			}
			if len(b.PictureParameterSets) > 0 {
				current.pps = make([]byte, len(b.PictureParameterSets[0].NALUnit))
				copy(current.pps, b.PictureParameterSets[0].NALUnit)
			}

		case *mp4.HvcC:
			current.codec = "h265"
			for _, arr := range b.NaluArrays {
				if len(arr.Nalus) == 0 {
					continue
				}
				nal := arr.Nalus[0].NALUnit
				switch arr.NaluType {
				case 32: // VPS
					current.vps = make([]byte, len(nal))
					copy(current.vps, nal)
				case 33: // SPS
					current.sps = make([]byte, len(nal))
					copy(current.sps, nal)
				case 34: // PPS
					current.pps = make([]byte, len(nal))
					copy(current.pps, nal)
				}
			}

		case *mp4.Esds:
			for _, d := range b.Descriptors {
				if d.Tag == mp4.DecSpecificInfoTag && len(d.Data) > 0 {
					current.audioConfig = make([]byte, len(d.Data))
					copy(current.audioConfig, d.Data)
				}
			}
		}

		// Leaf sample tables and codec descriptors have no children by
		// definition — expanding them walks the remaining payload
		// (boxSize − parsed fields) as child boxes. Classic merge output
		// is always tight so that walk sees zero bytes, but the #853
		// append bucket reserves capacity slots in these tables: the zero
		// padding then parses as a phantom box with size 0 (which MP4
		// defines as "extends to EOF") and aborts the whole traversal.
		switch box.(type) {
		case *mp4.Stts, *mp4.Stsc, *mp4.Stss, *mp4.Stco, *mp4.Co64,
			*mp4.Stsz, *mp4.AVCDecoderConfiguration, *mp4.HvcC, *mp4.Esds:
			return nil, nil
		}
		return h.Expand()
	})
	if err != nil {
		return nil, fmt.Errorf("parse MP4: %w", err)
	}

	// Identify video and audio tracks.
	var videoTrack, audioTrack *trackAccum
	for _, tr := range tracks {
		if bytes.Equal(tr.handlerType[:], []byte("soun")) {
			audioTrack = tr
		} else {
			// Default to video for 'vide' or any unrecognized handler.
			videoTrack = tr
		}
	}

	if videoTrack == nil {
		return nil, ErrNoVideoTrack
	}
	if videoTrack.timescale == 0 {
		return nil, fmt.Errorf("no mdhd box found")
	}
	if videoTrack.sampleCount == 0 {
		return nil, fmt.Errorf("no samples in segment")
	}

	videoSamples, err := buildTrackSamples(videoTrack)
	if err != nil {
		return nil, fmt.Errorf("build video samples: %w", err)
	}

	// Detect keyframes in video samples. A sync-sample table (stss) is the
	// fast path — no media bytes need to be read. Without stss, byte-probe
	// each sample's first NAL header (sequential windowed reads) — skippable
	// via ParseSegmentNoProbe for callers with their own lazy strategy.
	keyframesFromStss := len(videoTrack.stssSamples) > 0
	if keyframesFromStss {
		if err := markKeyframesFromStss(videoSamples, videoTrack.stssSamples); err != nil {
			return nil, fmt.Errorf("mark keyframes from stss: %w", err)
		}
	} else if probeKeyframes {
		if err := detectKeyframes(f, videoSamples, videoTrack.codec); err != nil {
			return nil, fmt.Errorf("detect keyframes: %w", err)
		}
	}

	// Validate per-sample bounds.
	for i, s := range videoSamples {
		if s.Offset < 0 || s.Offset >= fileSize {
			return nil, fmt.Errorf("video sample %d has invalid offset %d (file size %d)", i, s.Offset, fileSize)
		}
		if s.Size == 0 {
			return nil, fmt.Errorf("video sample %d has zero size", i)
		}
		if s.Offset+int64(s.Size) > fileSize {
			return nil, fmt.Errorf("video sample %d at offset %d with size %d exceeds file size %d", i, s.Offset, s.Size, fileSize)
		}
	}

	// Validate mdat box location.
	if mdatOffset <= 0 || mdatSize <= 0 {
		return nil, fmt.Errorf("invalid mdat box: offset=%d, size=%d", mdatOffset, mdatSize)
	}
	if mdatOffset+mdatSize > fileSize {
		return nil, fmt.Errorf("mdat box at offset %d with size %d exceeds file size %d", mdatOffset, mdatSize, fileSize)
	}

	// Calculate total video duration from stts.
	totalDur := time.Duration(0)
	for _, e := range videoTrack.sttsEntries {
		totalDur += time.Duration(e.SampleCount) * time.Duration(e.SampleDelta) * time.Second / time.Duration(videoTrack.timescale)
	}

	info := &SegmentInfo{
		Codec:             videoTrack.codec,
		SPS:               videoTrack.sps,
		PPS:               videoTrack.pps,
		VPS:               videoTrack.vps,
		Timescale:         videoTrack.timescale,
		SampleCount:       len(videoSamples),
		TotalDuration:     totalDur,
		Width:             videoTrack.width >> 16,
		Height:            videoTrack.height >> 16,
		MdatOffset:        mdatOffset,
		MdatSize:          mdatSize,
		Samples:           videoSamples,
		FilePath:          filePath,
		KeyframesFromStss: keyframesFromStss,
	}

	// Build audio sample entries if audio track present.
	// Opus tracks carry no audioConfig (the dOps payload is not parsed — see
	// the Opus case above), so the empty-config guard must exempt them the
	// same way it exempts G.711; otherwise every Opus recording parses as
	// video-only and the merge pipeline silently drops its audio (#369).
	if audioTrack != nil && audioTrack.sampleCount > 0 &&
		(len(audioTrack.audioConfig) > 0 || audioTrack.audioCodec == "g711" || audioTrack.audioCodec == "opus") {
		audioSamples, err := buildTrackSamples(audioTrack)
		if err != nil {
			return nil, fmt.Errorf("build audio samples: %w", err)
		}

		info.HasAudio = true
		info.AudioConfig = audioTrack.audioConfig
		info.AudioCodec = audioTrack.audioCodec
		info.G711MULaw = audioTrack.g711MULaw
		info.AudioTimescale = audioTrack.timescale
		info.AudioSampleCount = len(audioSamples)
		info.AudioSamples = audioSamples
	}

	return info, nil
}

// ParseSegmentDurationOnly reads ONLY the duration from an MP4 file's stts box,
// skipping the expensive per-sample building (buildTrackSamples, detectKeyframes,
// bounds validation) that ParseSegment performs. For a 1-hour segment with ~100K
// samples, ParseSegment spends most of its time on sample processing that a
// duration-only caller doesn't need. This function is ~100× faster.
//
// It walks the same box structure as ParseSegment but returns as soon as it has
// the video track's timescale + stts entries (enough to compute total duration).
// Returns the duration in seconds.
func ParseSegmentDurationOnly(filePath string) (float64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return 0, fmt.Errorf("open: %w", err)
	}
	defer f.Close()

	type durTrack struct {
		timescale uint32
		stts      []mp4.SttsEntry
		isVideo   bool
		hasTime   bool
	}
	var tracks []*durTrack
	var current *durTrack

	_, err = mp4.ReadBoxStructure(f, func(h *mp4.ReadHandle) (interface{}, error) {
		boxType := h.BoxInfo.Type.String()

		// Skip mdat entirely — never load it.
		if boxType == "mdat" {
			return nil, nil
		}

		if boxType == "trak" {
			current = &durTrack{}
			tracks = append(tracks, current)
			return h.Expand()
		}

		// Outside a trak: expand to find traks.
		if current == nil {
			return h.Expand()
		}

		// Inside a trak: we need to expand container boxes (mdia, minf, stbl)
		// to reach the leaf boxes (mdhd, hdlr, stts) nested within them.
		// Only ReadPayload on leaf boxes we care about; expand everything else.
		switch boxType {
		case "mdhd", "hdlr", "stts":
			// Leaf boxes we want to read — fall through to ReadPayload below.
		case "mdia", "minf", "stbl", "dinf":
			// Container boxes — expand to reach their children.
			return h.Expand()
		default:
			// Unknown/irrelevant box — skip (don't expand, don't read).
			return nil, nil
		}

		if !h.BoxInfo.IsSupportedType() {
			return nil, nil
		}

		box, _, err := h.ReadPayload()
		if err != nil {
			return nil, err
		}

		switch b := box.(type) {
		case *mp4.Mdhd:
			current.timescale = b.Timescale
			current.hasTime = b.Timescale > 0
		case *mp4.Stts:
			current.stts = b.Entries
		case *mp4.Hdlr:
			// 'vide' handler = video track; 'soun' = audio
			current.isVideo = !bytes.Equal(b.HandlerType[:], []byte("soun"))
		}
		return nil, nil
	})
	if err != nil {
		return 0, fmt.Errorf("parse: %w", err)
	}

	// Find the video track (first non-audio, or first track if unknown).
	var video *durTrack
	for _, tr := range tracks {
		if tr.isVideo {
			video = tr
			break
		}
	}
	if video == nil && len(tracks) > 0 {
		video = tracks[0] // fallback
	}
	if video == nil || !video.hasTime || video.timescale == 0 {
		return 0, fmt.Errorf("no video track with timescale found")
	}

	// Sum stts entries: duration = Σ(count × delta) / timescale
	var totalUnits uint64
	for _, e := range video.stts {
		totalUnits += uint64(e.SampleCount) * uint64(e.SampleDelta)
	}
	return float64(totalUnits) / float64(video.timescale), nil
}

// from a track accumulator's sample tables.
func buildTrackSamples(tr *trackAccum) ([]SampleEntry, error) {
	stszSizes := tr.stszSizes
	if tr.stszUniform != 0 {
		stszSizes = make([]uint32, tr.sampleCount)
		for i := range stszSizes {
			stszSizes[i] = tr.stszUniform
		}
	}

	// Merge chunk offsets: prefer stco, fallback to co64.
	chunkOffsets := make([]int64, 0, len(tr.stcoOffsets)+len(tr.co64Offsets))
	for _, off := range tr.stcoOffsets {
		chunkOffsets = append(chunkOffsets, int64(off))
	}
	if len(tr.co64Offsets) > 0 {
		chunkOffsets = chunkOffsets[:0]
		for _, off := range tr.co64Offsets {
			chunkOffsets = append(chunkOffsets, int64(off))
		}
	}

	return buildSampleEntries(stszSizes, tr.stscEntries, chunkOffsets, tr.sttsEntries)
}

// buildSampleEntries computes per-sample file offsets, sizes, and durations
// from the stsz, stsc, stco/co64, and stts tables.
func buildSampleEntries(
	sizes []uint32,
	stsc []mp4.StscEntry,
	chunkOffsets []int64,
	stts []mp4.SttsEntry,
) ([]SampleEntry, error) {
	n := len(sizes)
	if n == 0 {
		return nil, nil
	}
	if len(stsc) == 0 {
		return nil, fmt.Errorf("no stsc entries")
	}

	if stsc[0].SampleDescriptionIndex != 1 {
		return nil, fmt.Errorf("stsc SampleDescriptionIndex must be 1, got %d", stsc[0].SampleDescriptionIndex)
	}
	if len(chunkOffsets) == 0 {
		return nil, fmt.Errorf("no chunk offsets")
	}

	samples := make([]SampleEntry, n)

	// Validate stts total count matches stsz sample count.
	if len(stts) > 0 {
		var totalDurCount uint32
		for _, e := range stts {
			totalDurCount += e.SampleCount
		}
		if int(totalDurCount) != n {
			return nil, fmt.Errorf("stts total sample count %d does not match stsz count %d", totalDurCount, n)
		}
	}

	// --- Durations from stts (run-length encoded). ---
	if len(stts) > 0 {
		durIdx := 0
		durRemaining := stts[0].SampleCount
		for i := range n {
			for durRemaining == 0 && durIdx+1 < len(stts) {
				durIdx++
				durRemaining = stts[durIdx].SampleCount
			}
			if durRemaining > 0 {
				samples[i].Duration = stts[durIdx].SampleDelta
				durRemaining--
			}
		}
	}

	// --- File offsets from stsc + stco + stsz. ---
	// stsc entries are sorted by FirstChunk (1-indexed).
	sampleIdx := 0
	for i, entry := range stsc {
		firstChunk := int(entry.FirstChunk)
		samplesPerChunk := int(entry.SamplesPerChunk)

		var lastChunk int
		if i+1 < len(stsc) {
			lastChunk = int(stsc[i+1].FirstChunk) - 1
		} else {
			lastChunk = len(chunkOffsets)
		}

		for chunkNum := firstChunk; chunkNum <= lastChunk; chunkNum++ {
			if chunkNum < 1 || chunkNum-1 >= len(chunkOffsets) || sampleIdx >= n {
				break
			}
			chunkOff := chunkOffsets[chunkNum-1]
			offsetInChunk := int64(0)

			for s := 0; s < samplesPerChunk && sampleIdx < n; s++ {
				samples[sampleIdx].Offset = chunkOff + offsetInChunk
				samples[sampleIdx].Size = sizes[sampleIdx]
				offsetInChunk += int64(sizes[sampleIdx])
				sampleIdx++
			}
		}
	}

	if sampleIdx != n {
		return nil, fmt.Errorf("sample count mismatch: got %d from stsc, expected %d from stsz", sampleIdx, n)
	}

	// Validate temporal ordering: cumulative PTS must be monotonically non-decreasing.
	var cumPTS uint64
	for i := range samples {
		if cumPTS+uint64(samples[i].Duration) > uint64(^uint32(0)) {
			return nil, fmt.Errorf("temporal ordering violation at sample %d: PTS overflow", i)
		}
		cumPTS += uint64(samples[i].Duration)
	}

	return samples, nil
}

// markKeyframesFromStss sets IsKeyFrame from a sync-sample table (1-indexed
// sample numbers). Out-of-range entries are an error — a corrupt stss must not
// silently produce a wrong keyframe map.
func markKeyframesFromStss(samples []SampleEntry, stssSamples []uint32) error {
	n := uint32(len(samples))
	for _, num := range stssSamples {
		if num < 1 || num > n {
			return fmt.Errorf("stss entry %d out of range (1..%d)", num, n)
		}
		samples[num-1].IsKeyFrame = true
	}
	return nil
}

// detectKeyframes reads the first bytes of each sample's NAL data to determine
// if it's a keyframe (IDR for H.264, IRAP for H.265).
//
// Samples are laid out in ascending file-offset order (per-track chunk layout),
// so the probe walks the media data sequentially in large windows instead of
// issuing one tiny ReadAt per sample. A 1-hour recording has ~90k samples —
// per-sample 6-byte reads cost ~13 CPU-seconds in syscall overhead alone on
// ARM (verified on the Banana Pi: a 9-file day kept the process in D-state for
// minutes); windowed 1MB reads cut the syscall count ~200x with identical
// results.
func detectKeyframes(f *os.File, samples []SampleEntry, codec string) error {
	if len(samples) == 0 || codec == "" {
		return nil
	}

	const window = 1 << 20
	buf := make([]byte, window)
	var winStart, winEnd int64 // file range currently buffered in buf

	var readErr error
	probe := func(i int) {
		s := &samples[i]
		if s.Size < 5 {
			return
		}
		off := s.Offset
		if off < winStart || off+6 > winEnd {
			n, err := f.ReadAt(buf, off)
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				readErr = fmt.Errorf("read sample %d at offset %d: %w", i, off, err)
				return
			}
			winStart, winEnd = off, off+int64(n)
		}
		if off+6 > winEnd {
			return // short read at EOF — skip this sample
		}
		pos := off - winStart
		// buf[pos:pos+4] = NAL length prefix (big-endian).
		// buf[pos+4] = first byte of NAL unit (for both H.264 and H.265).
		switch codec {
		case "h264":
			nalType := buf[pos+4] & 0x1F
			s.IsKeyFrame = (nalType == 5) || (nalType == 7) || (nalType == 8) // IDR, SPS, or PPS
		case "h265":
			// H.265 NAL header: forbidden_zero_bit(1) + nal_unit_type(6) + nuh_layer_id(6) + nuh_temporal_id_plus1(3).
			// Type is in bits 1-6 of the first NAL header byte.
			nalType := (uint16(buf[pos+4]) >> 1) & 0x3F
			s.IsKeyFrame = (nalType >= 16 && nalType <= 21) // IRAP: BLA/IDR/CRA
		}
	}

	for i := range samples {
		probe(i)
		if readErr != nil {
			return readErr
		}
	}

	return nil
}
