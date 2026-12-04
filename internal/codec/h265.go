package codec

import (
	"fmt"

	"github.com/gen2brain/h265/hevc"
)

// decodeH265IRAP decodes the access unit via gen2brain/h265 and returns the
// completed picture. Each NAL feeds the decoder; VPS/SPS/PPS set up state
// and slice NALs complete pictures. The last non-corrupt picture is the
// IRAP frame this AU carries.
func decodeH265IRAP(au [][]byte) (*hevc.Picture, error) {
	d := &hevc.Decoder{}
	var pics []*hevc.Picture
	for _, nalu := range au {
		if len(nalu) == 0 {
			continue
		}
		nu, ok := hevc.ParseNAL(nalu)
		if !ok {
			return nil, fmt.Errorf("%w: h265 malformed NAL", ErrUnsupported)
		}
		ps, err := d.DecodeNAL(nu)
		if err != nil {
			return nil, fmt.Errorf("codec: h265 decode: %w", err)
		}
		pics = append(pics, ps...)
	}
	if len(pics) == 0 {
		// A single-AU stream completes its picture only at flush time.
		pics = d.Flush()
	}
	for i := len(pics) - 1; i >= 0; i-- {
		if pics[i] != nil && !pics[i].Corrupt {
			return pics[i], nil
		}
	}
	return nil, fmt.Errorf("%w: h265 AU produced no decodable picture", ErrUnsupported)
}

func decodeH265JPEG(au [][]byte) ([]byte, error) {
	pic, err := decodeH265IRAP(au)
	if err != nil {
		return nil, err
	}
	p, err := fromH265(pic)
	if err != nil {
		return nil, err
	}
	return encodeJPEG(p.toYCbCr())
}

func decodeH265LumaGrid(au [][]byte, gridW, gridH int) ([]byte, error) {
	pic, err := decodeH265IRAP(au)
	if err != nil {
		return nil, err
	}
	p, err := fromH265(pic)
	if err != nil {
		return nil, err
	}
	return p.lumaGrid(gridW, gridH), nil
}
