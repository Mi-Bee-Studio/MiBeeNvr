package codec

import (
	"fmt"

	hidec "github.com/Eyevinn/hi264/pkg/decoder"
	hi264frame "github.com/Eyevinn/hi264/pkg/frame"
)

// decodeH264IDR decodes the access unit's IDR frame via hi264. The decoder
// reconstructs a picture once its slices cover all macroblocks; P_Skip
// frames decode too, full P/B frames return an error (fallback territory).
func decodeH264IDR(au [][]byte) (*hi264frame.Frame, error) {
	d := hidec.New()
	f, err := d.DecodeNALUs(au)
	if err != nil {
		return nil, fmt.Errorf("codec: h264 decode: %w", err)
	}
	return f, nil
}

func decodeH264JPEG(au [][]byte) ([]byte, error) {
	f, err := decodeH264IDR(au)
	if err != nil {
		return nil, err
	}
	p, err := fromHi264(f)
	if err != nil {
		return nil, err
	}
	return encodeJPEG(p.toYCbCr())
}

func decodeH264LumaGrid(au [][]byte, gridW, gridH int) ([]byte, error) {
	f, err := decodeH264IDR(au)
	if err != nil {
		return nil, err
	}
	p, err := fromHi264(f)
	if err != nil {
		return nil, err
	}
	return p.lumaGrid(gridW, gridH), nil
}
