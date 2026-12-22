package livetranscode

import (
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/stretchr/testify/require"
	"github.com/unitedrhino/video/h264/h264enc"
)

func splitTestAnnexBAUs(t *testing.T, data []byte) [][]byte {
	t.Helper()
	var nals [][]byte
	find := func(from int) (int, int) {
		for ; from+3 <= len(data); from++ {
			if data[from] == 0 && data[from+1] == 0 {
				if data[from+2] == 1 {
					return from, 3
				}
				if from+4 <= len(data) && data[from+2] == 0 && data[from+3] == 1 {
					return from, 4
				}
			}
		}
		return -1, 0
	}
	pos, sc := find(0)
	for pos >= 0 {
		start := pos + sc
		next, nsc := find(start)
		end := len(data)
		if next >= 0 {
			end = next
		}
		if end > start {
			nals = append(nals, data[start:end])
		}
		if next < 0 {
			break
		}
		pos, sc = next, nsc
	}
	return nals
}

// TestH264Enc_SizesCropAndSPS pins the M0 encoder spike: 1920x1080 and
// 1080x1920 are not multiples of 16 and rely on ConstInputFlag=1 + SPS frame
// cropping; 1280x720 needs no crop. SPS is parsed with mediacommon to prove
// the visible dimensions are exactly the requested ones.
func TestH264Enc_SizesCropAndSPS(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes full-resolution frames")
	}
	cases := []struct {
		w, h     int
		wantCrop bool
	}{
		{1920, 1080, true},
		{1080, 1920, true},
		{1280, 720, false},
	}
	for _, tc := range cases {
		t.Run(t.Name()+"_"+itoa(tc.w)+"x"+itoa(tc.h), func(t *testing.T) {
			enc, err := h264enc.NewEncoder(h264enc.CreateParam{
				Width: tc.w, Height: tc.h, GOP: 60, ConstInputFlag: 1, CABAC: true,
				VBVSizeBytes: 1000 * 1000, FineRateControlFlag: 1,
			})
			require.NoError(t, err)
			y := make([]byte, tc.w*tc.h)
			u := make([]byte, tc.w/2*tc.h/2)
			v := make([]byte, tc.w/2*tc.h/2)
			for i := range y {
				y[i] = byte((i*7 + i/tc.w*3) & 0xff)
			}
			for i := range u {
				u[i] = 128
				v[i] = 96
			}
			raw, err := enc.EncodeFrame(h264enc.RunParam{
				EncodeSpeed: 8, QPMin: 18, QPMax: 45, DesiredFrameBytes: 4000 * 1000 / 8 / 30,
				Deblock: true,
			}, h264enc.IoYuv{Yuv: [3][]byte{y, u, v}, Stride: [3]int{tc.w, tc.w / 2, tc.w / 2}})
			require.NoError(t, err)
			au := append([]byte(nil), raw...)
			require.NotEmpty(t, au)
			nals := splitTestAnnexBAUs(t, au)
			var sps, pps []byte
			hasIDR := false
			for _, n := range nals {
				switch n[0] & 0x1f {
				case 7:
					sps = n
				case 8:
					pps = n
				case 5:
					hasIDR = true
				}
			}
			require.NotNil(t, sps, "encoder output must contain SPS")
			require.NotNil(t, pps, "encoder output must contain PPS")
			require.True(t, hasIDR, "first frame must be an IDR")
			var parsed h264.SPS
			require.NoError(t, parsed.Unmarshal(sps))
			require.Equal(t, tc.w, parsed.Width())
			require.Equal(t, tc.h, parsed.Height())
			if tc.wantCrop {
				require.NotNil(t, parsed.FrameCropping, "non-16-multiple dimensions must use SPS cropping")
			} else {
				require.Nil(t, parsed.FrameCropping)
			}
			// h264enc's result aliases its internal output buffer; copying
			// immediately (as the pipeline does) keeps the first AU intact.
			require.NotEmpty(t, au)
			require.Equal(t, nals[0], splitTestAnnexBAUs(t, au)[0])
		})
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
