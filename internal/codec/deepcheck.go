package codec

import (
	"fmt"

	"github.com/gen2brain/h265/hevc"
)

// Deep-check primitives: decode-path integrity verification for recordings —
// the pure-Go counterpart of ffmpeg's `-v error -f null -` deep check
// (#489's engine, #72 terminal line). They exercise the decode chain only:
// no pixel conversion, no JPEG encode, output discarded.

// H265StreamChecker decode-checks a contiguous access-unit stream through
// ONE decoder session, so inter-frame reference chains are actually
// exercised — the corruption class the FFmpeg deep check catches (missing /
// duplicate POC, broken slice references) and what per-AU fresh-decoder
// calls (DecodeAUToJPEG & friends) cannot see.
type H265StreamChecker struct {
	d         *hevc.Decoder
	evaluated int // AUs that produced at least one non-corrupt picture
}

// NewH265StreamChecker starts a fresh decode session.
func NewH265StreamChecker() *H265StreamChecker {
	return &H265StreamChecker{d: &hevc.Decoder{}}
}

// Evaluated reports how many AUs produced a decodable (non-corrupt) picture
// so far — the health engine uses it to tell "stream unsupported" from
// "corruption found".
func (c *H265StreamChecker) Evaluated() int { return c.evaluated }

// FeedAU feeds one AU (NALUs without start codes, the StreamHub format).
// nil means the AU decoded cleanly so far. ErrUnsupported marks a stream the
// pure-Go decoder cannot handle (fallback territory); any other error is a
// hard decode failure or a corrupt picture completing on this AU's slices —
// the deep check's decode_error verdict. Pictures buffered at the very end
// of the stream complete via Flush and are NOT scored there: a segment that
// ends mid-frame is normal, not corruption.
func (c *H265StreamChecker) FeedAU(au [][]byte) error {
	for _, nalu := range au {
		if len(nalu) == 0 {
			continue
		}
		nu, ok := hevc.ParseNAL(nalu)
		if !ok {
			return fmt.Errorf("%w: h265 malformed NAL", ErrUnsupported)
		}
		pics, err := c.d.DecodeNAL(nu)
		if err != nil {
			return fmt.Errorf("codec: h265 deep check: %w", err)
		}
		for _, p := range pics {
			if p == nil {
				continue
			}
			if p.Corrupt {
				return fmt.Errorf("codec: h265 deep check: corrupt picture (reference chain)")
			}
			c.evaluated++
		}
	}
	return nil
}

// Flush completes pictures buffered at end of stream. Corrupt stragglers are
// ignored (truncated tail), decodable ones count toward Evaluated.
func (c *H265StreamChecker) Flush() {
	for _, p := range c.d.Flush() {
		if p != nil && !p.Corrupt {
			c.evaluated++
		}
	}
}

// CheckH264Keyframe decode-checks one keyframe AU (parameter sets + IDR
// slices) through a fresh hi264 session and discards the picture. hi264
// reconstructs IDR and P_Skip frames only, so the H.264 deep check built on
// this is keyframe-only coverage; inter-frame chains remain FFmpeg fallback
// territory.
func CheckH264Keyframe(au [][]byte) error {
	if _, err := decodeH264IDR(au); err != nil {
		return err
	}
	return nil
}
