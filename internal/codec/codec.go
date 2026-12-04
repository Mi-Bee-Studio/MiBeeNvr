// Package codec decodes single video frames in pure Go (CGO_ENABLED=0, no
// external binary): one Annex-B access unit (parameter sets + IDR/IRAP, NALUs
// without start codes — the StreamHub AU format) in, pixels out.
//
// Backends:
//   - H.264: Eyevinn/hi264 (IDR + P_Skip; pixel-parity with FFmpeg on its
//     golden suite). Full P/B-frame decoding is out of scope — the consumers
//     here (snapshot, pixel motion gate) work from keyframes only.
//   - H.265: gen2brain/h265 (byte-exact on the JCT-VC v1 conformance suite;
//     arm64 NEON + frame threads).
//
// Both backends accept 8-bit 4:2:0 progressive streams only; anything else
// returns ErrUnsupported and the caller falls back to the FFmpeg subprocess
// path (see internal/app wiring — FFmpeg stays the fallback, never the
// primary).
package codec

import (
	"bytes"
	"errors"
)

// ErrUnsupported reports a stream the pure-Go decoders reject (unknown
// codec, exotic chroma format or bit depth, undecodable AU). Callers fall
// back to the FFmpeg path on it.
var ErrUnsupported = errors.New("codec: stream unsupported by pure-Go decoder")

// jpegQuality mirrors the previous FFmpeg pipeline's `-q:v 3` output quality.
const jpegQuality = 90

// Codec identifies the access unit's codec from parameter-set NAL types:
// "h264" (SPS NAL type 7), "h265" (HEVC SPS NAL type 33), or "" (unknown —
// MJPEG and friends).
func Codec(au [][]byte) string {
	for _, nalu := range au {
		if len(nalu) == 0 {
			continue
		}
		if nalu[0]&0x1F == 7 {
			return "h264"
		}
		if nalu[0]&0x80 != 0 {
			continue
		}
		if (nalu[0]>>1)&0x3F == 33 {
			return "h265"
		}
	}
	return ""
}

// DecodeAUToJPEG decodes the access unit into a single JPEG image. Limited-
// range samples are expanded to JPEG's full range (matching what the FFmpeg
// `-c:v mjpeg` path produced); streams that declare full range pass through.
func DecodeAUToJPEG(au [][]byte) ([]byte, error) {
	switch Codec(au) {
	case "h264":
		return decodeH264JPEG(au)
	case "h265":
		return decodeH265JPEG(au)
	default:
		return nil, ErrUnsupported
	}
}

// DecodeLumaGrid decodes the access unit and downsamples its luma plane to a
// gridW×gridH grayscale grid. Samples stay in the stream's video range (no
// expansion) — the same convention as `ffmpeg -pix_fmt gray` rawvideo, so
// pixel-gate motion calibration carries over unchanged.
func DecodeLumaGrid(au [][]byte, gridW, gridH int) ([]byte, error) {
	switch Codec(au) {
	case "h264":
		return decodeH264LumaGrid(au, gridW, gridH)
	case "h265":
		return decodeH265LumaGrid(au, gridW, gridH)
	default:
		return nil, ErrUnsupported
	}
}

// jpegMagic is the JPEG SOI marker; tests and callers sanity-check output.
var jpegMagic = []byte{0xFF, 0xD8}

// isJPEG reports whether b starts with the JPEG SOI marker.
func isJPEG(b []byte) bool {
	return bytes.HasPrefix(b, jpegMagic)
}
