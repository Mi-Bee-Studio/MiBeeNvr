package livetranscode

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/h265/hevc"
	"github.com/stretchr/testify/require"
	"github.com/unitedrhino/video/h264/h264enc"
)

func requireFFmpeg(t *testing.T) (ffmpeg, ffprobe string) {
	t.Helper()
	var err error
	ffmpeg, err = exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found; skipping native integration test")
	}
	ffprobe, err = exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found; skipping native integration test")
	}
	return ffmpeg, ffprobe
}

func runCmd(t *testing.T, name string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return out, err
}

// genHEVCClip encodes a short synthetic clip to HEVC, returning the Annex-B
// bitstream plus each access unit's presentation timestamp in 90 kHz ticks
// (in decode/packet order, as delivered by an RTP stream).
func genHEVCClip(t *testing.T, ffmpeg, ffprobe, dir string, w, h int, pixFmt string, bframes int) ([]byte, []int64) {
	t.Helper()
	return genHEVCClipFor(t, ffmpeg, ffprobe, dir, w, h, "1", pixFmt, bframes)
}

func genHEVCClipFor(t *testing.T, ffmpeg, ffprobe, dir string, w, h int, duration, pixFmt string, bframes int) ([]byte, []int64) {
	t.Helper()
	mp4 := filepath.Join(dir, "src.mp4")
	raw := filepath.Join(dir, "src.h265")
	params := "log-level=error:keyint=30:min-keyint=30:scenecut=0:bframes=" + strconv.Itoa(bframes)
	out, err := runCmd(t, ffmpeg, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size="+strconv.Itoa(w)+"x"+strconv.Itoa(h)+":rate=30:duration="+duration,
		"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", params,
		"-pix_fmt", pixFmt, mp4)
	if err != nil {
		t.Skipf("ffmpeg libx265 cannot encode %s (%v): %s", pixFmt, err, out)
	}
	out, err = runCmd(t, ffmpeg, "-y", "-v", "error", "-i", mp4,
		"-c:v", "copy", "-bsf:v", "hevc_mp4toannexb", "-f", "hevc", raw)
	require.NoError(t, err, "extract annexb: %s", out)
	annexB, err := os.ReadFile(raw)
	require.NoError(t, err)

	// Packet PTS in decode order from the MP4 container.
	out, err = runCmd(t, ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=pts_time", "-of", "default=nokey=1:noprint_wrappers=1", mp4)
	require.NoError(t, err, "ffprobe packets: %s", out)
	var pts []int64
	for _, line := range strings.Fields(string(out)) {
		sec, perr := strconv.ParseFloat(line, 64)
		if perr != nil {
			continue
		}
		pts = append(pts, int64(sec*90000+0.5))
	}
	return annexB, pts
}

// groupRawHEVCAUs groups raw HEVC NAL units into access units by picture
// boundary, preserving original (escaped) NAL bytes.
func groupRawHEVCAUs(t testing.TB, annexB []byte) [][][]byte {
	t.Helper()
	nals := hevc.SplitAnnexB(annexB)
	require.NotEmpty(t, nals, "HEVC bitstream has no NAL units")
	var aus [][][]byte
	var cur [][]byte
	hasVCL := false
	flush := func() {
		if len(cur) > 0 {
			aus = append(aus, cur)
			cur = nil
			hasVCL = false
		}
	}
	add := func(n hevc.NALUnit) {
		cur = append(cur, append([]byte(nil), n.Raw...))
	}
	for _, n := range nals {
		typ := n.Type
		if typ == hevc.NALAUD {
			flush()
			add(n)
			continue
		}
		if typ == hevc.NALVPS || typ == hevc.NALSPS || typ == hevc.NALPPS {
			if hasVCL {
				flush()
			}
			add(n)
			continue
		}
		if typ.IsVCL() {
			firstSlice := len(n.RBSP) > 0 && n.RBSP[0]&0x80 != 0
			if hasVCL && firstSlice {
				flush()
			}
			add(n)
			hasVCL = true
			continue
		}
		// SEI/filler/other: attach to current AU (typically prefix SEI).
		add(n)
	}
	flush()
	return aus
}

func TestNativeIntegration_FFmpegInterop(t *testing.T) {
	ffmpeg, ffprobe := requireFFmpeg(t)

	cases := []struct {
		name       string
		srcW, srcH int
		dstW, dstH int
		pixFmt     string
		bitrate    int
		bframes    int
		heavy      bool
	}{
		{name: "420-320x240-to-160x120", srcW: 320, srcH: 240, dstW: 160, dstH: 120, pixFmt: "yuv420p", bitrate: 800, bframes: 2},
		{name: "420-1080p-native-size", srcW: 1920, srcH: 1080, dstW: 1920, dstH: 1080, pixFmt: "yuv420p", bitrate: 4000, bframes: 2, heavy: true},
		{name: "10bit420-320x240", srcW: 320, srcH: 240, dstW: 160, dstH: 120, pixFmt: "yuv420p10le", bitrate: 800, bframes: 0},
		{name: "422-10bit-320x240", srcW: 320, srcH: 240, dstW: 160, dstH: 120, pixFmt: "yuv422p10le", bitrate: 800, bframes: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.heavy && os.Getenv("LIVETRANSCODE_HEAVY") == "" {
				t.Skip("set LIVETRANSCODE_HEAVY=1 for the 1080p round-trip")
			}
			dir := t.TempDir()
			annexB, pts := genHEVCClip(t, ffmpeg, ffprobe, dir, tc.srcW, tc.srcH, tc.pixFmt, tc.bframes)
			rawAUs := groupRawHEVCAUs(t, annexB)
			require.NotEmpty(t, rawAUs)
			require.GreaterOrEqual(t, len(pts), len(rawAUs), "packet PTS count %d < AUs %d", len(pts), len(rawAUs))

			preset := ResolvedPreset{
				Name: "generic", GopSeconds: 1, VideoBitrateKbps: tc.bitrate, AudioBitrateKbps: 128,
				Resolution: strconv.Itoa(tc.dstW) + "x" + strconv.Itoa(tc.dstH),
				Framerate:  30, Profile: "main", Bframes: 0,
			}
			lt, err := NewNativeTranscoder(TranscoderConfig{InputCodec: CodecH265, Preset: preset})
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			require.NoError(t, lt.Start(ctx))
			getOut, waitCollector := collectTimed(t, lt.Output())

			for i, au := range rawAUs {
				p := pts[i]
				if tc.bframes == 0 {
					p = int64(i) * 3000
				}
				if err := lt.WriteInput(p, au); err != nil {
					t.Fatalf("WriteInput[%d]: %v", i, err)
				}
			}
			flushCtx, flushCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer flushCancel()
			require.NoError(t, lt.Flush(flushCtx))
			require.NoError(t, lt.Stop())
			waitCollector()
			outs := getOut()
			require.GreaterOrEqual(t, len(outs), 5, "expected encoded output frames")
			require.True(t, outs[0].Keyframe, "first native output must be IDR")
			var prev int64 = -1
			for i, tau := range outs {
				require.Greater(t, tau.PTS, prev, "output PTS must be strictly increasing at %d", i)
				prev = tau.PTS
			}

			outPath := filepath.Join(dir, "out.h264")
			var buf bytes.Buffer
			for _, tau := range outs {
				for _, n := range tau.AU {
					buf.Write([]byte{0, 0, 0, 1})
					buf.Write(n)
				}
			}
			require.NoError(t, os.WriteFile(outPath, buf.Bytes(), 0o644))

			// Decode the complete native H.264 output; any stderr at -v error
			// means a decoder complaint (corrupt stream, missing refs, ...).
			decOut, decErr := runCmd(t, ffmpeg, "-v", "error", "-i", outPath, "-f", "null", "-")
			require.NoError(t, decErr, "ffmpeg decode errors: %s", decOut)
			require.Empty(t, strings.TrimSpace(string(decOut)), "ffmpeg decode stderr must be empty")

			probeOut, probeErr := runCmd(t, ffprobe, "-v", "error", "-select_streams", "v:0",
				"-show_entries", "stream=codec_name,width,height", "-of", "csv=p=0", outPath)
			require.NoError(t, probeErr, "ffprobe: %s", probeOut)
			require.Equal(t, "h264,"+strconv.Itoa(tc.dstW)+","+strconv.Itoa(tc.dstH), strings.TrimSpace(string(probeOut)))
		})
	}
}

func TestNativeIntegration_BitrateControl(t *testing.T) {
	ffmpeg, ffprobe := requireFFmpeg(t)
	dir := t.TempDir()
	const durationSec = 6
	const targetKbps = 600
	annexB, _ := genHEVCClipFor(t, ffmpeg, ffprobe, dir, 320, 240, strconv.Itoa(durationSec), "yuv420p", 0)
	aus := groupRawHEVCAUs(t, annexB)
	require.NotEmpty(t, aus)

	preset := ResolvedPreset{
		Name: "generic", GopSeconds: 2, VideoBitrateKbps: targetKbps, AudioBitrateKbps: 128,
		Resolution: "320x240", Framerate: 30, Profile: "main", Bframes: 0,
	}
	lt, err := NewNativeTranscoder(TranscoderConfig{
		InputCodec: CodecH265, Preset: preset,
		Native: NativeOptions{QueueSize: len(aus) + 5, OutputQueueSize: 64},
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, lt.Start(ctx))

	type sample struct {
		pts int64
		n   int
	}
	samples := make(chan sample, len(aus)+8)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for tau := range lt.Output() {
			n := 0
			for _, nalu := range tau.AU {
				n += len(nalu)
			}
			samples <- sample{pts: tau.PTS, n: n}
		}
	}()
	for i, au := range aus {
		require.NoError(t, lt.WriteInput(int64(i)*3000, au))
	}
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 20*time.Second)
	require.NoError(t, lt.Flush(flushCtx))
	flushCancel()
	require.NoError(t, lt.Stop())
	<-readerDone
	close(samples)

	buckets := map[int64]int64{}
	var total int64
	for s := range samples {
		total += int64(s.n)
		buckets[s.pts/90000] += int64(s.n)
	}
	require.NotEmpty(t, buckets)
	avgKbps := float64(total) * 8 / 1000 / durationSec
	require.LessOrEqual(t, avgKbps, float64(targetKbps)*1.15, "steady-state average bitrate")
	var peak int64
	for _, b := range buckets {
		if b > peak {
			peak = b
		}
	}
	peakKbps := float64(peak) * 8 / 1000
	require.LessOrEqual(t, peakKbps, float64(targetKbps)*2, "1s bitrate peak (%.0f kbps)", peakKbps)
}

func TestH264Enc_FFmpegDecodeSizes(t *testing.T) {
	ffmpeg, ffprobe := requireFFmpeg(t)
	for _, dims := range [][2]int{{1920, 1080}, {1080, 1920}, {1280, 720}} {
		w, h := dims[0], dims[1]
		t.Run(strconv.Itoa(w)+"x"+strconv.Itoa(h), func(t *testing.T) {
			enc, err := h264enc.NewEncoder(h264enc.CreateParam{
				Width: w, Height: h, GOP: 60, ConstInputFlag: 1, CABAC: true,
				VBVSizeBytes: 1_000_000,
			})
			require.NoError(t, err)
			y := make([]byte, w*h)
			u := make([]byte, w/2*h/2)
			v := make([]byte, w/2*h/2)
			for i := range y {
				y[i] = byte((i*5 + i/w*3) & 0xff)
			}
			for i := range u {
				u[i] = 100
				v[i] = 160
			}
			raw, err := enc.EncodeFrame(h264enc.RunParam{
				EncodeSpeed: 8, QPMin: 18, QPMax: 45,
				DesiredFrameBytes: 4000 * 1000 / 8 / 30, Deblock: true,
			}, h264enc.IoYuv{Yuv: [3][]byte{y, u, v}, Stride: [3]int{w, w / 2, w / 2}})
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "one.h264")
			require.NoError(t, os.WriteFile(path, append([]byte(nil), raw...), 0o644))
			out, err := runCmd(t, ffmpeg, "-v", "error", "-i", path, "-f", "null", "-")
			require.NoError(t, err, "decode: %s", out)
			require.Empty(t, strings.TrimSpace(string(out)))
			probe, err := runCmd(t, ffprobe, "-v", "error", "-select_streams", "v:0",
				"-show_entries", "stream=codec_name,width,height", "-of", "csv=p=0", path)
			require.NoError(t, err, "ffprobe: %s", probe)
			require.Equal(t, "h264,"+strconv.Itoa(w)+","+strconv.Itoa(h), strings.TrimSpace(string(probe)))
		})
	}
}
