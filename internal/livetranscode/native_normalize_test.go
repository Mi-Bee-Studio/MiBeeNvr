package livetranscode

import (
	"testing"

	"github.com/gen2brain/h265/hevc"
	"github.com/stretchr/testify/require"
)

func TestNormalizePicture_8bit420FastPathCropAndStride(t *testing.T) {
	p := &hevc.Picture{
		Width: 12, Height: 8,
		CropX: 2, CropY: 2, CropW: 8, CropH: 4,
		ChromaFormat: 1,
		BitDepth:     8, BitDepthC: 8,
		StrideY: 12, StrideC: 6,
		WidthC: 6, HeightC: 4,
		Y:  make([]byte, 12*8),
		Cb: make([]byte, 6*4),
		Cr: make([]byte, 6*4),
	}
	for y := range 8 {
		for x := range 12 {
			p.Y[y*12+x] = byte(10*y + x)
		}
	}
	for y := range 4 {
		for x := range 6 {
			p.Cb[y*6+x] = byte(100 + y*10 + x)
			p.Cr[y*6+x] = byte(200 + y*10 + x)
		}
	}
	scratch := &normalizeScratch{}
	v, err := normalizePicture(p, scratch)
	require.NoError(t, err)
	require.Equal(t, 8, v.w)
	require.Equal(t, 4, v.h)
	require.GreaterOrEqual(t, v.strideY, v.w)
	require.GreaterOrEqual(t, v.strideC, v.w/2)
	// Top-left of crop in luma: (CropX=2, CropY=2) -> 10*2+2 = 22.
	require.Equal(t, byte(22), v.y[0])
	require.Equal(t, byte(10*(2+3)+(2+7)), v.y[3*v.strideY+7])
	// Chroma crop origin: CropX/2=1, CropY/2=1 -> 100+10+1 = 111.
	require.Equal(t, byte(111), v.u[0])
	require.Equal(t, byte(211), v.v[0])
}

func TestNormalizePicture_10bit420(t *testing.T) {
	p := &hevc.Picture{
		Width: 4, Height: 2,
		CropW: 4, CropH: 2,
		ChromaFormat: 1,
		BitDepth:     10, BitDepthC: 10,
		StrideY: 4, StrideC: 2,
		WidthC: 2, HeightC: 1,
		Y16:  make([]uint16, 4*2),
		Cb16: make([]uint16, 2),
		Cr16: make([]uint16, 2),
	}
	for i := range p.Y16 {
		p.Y16[i] = uint16((i * 61) << 2) // 10-bit values, multiple of 4
	}
	p.Cb16[0], p.Cb16[1] = 128<<2, 255<<2
	p.Cr16[0], p.Cr16[1] = 0, 64<<2
	scratch := &normalizeScratch{}
	v, err := normalizePicture(p, scratch)
	require.NoError(t, err)
	require.Equal(t, 4, v.w)
	require.Equal(t, 2, v.h)
	for i := range 8 {
		require.Equal(t, byte(i*61), v.y[i], "luma %d", i)
	}
	require.Equal(t, []byte{128, 255}, v.u[:2])
	require.Equal(t, []byte{0, 64}, v.v[:2])
}

func TestNormalizePicture_422VerticalAverage(t *testing.T) {
	p := &hevc.Picture{
		Width: 4, Height: 4,
		CropW: 4, CropH: 4,
		ChromaFormat: 2,
		BitDepth:     8, BitDepthC: 8,
		StrideY: 4, StrideC: 2,
		WidthC: 2, HeightC: 4,
		Y:  make([]byte, 4*4),
		Cb: make([]byte, 2*4),
		Cr: make([]byte, 2*4),
	}
	for i := range p.Y {
		p.Y[i] = byte(i)
	}
	// Cb rows: row0=10, row1=20 -> avg 15; row2=30, row3=41 -> (30+41+1)>>1 = 36
	p.Cb = []byte{10, 12, 20, 22, 30, 32, 41, 43}
	p.Cr = []byte{100, 102, 110, 112, 120, 122, 131, 133}
	scratch := &normalizeScratch{}
	v, err := normalizePicture(p, scratch)
	require.NoError(t, err)
	require.Equal(t, []byte{15, 17, 36, 38}, v.u[:4])
	require.Equal(t, []byte{105, 107, 126, 128}, v.v[:4])
}

func TestNormalizePicture_444TwoByTwoAverageAndMono(t *testing.T) {
	p := &hevc.Picture{
		Width: 4, Height: 4,
		CropW: 4, CropH: 4,
		ChromaFormat: 3,
		BitDepth:     8, BitDepthC: 8,
		StrideY: 4, StrideC: 4,
		WidthC: 4, HeightC: 4,
		Y:  make([]byte, 16),
		Cb: make([]byte, 16),
		Cr: make([]byte, 16),
	}
	for i := range p.Y {
		p.Y[i] = byte(i)
	}
	// 2x2 block (0,0)=0..3, (0,1)=4..7 -> sum 0+1+4+5=10 -> (10+2)>>2=3
	p.Cb[0], p.Cb[1], p.Cb[4], p.Cb[5] = 0, 1, 4, 5
	p.Cb[2], p.Cb[3], p.Cb[6], p.Cb[7] = 2, 3, 6, 7
	p.Cr[0], p.Cr[1], p.Cr[4], p.Cr[5] = 10, 20, 30, 40 // sum 100 -> 25
	scratch := &normalizeScratch{}
	v, err := normalizePicture(p, scratch)
	require.NoError(t, err)
	require.Equal(t, byte(3), v.u[0])
	require.Equal(t, byte(25), v.v[0])
	require.Equal(t, byte(5), v.u[1]) // block x=2..3, y=0..1: 2+3+6+7=18 -> (18+2)>>2 = 5

	mono := &hevc.Picture{
		Width: 4, Height: 2, CropW: 4, CropH: 2,
		ChromaFormat: 0, BitDepth: 8, BitDepthC: 8,
		StrideY: 4, StrideC: 0,
		Y: make([]byte, 8),
	}
	for i := range mono.Y {
		mono.Y[i] = 7
	}
	v, err = normalizePicture(mono, scratch)
	require.NoError(t, err)
	require.Equal(t, []byte{7, 7, 7, 7, 7, 7, 7, 7}, v.y[:8])
	require.Equal(t, []byte{128, 128}, v.v[:2], "monochrome chroma must be neutral 128")
	require.Equal(t, []byte{128, 128}, v.u[:2], "monochrome chroma must be neutral 128")
}

func TestNormalizePicture_Errors(t *testing.T) {
	p := &hevc.Picture{Width: 5, Height: 2, CropW: 5, CropH: 2, ChromaFormat: 1, BitDepth: 8, BitDepthC: 8, StrideY: 5, StrideC: 3, Y: make([]byte, 10), Cb: make([]byte, 6), Cr: make([]byte, 6)}
	_, err := normalizePicture(p, &normalizeScratch{})
	require.Error(t, err)

	negCrop := &hevc.Picture{
		Width: 8, Height: 4,
		CropX: -2, CropY: 1, CropW: 4, CropH: 2,
		ChromaFormat: 1, BitDepth: 8, BitDepthC: 8,
		StrideY: 8, StrideC: 4,
		Y: make([]byte, 32), Cb: make([]byte, 16), Cr: make([]byte, 16),
	}
	_, err = normalizePicture(negCrop, &normalizeScratch{})
	require.ErrorIs(t, err, ErrUnsupportedBitstream)

	strideOverrun := &hevc.Picture{
		Width: 8, Height: 4,
		CropX: 6, CropY: 0, CropW: 4, CropH: 2,
		ChromaFormat: 1, BitDepth: 8, BitDepthC: 8,
		StrideY: 8, StrideC: 4,
		Y: make([]byte, 64), Cb: make([]byte, 32), Cr: make([]byte, 32),
	}
	_, err = normalizePicture(strideOverrun, &normalizeScratch{})
	require.ErrorIs(t, err, ErrUnsupportedBitstream)
}
