package muxer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/abema/go-mp4"
	"github.com/stretchr/testify/require"
)

// writeStblLegacy is the pre-P1-5 reflection-marshalling implementation, kept
// in tests only as the byte-for-byte compatibility oracle for the hand-written
// binary sample tables in writeStbl.
func writeStblLegacy(w *mp4.Writer, tr *track) error {
	bi, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stbl")})
	if err != nil {
		return err
	}

	bi2, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stsd")})
	if err != nil {
		return err
	}
	if _, err := mp4.Marshal(w, &mp4.Stsd{EntryCount: 1}, mp4.Context{}); err != nil {
		return err
	}
	if tr.isAudio {
		switch tr.audioCodec {
		case "g711":
			if err := writeG711SampleEntry(w, tr); err != nil {
				return err
			}
		case "opus":
			if err := writeOpusSampleEntry(w, tr); err != nil {
				return err
			}
		default:
			if err := writeAACSampleEntry(w, tr); err != nil {
				return err
			}
		}
	} else if tr.isH265 {
		if err := writeH265SampleEntry(w, tr); err != nil {
			return err
		}
	} else {
		if err := writeH264SampleEntry(w, tr); err != nil {
			return err
		}
	}
	if _, err := w.EndBox(); err != nil {
		return err
	}
	_ = bi2

	bi6, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stts")})
	if err != nil {
		return err
	}
	var sttsEntries []mp4.SttsEntry
	if len(tr.samples) > 0 {
		sttsEntries = make([]mp4.SttsEntry, 0, len(tr.samples))
		prevDelta := uint32(tr.samples[0].duration.Milliseconds())
		runCount := uint32(1)
		for i := 1; i < len(tr.samples); i++ {
			delta := uint32(tr.samples[i].duration.Milliseconds())
			if delta == prevDelta {
				runCount++
				continue
			}
			sttsEntries = append(sttsEntries, mp4.SttsEntry{SampleCount: runCount, SampleDelta: prevDelta})
			prevDelta = delta
			runCount = 1
		}
		sttsEntries = append(sttsEntries, mp4.SttsEntry{SampleCount: runCount, SampleDelta: prevDelta})
	}
	if _, err := mp4.Marshal(w, &mp4.Stts{EntryCount: uint32(len(sttsEntries)), Entries: sttsEntries}, mp4.Context{}); err != nil {
		return err
	}
	if _, err := w.EndBox(); err != nil {
		return err
	}
	_ = bi6

	bi7, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stsc")})
	if err != nil {
		return err
	}
	stscEntries := []mp4.StscEntry{{FirstChunk: 1, SamplesPerChunk: 1, SampleDescriptionIndex: 1}}
	if len(tr.samples) == 0 {
		stscEntries = nil
	}
	if _, err := mp4.Marshal(w, &mp4.Stsc{EntryCount: uint32(len(stscEntries)), Entries: stscEntries}, mp4.Context{}); err != nil {
		return err
	}
	if _, err := w.EndBox(); err != nil {
		return err
	}
	_ = bi7

	bi8, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stsz")})
	if err != nil {
		return err
	}
	sizes := make([]uint32, len(tr.samples))
	for i, s := range tr.samples {
		sizes[i] = s.size
	}
	if _, err := mp4.Marshal(w, &mp4.Stsz{SampleSize: 0, SampleCount: uint32(len(sizes)), EntrySize: sizes}, mp4.Context{}); err != nil {
		return err
	}
	if _, err := w.EndBox(); err != nil {
		return err
	}
	_ = bi8

	bi9, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stco")})
	if err != nil {
		return err
	}
	stco := &mp4.Stco{EntryCount: 0, ChunkOffset: nil}
	if len(tr.samples) > 0 {
		stco.ChunkOffset = make([]uint32, len(tr.samples))
		for i, s := range tr.samples {
			stco.ChunkOffset[i] = uint32(s.offset)
		}
		stco.EntryCount = uint32(len(tr.samples))
	}
	if _, err := mp4.Marshal(w, stco, mp4.Context{}); err != nil {
		return err
	}
	if _, err := w.EndBox(); err != nil {
		return err
	}
	_ = bi9

	if !tr.isAudio && len(tr.syncSamples) > 0 && len(tr.syncSamples) < len(tr.samples) {
		biSS, err := w.StartBox(&mp4.BoxInfo{Type: mp4.StrToBoxType("stss")})
		if err != nil {
			return err
		}
		if _, err := mp4.Marshal(w, &mp4.Stss{EntryCount: uint32(len(tr.syncSamples)), SampleNumber: tr.syncSamples}, mp4.Context{}); err != nil {
			return err
		}
		if _, err := w.EndBox(); err != nil {
			return err
		}
		_ = biSS
	}
	_, err = w.EndBox()
	_ = bi
	return err
}

func renderStbl(t *testing.T, tr *track, legacy bool) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stbl.bin")
	f, err := os.Create(path)
	require.NoError(t, err)
	w := mp4.NewWriter(f)
	if legacy {
		require.NoError(t, writeStblLegacy(w, tr))
	} else {
		require.NoError(t, writeStbl(w, tr))
	}
	require.NoError(t, f.Close())
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return b
}

// TestWriteStblByteIdentical pins byte compatibility between the hand-written
// binary tables and the previous abema reflection marshalling across track
// kinds, sync-sample edge cases, and large sample counts.
func TestWriteStblByteIdentical(t *testing.T) {
	cases := []struct {
		name string
		tr   *track
	}{
		{"empty-video", &track{id: 1, sps: testSPS, pps: testPPS}},
		{"empty-audio", &track{id: 2, isAudio: true, audioCodec: "aac", audioConfig: []byte{0x12, 0x10}}},
		{"h264-mixed", &track{
			id: 1, sps: testSPS, pps: testPPS,
			samples: []sample{
				{offset: 100, size: 1234, duration: 33 * time.Millisecond},
				{offset: 1400, size: 900, duration: 33 * time.Millisecond},
				{offset: 2400, size: 950, duration: 40 * time.Millisecond},
				{offset: 3400, size: 880, duration: 33 * time.Millisecond},
				{offset: 4300, size: 910, duration: 33 * time.Millisecond},
			},
			syncSamples: []uint32{1, 4},
		}},
		{"h264-all-sync", &track{
			id: 1, sps: testSPS, pps: testPPS,
			samples: []sample{
				{offset: 100, size: 100, duration: 33 * time.Millisecond},
				{offset: 300, size: 100, duration: 33 * time.Millisecond},
				{offset: 500, size: 100, duration: 33 * time.Millisecond},
			},
			syncSamples: []uint32{1, 2, 3},
		}},
		{"h265-mixed", &track{
			id: 1, vps: []byte{0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x78, 0x95, 0x98, 0x09}, sps: testSPS, pps: testPPS, isH265: true,
			samples: []sample{
				{offset: 100, size: 500, duration: 40 * time.Millisecond},
				{offset: 700, size: 200, duration: 40 * time.Millisecond},
				{offset: 1000, size: 210, duration: 40 * time.Millisecond},
				{offset: 1300, size: 550, duration: 40 * time.Millisecond},
			},
			syncSamples: []uint32{1, 4},
		}},
		{"audio-g711", &track{
			id: 2, isAudio: true, audioCodec: "g711", g711MULaw: true, g711Rate: 8000,
			samples: []sample{
				{offset: 100, size: 160, duration: 20 * time.Millisecond},
				{offset: 300, size: 160, duration: 20 * time.Millisecond},
			},
		}},
	}
	// Large case exercises multi-pass RLE, scratch buffer sizing and uint32 offsets.
	large := &track{id: 1, sps: testSPS, pps: testPPS}
	for i := range 2000 {
		large.samples = append(large.samples, sample{
			offset:   int64(100 + i*1024),
			size:     uint32(500 + i%17),
			duration: time.Duration(33+i%3) * time.Millisecond,
		})
		if i%50 == 0 {
			large.syncSamples = append(large.syncSamples, uint32(i+1))
		}
	}
	cases = append(cases, struct {
		name string
		tr   *track
	}{"large-2000", large})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderStbl(t, tc.tr, false)
			want := renderStbl(t, tc.tr, true)
			require.Equal(t, want, got, "hand-written sample tables must be byte-identical to abema marshalling")
			require.GreaterOrEqual(t, binary.BigEndian.Uint32(got[0:4]), uint32(16))
		})
	}
}
