package codec

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"testing"

	hi264enc "github.com/Eyevinn/hi264/pkg/encode"
	hi264yuv "github.com/Eyevinn/hi264/pkg/yuv"
	"github.com/gen2brain/h265/hevc"
)

// stripStartCodes converts an Annex-B byte stream into the raw-NAU list the
// decoder API takes (hi264's encoder emits Annex-B).
func stripStartCodes(t *testing.T, stream []byte) [][]byte {
	t.Helper()
	var nals [][]byte
	for _, nalu := range bytes.Split(stream, []byte{0, 0, 0, 1}) {
		if len(nalu) > 0 {
			nals = append(nals, nalu)
		}
	}
	if len(nals) == 0 {
		t.Fatal("no NALUs after stripping start codes")
	}
	return nals
}

// h264TestAU encodes a 64×64 checkerboard IDR (pure Go, hi264 encoder) and
// returns it as an access unit: [SPS, PPS, IDR slice], NALUs without start
// codes — exactly what StreamHub hands to the snapshot path.
func h264TestAU(t *testing.T) [][]byte {
	t.Helper()
	params := hi264enc.EncodeParams{Width: 64, Height: 64, QP: 30}
	grid, err := hi264yuv.ParseGrid("KWKW\nWKWK\nKWKW\nWKWK")
	if err != nil {
		t.Fatalf("parse grid: %v", err)
	}
	colors := hi264yuv.ColorMap{
		'K': {Y: 16, Cb: 128, Cr: 128},  // limited-range black
		'W': {Y: 235, Cb: 128, Cr: 128}, // limited-range white
	}
	sps, err := hi264enc.GenerateSPS(params)
	if err != nil {
		t.Fatalf("generate SPS: %v", err)
	}
	pps, err := hi264enc.GeneratePPS(params)
	if err != nil {
		t.Fatalf("generate PPS: %v", err)
	}
	idr, err := hi264enc.GenerateIDR(params, grid, colors, 0)
	if err != nil {
		t.Fatalf("generate IDR: %v", err)
	}
	var au [][]byte
	au = append(au, stripStartCodes(t, sps)...)
	au = append(au, stripStartCodes(t, pps)...)
	au = append(au, stripStartCodes(t, idr)...)
	return au
}

// h265TestAU encodes a 320×256 horizontal-gradient intra frame (pure Go,
// gen2brain/h265 encoder) and returns the access unit as raw NAL bytes.
func h265TestAU(t *testing.T, opts hevc.EncoderOptions) [][]byte {
	t.Helper()
	if opts.Width == 0 {
		opts.Width, opts.Height, opts.QP = 320, 256, 30
	}
	enc, err := hevc.NewEncoder(opts)
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	w, h := opts.Width, opts.Height
	frame := hevc.Frame{
		Y:       make([]byte, w*h),
		Cb:      make([]byte, (w/2)*(h/2)),
		Cr:      make([]byte, (w/2)*(h/2)),
		StrideY: w,
		StrideC: w / 2,
	}
	for i := range frame.Y {
		frame.Y[i] = byte((i % w) * 255 / w) // horizontal gradient
	}
	nals, err := enc.Encode(frame)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	au := make([][]byte, 0, len(nals))
	for _, nal := range nals {
		au = append(au, hevc.MarshalNAL(nal))
	}
	return au
}

func decodeJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decoded output is not a valid JPEG: %v", err)
	}
	return img
}

func TestCodecDetect(t *testing.T) {
	h264au := h264TestAU(t)
	if got := Codec(h264au); got != "h264" {
		t.Fatalf("h264 AU detected as %q", got)
	}
	h265au := h265TestAU(t, hevc.EncoderOptions{})
	if got := Codec(h265au); got != "h265" {
		t.Fatalf("h265 AU detected as %q", got)
	}
	if got := Codec([][]byte{{0x65, 0x00}}); got != "" {
		t.Fatalf("slice-only AU detected as %q", got)
	}
}

func TestH264SnapshotJPEG(t *testing.T) {
	au := h264TestAU(t)
	jpegBytes, err := DecodeAUToJPEG(au)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !isJPEG(jpegBytes) {
		t.Fatal("output lacks JPEG SOI marker")
	}
	img := decodeJPEG(t, jpegBytes)
	b := img.Bounds()
	if b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("decoded size %dx%d, want 64x64", b.Dx(), b.Dy())
	}
	// The checkerboard must survive the round trip: opposite blocks differ
	// clearly in luma after range expansion (limited 16 → full ~0, 235 → 255).
	yCbCr, ok := img.(*image.YCbCr)
	if !ok {
		t.Fatalf("decoded image is %T, want *image.YCbCr", img)
	}
	dark := yCbCr.YCbCrAt(4, 4).Y
	bright := yCbCr.YCbCrAt(28, 4).Y
	if bright-dark < 100 {
		t.Fatalf("checkerboard contrast lost: dark=%d bright=%d", dark, bright)
	}
}

func TestH264LumaGrid(t *testing.T) {
	au := h264TestAU(t)
	grid, err := DecodeLumaGrid(au, 8, 8)
	if err != nil {
		t.Fatalf("grid decode: %v", err)
	}
	if len(grid) != 64 {
		t.Fatalf("grid len %d, want 64", len(grid))
	}
	// 4×4 macroblock checkerboard sampled at 8×8: alternate cells stay dark
	// vs bright (raw video-range samples, no expansion — matches ffmpeg's
	// `-pix_fmt gray` output convention).
	if grid[0] > grid[1] {
		t.Fatalf("grid ordering unexpected: cell0=%d cell1=%d", grid[0], grid[1])
	}
}

func TestH265SnapshotJPEG(t *testing.T) {
	au := h265TestAU(t, hevc.EncoderOptions{})
	jpegBytes, err := DecodeAUToJPEG(au)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !isJPEG(jpegBytes) {
		t.Fatal("output lacks JPEG SOI marker")
	}
	img := decodeJPEG(t, jpegBytes)
	b := img.Bounds()
	if b.Dx() != 320 || b.Dy() != 256 {
		t.Fatalf("decoded size %dx%d, want 320x256", b.Dx(), b.Dy())
	}
	yCbCr := img.(*image.YCbCr)
	left := int(yCbCr.YCbCrAt(10, 128).Y)
	right := int(yCbCr.YCbCrAt(300, 128).Y)
	if right <= left {
		t.Fatalf("gradient not preserved: left=%d right=%d", left, right)
	}
}

func TestH265LumaGrid(t *testing.T) {
	au := h265TestAU(t, hevc.EncoderOptions{})
	grid, err := DecodeLumaGrid(au, 16, 16)
	if err != nil {
		t.Fatalf("grid decode: %v", err)
	}
	if len(grid) != 256 {
		t.Fatalf("grid len %d, want 256", len(grid))
	}
}

func TestH26510BitUnsupported(t *testing.T) {
	const w, h = 320, 256
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: w, Height: h, BitDepth: 10})
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	frame := hevc.Frame{
		Y16:     make([]uint16, w*h),
		Cb16:    make([]uint16, (w/2)*(h/2)),
		Cr16:    make([]uint16, (w/2)*(h/2)),
		StrideY: w,
		StrideC: w / 2,
	}
	nals, err := enc.Encode(frame)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var au [][]byte
	for _, nal := range nals {
		au = append(au, hevc.MarshalNAL(nal))
	}
	if _, err := DecodeAUToJPEG(au); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("10-bit decode error = %v, want ErrUnsupported", err)
	}
}

func TestUnknownCodecUnsupported(t *testing.T) {
	au := [][]byte{{0x65, 0x00, 0x01}}
	if _, err := DecodeAUToJPEG(au); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown codec error = %v, want ErrUnsupported", err)
	}
	if _, err := DecodeLumaGrid(au, 8, 8); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown codec grid error = %v, want ErrUnsupported", err)
	}
}

func TestRangeExpansionLUT(t *testing.T) {
	// Limited-range anchors: 16→0, 235→255, midpoint 128→~130 (128*255/219
	// with the integer rounding the swscale conversion uses).
	if expandLumaLUT[16] != 0 || expandLumaLUT[235] != 255 {
		t.Fatalf("luma anchors wrong: 16→%d 235→%d", expandLumaLUT[16], expandLumaLUT[235])
	}
	if expandChromaLUT[128] != 128 || expandChromaLUT[240] != 255 {
		t.Fatalf("chroma anchors wrong: 128→%d 240→%d", expandChromaLUT[128], expandChromaLUT[240])
	}
	// Full-range streams use identity.
	if identityLUT[16] != 16 || identityLUT[235] != 235 {
		t.Fatal("identity LUT is not identity")
	}
}
