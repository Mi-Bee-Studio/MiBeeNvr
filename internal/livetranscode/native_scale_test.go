package livetranscode

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestYUV420Scaler_IdentityPassesThrough(t *testing.T) {
	src := yuvFrameView{
		y:       []byte{1, 2, 3, 4, 5, 6, 7, 8},
		u:       []byte{10, 20},
		v:       []byte{30, 40},
		strideY: 4, strideC: 2, w: 4, h: 2,
	}
	s := newYUV420Scaler(4, 2)
	out := s.scale(src)
	require.Equal(t, 4, out.w)
	require.Equal(t, 2, out.h)
	require.Equal(t, src.y, out.y)
	require.Equal(t, src.u, out.u)
	require.Equal(t, src.v, out.v)
	require.Equal(t, src.strideY, out.strideY)
}

func TestYUV420Scaler_ConstantPlanePreserved(t *testing.T) {
	srcW, srcH := 8, 6
	src := yuvFrameView{
		y:       make([]byte, srcW*srcH),
		u:       make([]byte, srcW/2*srcH/2),
		v:       make([]byte, srcW/2*srcH/2),
		strideY: srcW, strideC: srcW / 2, w: srcW, h: srcH,
	}
	for i := range src.y {
		src.y[i] = 73
	}
	for i := range src.u {
		src.u[i] = 111
		src.v[i] = 190
	}
	for _, dims := range [][2]int{{4, 3}, {12, 9}, {8, 6}, {3, 2}, {16, 12}} {
		s := newYUV420Scaler(dims[0], dims[1])
		out := s.scale(src)
		require.Equal(t, dims[0], out.w)
		require.Equal(t, dims[1], out.h)
		require.Len(t, out.y, dims[0]*dims[1])
		require.Len(t, out.u, dims[0]/2*(dims[1]/2))
		for _, b := range out.y {
			require.Equal(t, byte(73), b)
		}
		for _, b := range out.u {
			require.Equal(t, byte(111), b)
		}
		for _, b := range out.v {
			require.Equal(t, byte(190), b)
		}
	}
}

func TestYUV420Scaler_BilinearRamp(t *testing.T) {
	// 4x4 ramp -> 2x2. Center-aligned bilinear samples the average of the
	// two middle source columns/rows. Values must stay within +-1 of the ideal
	// linear result (integer rounding).
	src := yuvFrameView{
		y: make([]byte, 16), u: []byte{50, 50, 50, 50}, v: []byte{90, 90, 90, 90},
		strideY: 4, strideC: 2, w: 4, h: 4,
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			src.y[y*4+x] = byte(10*y + x*20) // rows 0,10,20,30; cols 0,20,40,60
		}
	}
	s := newYUV420Scaler(2, 2)
	out := s.scale(src)
	require.Equal(t, 2, out.w)
	require.Equal(t, 2, out.h)
	// Center-aligned 4->2: dst pixel samples src x/y = 0.5 and 2.5.
	// (0,0): rows 0&1 cols 0&1 -> (0+20+10+30)/4 = 15
	require.InDelta(t, 15, int(out.y[0]), 2)
	// (1,0): rows 0&1 cols 2&3 -> (40+60+50+70)/4 = 55
	require.InDelta(t, 55, int(out.y[1]), 2)
	// (0,1): rows 2&3 cols 0&1 -> (20+40+30+50)/4 = 35
	require.InDelta(t, 35, int(out.y[2]), 2)
	// (1,1): rows 2&3 cols 2&3 -> (60+80+70+90)/4 = 75
	require.InDelta(t, 75, int(out.y[3]), 2)
}

func TestYUV420Scaler_ChromaSubsampledDims(t *testing.T) {
	src := yuvFrameView{
		y: make([]byte, 6*4), u: []byte{1, 2, 3, 4, 5, 6}, v: []byte{7, 8, 9, 10, 11, 12},
		strideY: 6, strideC: 3, w: 6, h: 4,
	}
	s := newYUV420Scaler(10, 8)
	out := s.scale(src)
	require.Equal(t, 10, out.w)
	require.Equal(t, 8, out.h)
	require.Len(t, out.u, (10/2)*(8/2))
	require.Len(t, out.v, (10/2)*(8/2))
	for _, b := range out.u {
		require.GreaterOrEqual(t, b, byte(1))
		require.LessOrEqual(t, b, byte(6))
	}
}
