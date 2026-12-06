package codec

import (
	"errors"
	"testing"

	"github.com/gen2brain/h265/hevc"
)

// multiFrameH265AUs encodes `n` intra frames through one encoder and returns
// the per-AU NAL lists (param sets + slice, no start codes).
func multiFrameH265AUs(t *testing.T, n int) [][][]byte {
	t.Helper()
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: 64, Height: 64, QP: 30})
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	w, h := 64, 64
	aus := make([][][]byte, 0, n)
	for i := range n {
		frame := hevc.Frame{
			Y:       make([]byte, w*h),
			Cb:      make([]byte, (w/2)*(h/2)),
			Cr:      make([]byte, (w/2)*(h/2)),
			StrideY: w,
			StrideC: w / 2,
		}
		for j := range frame.Y {
			frame.Y[j] = byte((j*255/w + i*40) % 256) // gradient shifts per frame
		}
		nals, err := enc.Encode(frame)
		if err != nil {
			t.Fatalf("encode frame %d: %v", i, err)
		}
		au := make([][]byte, 0, len(nals))
		for _, nal := range nals {
			au = append(au, hevc.MarshalNAL(nal))
		}
		aus = append(aus, au)
	}
	return aus
}

// TestH265StreamChecker_SessionDecodes feeds several real encoder AUs through
// one session — each completes a decodable picture, and the session keeps
// DPB state across AUs (the property per-AU fresh-decoder calls lack).
func TestH265StreamChecker_SessionDecodes(t *testing.T) {
	aus := multiFrameH265AUs(t, 3)
	chk := NewH265StreamChecker()
	for i, au := range aus {
		if err := chk.FeedAU(au); err != nil {
			t.Fatalf("FeedAU %d: %v", i, err)
		}
	}
	chk.Flush()
	if got := chk.Evaluated(); got != 3 {
		t.Fatalf("evaluated AUs = %d, want 3", got)
	}
}

// TestH265StreamChecker_CorruptSliceIsDecodeError truncates a middle AU's
// slice payload — the bitstream underflows (or leaves CTUs incomplete, which
// surface when the next slice starts) and the session must report a decode
// failure, not ErrUnsupported ("cannot judge"). A single flipped entropy byte
// is deliberately NOT asserted: CABAC decodes *something* from it and neither
// this decoder nor ffmpeg -v error flags it.
func TestH265StreamChecker_CorruptSliceIsDecodeError(t *testing.T) {
	aus := multiFrameH265AUs(t, 3)
	slice := aus[1][len(aus[1])-1]
	if len(slice) < 16 {
		t.Fatalf("slice NAL too short to corrupt (%d bytes)", len(slice))
	}
	truncated := make([][]byte, len(aus[1]))
	copy(truncated, aus[1])
	truncated[len(truncated)-1] = append([]byte{}, slice[:12]...)

	chk := NewH265StreamChecker()
	if err := chk.FeedAU(aus[0]); err != nil {
		t.Fatalf("FeedAU 0: %v", err)
	}
	err := chk.FeedAU(truncated)
	if err == nil {
		err = chk.FeedAU(aus[2]) // incomplete-CTU detection lands on the next slice
	}
	if err == nil {
		t.Fatal("structurally corrupted slice decoded without error")
	}
	if errors.Is(err, ErrUnsupported) {
		t.Fatal("corruption must not be classified ErrUnsupported")
	}
}

// TestCheckH264Keyframe exercises the H.264 keyframe primitive with a real
// hi264-encoded IDR; a corrupted slice must fail.
func TestCheckH264Keyframe(t *testing.T) {
	au := h264TestAU(t)
	if err := CheckH264Keyframe(au); err != nil {
		t.Fatalf("keyframe decode: %v", err)
	}

	bad := make([][]byte, len(au))
	for i, nalu := range au {
		bad[i] = append([]byte{}, nalu...)
	}
	last := len(bad) - 1
	if len(bad[last]) < 5 {
		t.Fatalf("IDR NAL too short to corrupt")
	}
	bad[last][3] ^= 0xFF
	if err := CheckH264Keyframe(bad); err == nil {
		t.Fatal("corrupted IDR decoded without error")
	}
}
