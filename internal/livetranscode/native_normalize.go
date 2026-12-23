package livetranscode

import (
	"fmt"

	"github.com/gen2brain/h265/hevc"
)

// yuvFrameView is an 8-bit 4:2:0 frame plane view. y/u/v point at the first
// visible sample; strideY/strideC may be larger than w / w/2.
type yuvFrameView struct {
	y, u, v          []byte
	strideY, strideC int
	w, h             int
}

// normalizeScratch holds reusable tight output planes for the conversion path
// (10-bit, 4:2:2, 4:4:4, monochrome). The fast 8-bit 4:2:0 path aliases the
// decoder picture directly.
type normalizeScratch struct {
	y, u, v    []byte
	capW, capH int
}

// normalizePicture converts a decoded HEVC picture into an 8-bit 4:2:0 view,
// applying the conformance window, stride, bit depth and chroma layout.
// The returned view is valid until the next call using the same scratch or
// until the source picture is released.
func normalizePicture(p *hevc.Picture, scratch *normalizeScratch) (yuvFrameView, error) {
	if p == nil {
		return yuvFrameView{}, fmt.Errorf("%w: nil picture", ErrUnsupportedBitstream)
	}
	w, h := p.CropW, p.CropH
	if w <= 0 || h <= 0 {
		w, h = p.Width, p.Height
	}
	if w <= 0 || h <= 0 || w%2 != 0 || h%2 != 0 {
		return yuvFrameView{}, fmt.Errorf("%w: unsupported dimensions %dx%d", ErrUnsupportedBitstream, w, h)
	}
	if p.CropX < 0 || p.CropY < 0 {
		return yuvFrameView{}, fmt.Errorf("%w: negative crop origin (%d,%d)", ErrUnsupportedBitstream, p.CropX, p.CropY)
	}
	if p.ChromaFormat < 0 || p.ChromaFormat > 3 {
		return yuvFrameView{}, fmt.Errorf("%w: unknown chroma format %d", ErrUnsupportedBitstream, p.ChromaFormat)
	}
	if p.BitDepth < 8 || p.BitDepth > 16 || p.BitDepthC < 8 || p.BitDepthC > 16 {
		return yuvFrameView{}, fmt.Errorf("%w: unsupported bit depth %d/%d", ErrUnsupportedBitstream, p.BitDepth, p.BitDepthC)
	}

	// Fast path: 8-bit 4:2:0 — alias the decoded planes with crop/stride.
	if p.Y16 == nil && p.Cb16 == nil && p.Cr16 == nil &&
		p.ChromaFormat == 1 && p.BitDepth == 8 && p.BitDepthC == 8 &&
		p.StrideY > 0 && p.StrideC > 0 &&
		p.CropX%2 == 0 && p.CropY%2 == 0 {
		cw, ch := w/2, h/2
		yOff := p.CropY*p.StrideY + p.CropX
		cOff := (p.CropY/2)*p.StrideC + p.CropX/2
		if p.CropX+w <= p.StrideY && p.CropX/2+cw <= p.StrideC &&
			planeFits(p.Y, yOff, p.StrideY, w, h) &&
			planeFits(p.Cb, cOff, p.StrideC, cw, ch) &&
			planeFits(p.Cr, cOff, p.StrideC, cw, ch) {
			return yuvFrameView{
				y:       p.Y[yOff:],
				u:       p.Cb[cOff:],
				v:       p.Cr[cOff:],
				strideY: p.StrideY,
				strideC: p.StrideC,
				w:       w,
				h:       h,
			}, nil
		}
	}

	// Conversion path.
	cw, ch := w/2, h/2
	if scratch == nil {
		scratch = &normalizeScratch{}
	}
	if scratch.capW != w || scratch.capH != h || len(scratch.y) != w*h ||
		len(scratch.u) != cw*ch || len(scratch.v) != cw*ch {
		scratch.y = make([]byte, w*h)
		scratch.u = make([]byte, cw*ch)
		scratch.v = make([]byte, cw*ch)
		scratch.capW, scratch.capH = w, h
	}

	// Validate source plane bounds for the conversion path.
	subW, subH := chromaSub(p.ChromaFormat)
	maxLx, maxLy := p.CropX+w-1, p.CropY+h-1
	if maxLx < 0 || maxLy < 0 || !planeFitsAny(p, 0, p.CropX, p.CropY, p.StrideY, w, h) {
		return yuvFrameView{}, fmt.Errorf("%w: luma plane out of bounds", ErrUnsupportedBitstream)
	}
	_ = maxLx
	_ = maxLy
	if p.ChromaFormat != 0 {
		maxCx, maxCy := chromaMaxCoords(p, subW, subH, w, h)
		if !planeFitsAny(p, 1, 0, 0, p.StrideC, maxCx+1, maxCy+1) ||
			!planeFitsAny(p, 2, 0, 0, p.StrideC, maxCx+1, maxCy+1) {
			return yuvFrameView{}, fmt.Errorf("%w: chroma plane out of bounds", ErrUnsupportedBitstream)
		}
	}

	lumaShift := uint(p.BitDepth - 8)
	for j := range h {
		sy := p.CropY + j
		dstRow := j * w
		for i := range w {
			sx := p.CropX + i
			if p.Y16 != nil {
				scratch.y[dstRow+i] = uint8(p.Y16[sy*p.StrideY+sx] >> lumaShift)
			} else {
				scratch.y[dstRow+i] = p.Y[sy*p.StrideY+sx]
			}
		}
	}

	if p.ChromaFormat == 0 {
		for i := range scratch.u {
			scratch.u[i] = 128
			scratch.v[i] = 128
		}
	} else {
		chromaShift := uint(p.BitDepthC - 8)
		sample := func(plane8 []uint8, plane16 []uint16, x, y int) uint8 {
			if plane16 != nil {
				return uint8(plane16[y*p.StrideC+x] >> chromaShift)
			}
			return plane8[y*p.StrideC+x]
		}
		for j := range ch {
			dstRow := j * cw
			for i := range cw {
				switch p.ChromaFormat {
				case 1: // 4:2:0
					sx := p.CropX/2 + i
					sy := p.CropY/2 + j
					scratch.u[dstRow+i] = sample(p.Cb, p.Cb16, sx, sy)
					scratch.v[dstRow+i] = sample(p.Cr, p.Cr16, sx, sy)
				case 2: // 4:2:2 — vertical 2:1 average
					sx := p.CropX/2 + i
					sy := p.CropY + 2*j
					ua := uint32(sample(p.Cb, p.Cb16, sx, sy))
					ub := uint32(sample(p.Cb, p.Cb16, sx, sy+1))
					va := uint32(sample(p.Cr, p.Cr16, sx, sy))
					vb := uint32(sample(p.Cr, p.Cr16, sx, sy+1))
					scratch.u[dstRow+i] = uint8((ua + ub + 1) >> 1)
					scratch.v[dstRow+i] = uint8((va + vb + 1) >> 1)
				case 3: // 4:4:4 — 2x2 average
					sx, sy := p.CropX+2*i, p.CropY+2*j
					var usum, vsum uint32
					for dy := range 2 {
						for dx := range 2 {
							usum += uint32(sample(p.Cb, p.Cb16, sx+dx, sy+dy))
							vsum += uint32(sample(p.Cr, p.Cr16, sx+dx, sy+dy))
						}
					}
					scratch.u[dstRow+i] = uint8((usum + 2) >> 2)
					scratch.v[dstRow+i] = uint8((vsum + 2) >> 2)
				}
			}
		}
	}

	return yuvFrameView{
		y:       scratch.y,
		u:       scratch.u,
		v:       scratch.v,
		strideY: w,
		strideC: cw,
		w:       w,
		h:       h,
	}, nil
}

func chromaSub(format int) (int, int) {
	switch format {
	case 1:
		return 2, 2
	case 2:
		return 2, 1
	default:
		return 1, 1
	}
}

func chromaMaxCoords(p *hevc.Picture, subW, subH, w, h int) (int, int) {
	switch p.ChromaFormat {
	case 1:
		return p.CropX/2 + w/2 - 1, p.CropY/2 + h/2 - 1
	case 2:
		return p.CropX/2 + w/2 - 1, p.CropY + h - 1
	default:
		return p.CropX + w - 1, p.CropY + h - 1
	}
}

// planeFits reports whether rows h of width w beginning at byte offset off with
// the given stride stay within s.
func planeFits(s []byte, off, stride, w, h int) bool {
	if off < 0 || stride < w || w <= 0 || h <= 0 {
		return false
	}
	last := off + (h-1)*stride + w
	return last <= len(s)
}

// planeFitsAny checks the 8-bit or 16-bit plane encoding of component c (0 Y,
// 1 Cb, 2 Cr) against bounds.
func planeFitsAny(p *hevc.Picture, c, xOff, yOff, stride, w, h int) bool {
	var p8 []uint8
	var p16 []uint16
	switch c {
	case 0:
		p8, p16 = p.Y, p.Y16
	case 1:
		p8, p16 = p.Cb, p.Cb16
	default:
		p8, p16 = p.Cr, p.Cr16
	}
	if stride <= 0 || xOff < 0 || yOff < 0 || xOff+w > stride {
		return false
	}
	if p16 != nil {
		off := yOff*stride + xOff
		return planeFits16(p16, off, stride, w, h)
	}
	if p8 != nil {
		off := yOff*stride + xOff
		return planeFits(p8, off, stride, w, h)
	}
	return false
}

func planeFits16(s []uint16, off, stride, w, h int) bool {
	if off < 0 || stride < w || w <= 0 || h <= 0 {
		return false
	}
	return off+(h-1)*stride+w <= len(s)
}
