package livetranscode

// axisMap is a center-aligned source->destination sampling schedule in 16.16
// fixed point, precomputed once per plane geometry.
type axisMap struct {
	idx0 []int32
	idx1 []int32
	frac []uint32 // 0..65535
}

func makeAxisMap(srcN, dstN int) axisMap {
	if srcN < 1 {
		srcN = 1
	}
	if dstN < 1 {
		dstN = 1
	}
	m := axisMap{
		idx0: make([]int32, dstN),
		idx1: make([]int32, dstN),
		frac: make([]uint32, dstN),
	}
	maxFixed := int64(srcN-1) << 16
	for i := 0; i < dstN; i++ {
		// srcPos = (i+0.5)*srcN/dstN - 0.5, in 16.16 fixed point.
		f := ((int64(2*i+1)*int64(srcN))<<15)/int64(dstN) - 32768
		if f < 0 {
			f = 0
		}
		if f > maxFixed {
			f = maxFixed
		}
		a := int32(f >> 16)
		b := a + 1
		if int(b) >= srcN {
			b = int32(srcN - 1)
		}
		m.idx0[i] = a
		m.idx1[i] = b
		m.frac[i] = uint32(f & 0xffff)
	}
	return m
}

// planeScaler scales one plane with separable bilinear interpolation. Rows are
// horizontally scaled once and cached across destination rows.
type planeScaler struct {
	srcW, srcH int
	dstW, dstH int
	x, y       axisMap
	rows       [2][]byte
	rowKeys    [2]int
	next       int
}

func newPlaneScaler(srcW, srcH, dstW, dstH int) *planeScaler {
	return &planeScaler{
		srcW: srcW, srcH: srcH, dstW: dstW, dstH: dstH,
		x:       makeAxisMap(srcW, dstW),
		y:       makeAxisMap(srcH, dstH),
		rows:    [2][]byte{make([]byte, dstW), make([]byte, dstW)},
		rowKeys: [2]int{-1, -1},
	}
}

func (ps *planeScaler) sameWidth() bool { return ps.srcW == ps.dstW }

func (ps *planeScaler) getRow(src []byte, srcStride, y int) []byte {
	row := src[y*srcStride : y*srcStride+ps.srcW]
	if ps.sameWidth() {
		return row
	}
	for k := 0; k < 2; k++ {
		if ps.rowKeys[k] == y {
			return ps.rows[k]
		}
	}
	dst := ps.rows[ps.next]
	ps.rowKeys[ps.next] = y
	ps.next ^= 1
	for i := 0; i < ps.dstW; i++ {
		x0, x1, fx := ps.x.idx0[i], ps.x.idx1[i], ps.x.frac[i]
		a, b := uint32(row[x0]), uint32(row[x1])
		dst[i] = uint8((a*(65536-fx) + b*fx + 32768) >> 16)
	}
	return dst
}

func (ps *planeScaler) scale(dst, src []byte, srcStride int) {
	// Reset row-cache keys per frame: slice contents are per-call state only,
	// but keys could match stale rows from the previous frame otherwise.
	ps.rowKeys[0], ps.rowKeys[1] = -1, -1
	ps.next = 0
	for j := 0; j < ps.dstH; j++ {
		y0, y1 := int(ps.y.idx0[j]), int(ps.y.idx1[j])
		fy := ps.y.frac[j]
		r0 := ps.getRow(src, srcStride, y0)
		out := dst[j*ps.dstW : (j+1)*ps.dstW]
		if y0 == y1 || fy == 0 {
			copy(out, r0[:ps.dstW])
			continue
		}
		r1 := ps.getRow(src, srcStride, y1)
		for i := 0; i < ps.dstW; i++ {
			a, b := uint32(r0[i]), uint32(r1[i])
			out[i] = uint8((a*(65536-fy) + b*fy + 32768) >> 16)
		}
	}
}

// yuv420Scaler is a reusable YUV 4:2:0 8-bit scaler. It stretches to the
// target dimensions (matching FFmpeg -s WxH semantics: no aspect-ratio
// preservation and no letterboxing).
type yuv420Scaler struct {
	dstW, dstH int
	y, u, v    []byte
	yPS, cPS   *planeScaler
	srcW, srcH int
}

func newYUV420Scaler(dstW, dstH int) *yuv420Scaler {
	return &yuv420Scaler{dstW: dstW, dstH: dstH}
}

func (s *yuv420Scaler) ensure(srcW, srcH int) {
	if s.srcW == srcW && s.srcH == srcH && s.yPS != nil {
		return
	}
	s.srcW, s.srcH = srcW, srcH
	s.y = make([]byte, s.dstW*s.dstH)
	s.u = make([]byte, (s.dstW/2)*(s.dstH/2))
	s.v = make([]byte, (s.dstW/2)*(s.dstH/2))
	s.yPS = newPlaneScaler(srcW, srcH, s.dstW, s.dstH)
	s.cPS = newPlaneScaler(srcW/2, srcH/2, s.dstW/2, s.dstH/2)
}

func (s *yuv420Scaler) scale(src yuvFrameView) yuvFrameView {
	if src.w == s.dstW && src.h == s.dstH {
		return src
	}
	s.ensure(src.w, src.h)
	yView, uView, vView := src.y, src.u, src.v
	s.yPS.scale(s.y, yView, src.strideY)
	// Chroma scaler has the same source/dest geometry relationship (half of
	// luma), so one planeScaler is reusable for both U and V in sequence.
	s.cPS.scale(s.u, uView, src.strideC)
	s.cPS.scale(s.v, vView, src.strideC)
	return yuvFrameView{
		y: s.y, u: s.u, v: s.v,
		strideY: s.dstW, strideC: s.dstW / 2,
		w: s.dstW, h: s.dstH,
	}
}
