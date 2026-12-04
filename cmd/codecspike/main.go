// Command codecspike measures the pure-Go decoder (internal/codec) against
// real camera streams: reads an Annex-B H.264/HEVC stream, groups it into
// access units, decodes each one, and reports per-frame wall time plus the
// first frames as JPEGs for visual inspection.
//
// It is the standing tool behind the quarterly codec-ecosystem survey: run
// it on a target board against a current camera stream to re-validate
// decode correctness and latency after any upstream library bump.
//
// Usage: codecspike <stream.h264|stream.265> [maxAU] [jpgdir]
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/codec"
)

// splitAnnexB splits a start-code delimited stream into raw NALUs.
func splitAnnexB(data []byte) [][]byte {
	var nals [][]byte
	i := 0
	for i+2 < len(data) {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 {
			start := i + 3
			next := -1
			for j := start; j+2 < len(data); j++ {
				if data[j] == 0 && data[j+1] == 0 && data[j+2] == 1 {
					next = j
					break
				}
			}
			end := len(data)
			if next >= 0 {
				end = next
				for end > start && data[end-1] == 0 {
					end--
				}
			}
			if end > start {
				nals = append(nals, data[start:end])
			}
			if next < 0 {
				break
			}
			i = next
			continue
		}
		i++
	}
	return nals
}

// groupAUs slices the NAL list into access units: a new AU starts at each
// parameter-set NAL (SPS). Trailing NALs without a following SPS still form
// the last AU; leading garbage before the first SPS is dropped.
func groupAUs(nals [][]byte) [][][]byte {
	var aus [][][]byte
	var cur [][]byte
	hasParam := false
	for _, n := range nals {
		if len(n) < 2 {
			continue
		}
		if codec.Codec([][]byte{n}) != "" {
			if hasParam {
				aus = append(aus, cur)
			}
			cur, hasParam = nil, true
		}
		cur = append(cur, n)
	}
	if hasParam && len(cur) > 0 {
		aus = append(aus, cur)
	}
	return aus
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: codecspike <stream.h264|stream.265> [maxAU] [jpgdir]")
		os.Exit(2)
	}
	path := os.Args[1]
	maxAU := 30
	if len(os.Args) > 2 {
		fmt.Sscanf(os.Args[2], "%d", &maxAU)
	}
	jpgDir := "."
	if len(os.Args) > 3 {
		jpgDir = os.Args[3]
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	aus := groupAUs(splitAnnexB(data))
	fmt.Printf("file=%s aus=%d\n", filepath.Base(path), len(aus))

	decoded, failed := 0, 0
	var total time.Duration
	worst, best := time.Duration(0), time.Duration(1<<62)
	for i, au := range aus {
		if i >= maxAU {
			break
		}
		t0 := time.Now()
		_, err := codec.DecodeLumaGrid(au, 160, 120)
		dt := time.Since(t0)
		if err != nil {
			failed++
			if failed <= 5 {
				fmt.Printf("au[%d] FAIL %v (%s)\n", i, err, dt)
			}
			continue
		}
		decoded++
		total += dt
		if dt < best {
			best = dt
		}
		if dt > worst {
			worst = dt
		}
		if decoded <= 2 {
			if jpg, jerr := codec.DecodeAUToJPEG(au); jerr == nil {
				name := filepath.Base(path)
				_ = os.WriteFile(filepath.Join(jpgDir, fmt.Sprintf("%s_au%03d.jpg", name, i)), jpg, 0o644)
			}
		}
	}
	avg := time.Duration(0)
	if decoded > 0 {
		avg = total / time.Duration(decoded)
	}
	fmt.Printf("RESULT decoded=%d failed=%d avg=%s min=%s max=%s\n",
		decoded, failed, avg.Round(time.Millisecond), best.Round(time.Millisecond), worst.Round(time.Millisecond))
}
