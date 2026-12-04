package codec

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"

	hi264frame "github.com/Eyevinn/hi264/pkg/frame"
	"github.com/gen2brain/h265/hevc"
)

// plane is a decoded 8-bit 4:2:0 frame normalized to (w,h) display
// dimensions; per-plane strides and crop offsets are applied on read.
type plane struct {
	y, cb, cr    []byte
	strideY      int
	strideC      int
	w, h         int // display (cropped) dimensions
	cropX, cropY int // source offset of display pixel (0,0)
	fullRange    bool
}

func (p *plane) lumaRow(y int) []byte {
	off := (p.cropY+y)*p.strideY + p.cropX
	return p.y[off : off+p.w]
}

// fromHi264 normalizes a hi264 frame. hi264 decodes 8-bit 4:2:0 progressive
// only and reports display dimensions in Frame.Width/Height.
func fromHi264(f *hi264frame.Frame) (*plane, error) {
	if f == nil || f.Width <= 0 || f.Height <= 0 {
		return nil, ErrUnsupported
	}
	return &plane{
		y: f.Y, cb: f.Cb, cr: f.Cr,
		strideY: f.StrideY, strideC: f.StrideC,
		w: f.Width, h: f.Height,
		fullRange: f.VideoFullRangeFlag,
	}, nil
}

// fromH265 normalizes a gen2brain/h265 picture: 8-bit 4:2:0 only (10/12-bit
// and 4:2:2/4:4:4/mono go back to the FFmpeg fallback), applying the
// conformance-window crop on read.
func fromH265(p *hevc.Picture) (*plane, error) {
	if p == nil || p.Corrupt {
		return nil, ErrUnsupported
	}
	if p.ChromaFormat != 1 || p.BitDepth != 8 || p.BitDepthC != 8 {
		return nil, fmt.Errorf("%w: h265 chroma=%d depth=%d/%d", ErrUnsupported, p.ChromaFormat, p.BitDepth, p.BitDepthC)
	}
	w, h := p.CropW, p.CropH
	if w <= 0 || h <= 0 {
		w, h = p.Width, p.Height
	}
	return &plane{
		y: p.Y, cb: p.Cb, cr: p.Cr,
		strideY: p.StrideY, strideC: p.StrideC,
		w: w, h: h,
		cropX: p.CropX, cropY: p.CropY,
		fullRange: p.FullRange,
	}, nil
}

// Range expansion LUTs: video limited range → JPEG full range, the same
// conversion swscale applies before `-c:v mjpeg`. Full-range streams use the
// identity LUT.
var (
	expandLumaLUT   [256]uint8
	expandChromaLUT [256]uint8
	identityLUT     [256]uint8
)

func init() {
	for v := 0; v < 256; v++ {
		identityLUT[v] = uint8(v)
		y := (v - 16) * 255 / 219
		if y < 0 {
			y = 0
		} else if y > 255 {
			y = 255
		}
		expandLumaLUT[v] = uint8(y)
		c := 128 + (v-128)*255/224
		if c < 0 {
			c = 0
		} else if c > 255 {
			c = 255
		}
		expandChromaLUT[v] = uint8(c)
	}
}

func lut(fullRange bool) (yLUT, cLUT *[256]uint8) {
	if fullRange {
		return &identityLUT, &identityLUT
	}
	return &expandLumaLUT, &expandChromaLUT
}

// toYCbCr renders the plane as an image.YCbCr with exactly-sized tight
// planes, applying range expansion and the conformance-window crop.
func (p *plane) toYCbCr() *image.YCbCr {
	w, h := p.w, p.h
	cw, ch := (w+1)/2, (h+1)/2
	yLUT, cLUT := lut(p.fullRange)

	img := &image.YCbCr{
		Y:              make([]byte, w*h),
		Cb:             make([]byte, cw*ch),
		Cr:             make([]byte, cw*ch),
		YStride:        w,
		CStride:        cw,
		SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect:           image.Rect(0, 0, w, h),
	}
	for row := 0; row < h; row++ {
		src := p.lumaRow(row)
		dst := img.Y[row*w : row*w+w]
		for x, v := range src {
			dst[x] = yLUT[v]
		}
	}
	for row := 0; row < ch; row++ {
		copyRow(img.Cb[row*cw:row*cw+cw], p.cb, p.strideC, p.cropX/2, p.cropY/2+row, cLUT)
		copyRow(img.Cr[row*cw:row*cw+cw], p.cr, p.strideC, p.cropX/2, p.cropY/2+row, cLUT)
	}
	return img
}

// copyRow copies w LUT-mapped samples from one source row.
func copyRow(dst, src []byte, srcStride, offX, srcRow int, lutTab *[256]uint8) {
	base := srcRow*srcStride + offX
	if base < 0 || base+len(dst) > len(src) {
		for i := range dst {
			dst[i] = 0 // defensive: malformed crop near the plane edge
		}
		return
	}
	for x, v := range src[base : base+len(dst)] {
		dst[x] = lutTab[v]
	}
}

// lumaGrid box-downsamples the plane's luma to gw×gh. Raw samples (no range
// expansion) — matches `ffmpeg -pix_fmt gray` output for calibration parity.
func (p *plane) lumaGrid(gw, gh int) []byte {
	out := make([]byte, gw*gh)
	for gy := 0; gy < gh; gy++ {
		y0 := gy * p.h / gh
		y1 := (gy + 1) * p.h / gh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for gx := 0; gx < gw; gx++ {
			x0 := gx * p.w / gw
			x1 := (gx + 1) * p.w / gw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			sum, n := 0, 0
			for row := y0; row < y1 && row < p.h; row++ {
				src := p.lumaRow(row)
				end := min(x1, p.w)
				for _, v := range src[x0:end] {
					sum += int(v)
					n++
				}
			}
			if n == 0 {
				n = 1
			}
			out[gy*gw+gx] = uint8(sum / n)
		}
	}
	return out
}

// min returns the smaller of a and b.
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// encodeJPEG encodes the rendered image at the package quality setting.
func encodeJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("codec: jpeg encode: %w", err)
	}
	return buf.Bytes(), nil
}
