package health

// Pure-Go decode-level deep check — the in-process counterpart of ffmpeg's
// `-v error -f null -` (#489's engine, #72 terminal line: no external binary
// on the deep-check hot path). Coverage by codec:
//
//   - H.265: full single-session decode (codec.H265StreamChecker) — inter
//     reference chains are exercised, FFmpeg-equivalent coverage.
//   - H.264: keyframe-only decode (codec.CheckH264Keyframe) — hi264
//     reconstructs IDR/P_Skip only; inter chains stay FFmpeg territory.
//
// Verdicts returned to the caller:
//
//	"ok"           — decoded clean within the sample budget
//	"decode_error" — decoder corruption or a malformed sample table
//	"unsupported"  — pure-Go cannot judge (exotic profile/chroma/codec);
//	                 the caller falls back to FFmpeg when configured
//	"vanished"     — the file disappeared mid-check (rolling merge race)
//	""             — ctx canceled (shutdown/timeout): never scored

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/codec"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/mediaprobe"
)

// deepCheckPureGo parses the segment, then decode-checks the video track
// from its first keyframe up to deepCheckSampleDur of stream.
func deepCheckPureGo(ctx context.Context, path string) (result, detail string) {
	seg, err := mediaprobe.ParseSegment(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "vanished", ""
		}
		if errors.Is(err, mediaprobe.ErrNoVideoTrack) {
			// Audio-only channel (pickup/mic over GB28181): there is no
			// video track to decode — "unsupported", not decode_error
			// (field case 2026-12-06: gb-…13600000003 audio-only segments
			// were scoring decode_error every hour).
			return "unsupported", "no video track"
		}
		// A moov that no longer parses is structure-probe territory
		// (probe_error), but at decode level it is also a hard failure —
		// ffmpeg would fail to open it all the same.
		return "decode_error", "parse: " + err.Error()
	}
	switch seg.Codec {
	case "h264", "h265":
	default:
		return "unsupported", "codec " + seg.Codec
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "vanished", ""
		}
		return "decode_error", "open: " + err.Error()
	}
	defer f.Close()

	start := -1
	for i := range seg.Samples {
		if seg.Samples[i].IsKeyFrame {
			start = i
			break
		}
	}
	if start < 0 {
		// No sync-sample anchor — decode cannot start from a clean point.
		return "unsupported", "no keyframe sample"
	}

	switch seg.Codec {
	case "h265":
		return deepCheckH265(ctx, f, seg, start)
	default:
		return deepCheckH264(ctx, f, seg, start)
	}
}

// sampleBudget walks samples from `start`, calling visit on each until
// deepCheckSampleDur of stream has been consumed or the samples end. It
// returns on ctx cancellation with ok=false and result "".
func sampleBudget(ctx context.Context, seg *mediaprobe.SegmentInfo, start int, visit func(i int) (result, detail string)) (result, detail string) {
	ts := time.Duration(seg.Timescale)
	if ts <= 0 {
		ts = 90000
	}
	var acc time.Duration
	for i := start; i < len(seg.Samples); i++ {
		if ctx.Err() != nil {
			return "", ""
		}
		s := seg.Samples[i]
		if s.Duration > 0 {
			acc += time.Duration(s.Duration) * time.Second / ts
		}
		if acc > deepCheckSampleDur {
			break
		}
		if res, det := visit(i); res != "" {
			return res, det
		}
	}
	return "", ""
}

// deepCheckH265 runs the full-chain session decode.
func deepCheckH265(ctx context.Context, f *os.File, seg *mediaprobe.SegmentInfo, start int) (result, detail string) {
	chk := codec.NewH265StreamChecker()
	// Parameter sets live in hvcC; seed the session before the first AU.
	// In-band copies later in the stream are fed as-is and are harmless.
	var ps [][]byte
	for _, p := range [][]byte{seg.VPS, seg.SPS, seg.PPS} {
		if len(p) > 0 {
			ps = append(ps, p)
		}
	}

	res, det := sampleBudget(ctx, seg, start, func(i int) (string, string) {
		nalus, err := readSampleNALUs(f, seg.Samples[i])
		if err != nil {
			return "decode_error", fmt.Sprintf("sample %d: %s", i, err.Error())
		}
		au := nalus
		if i == start && len(ps) > 0 {
			au = append(append([][]byte{}, ps...), nalus...)
		}
		if err := chk.FeedAU(au); err != nil {
			if errors.Is(err, codec.ErrUnsupported) {
				return "unsupported", err.Error()
			}
			// An error before ANY picture evaluated is far more likely an
			// unsupported profile (10-bit / 4:2:2 SPS rejects early) than
			// mid-stream corruption — hand it to the FFmpeg fallback
			// instead of scoring a false decode_error.
			if chk.Evaluated() == 0 && i == start {
				return "unsupported", err.Error()
			}
			return "decode_error", err.Error()
		}
		return "", ""
	})
	if res != "" {
		return res, det
	}
	chk.Flush()
	if chk.Evaluated() == 0 {
		return "unsupported", "no decodable picture"
	}
	return "ok", ""
}

// deepCheckH264 decodes keyframe AUs only (hi264 reconstructs IDR/P_Skip
// only — inter frames are out of the pure-Go decoder's scope by design).
func deepCheckH264(ctx context.Context, f *os.File, seg *mediaprobe.SegmentInfo, start int) (result, detail string) {
	var ps [][]byte
	if len(seg.SPS) > 0 {
		ps = append(ps, seg.SPS)
	}
	if len(seg.PPS) > 0 {
		ps = append(ps, seg.PPS)
	}

	evaluated := 0
	res, det := sampleBudget(ctx, seg, start, func(i int) (string, string) {
		// Keyframe-anchored budget: only decoded samples consume the
		// window (GOP spacing makes this a small fraction of the stream).
		if !seg.Samples[i].IsKeyFrame {
			return "", ""
		}
		nalus, err := readSampleNALUs(f, seg.Samples[i])
		if err != nil {
			return "decode_error", fmt.Sprintf("sample %d: %s", i, err.Error())
		}
		au := nalus
		if len(ps) > 0 {
			au = append(append([][]byte{}, ps...), nalus...)
		}
		if err := codec.CheckH264Keyframe(au); err != nil {
			// First keyframe: profile rejects and corruption are
			// indistinguishable — prefer the honest fallback.
			if evaluated == 0 {
				return "unsupported", err.Error()
			}
			return "decode_error", err.Error()
		}
		evaluated++
		return "", ""
	})
	if res != "" {
		return res, det
	}
	if evaluated == 0 {
		return "unsupported", "no decodable keyframe"
	}
	return "ok", ""
}

// readSampleNALUs reads one MP4 sample (length-prefixed NALUs, our muxer's
// 4-byte big-endian prefixes) and splits it into raw NALUs. Malformed
// prefixes mean mdat corruption — that IS a decode verdict, not an I/O skip.
func readSampleNALUs(f *os.File, s mediaprobe.SampleEntry) ([][]byte, error) {
	if s.Size < 4 {
		return nil, fmt.Errorf("sample too small (%d bytes)", s.Size)
	}
	buf := make([]byte, s.Size)
	if _, err := f.ReadAt(buf, s.Offset); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var out [][]byte
	for len(buf) > 0 {
		if len(buf) < 4 {
			return nil, errors.New("truncated NAL length prefix")
		}
		n := int(binary.BigEndian.Uint32(buf))
		buf = buf[4:]
		if n == 0 || n > len(buf) {
			return nil, fmt.Errorf("malformed NAL length prefix %d", n)
		}
		out = append(out, buf[:n])
		buf = buf[n:]
	}
	return out, nil
}
