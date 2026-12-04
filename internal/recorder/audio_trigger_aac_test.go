package recorder

// AAC loudness-path tests (issue #478 follow-up: audio_trigger for AAC
// cameras). The fixture is 1.5s of a 440Hz full-scale sine — AAC-LC, mono,
// 44.1kHz, 64kbps ADTS — generated once with ffmpeg and committed; the tests
// walk its ADTS frames into raw access units, which is exactly the form the
// RTSP MPEG4-GENERIC depacketizer hands the recorder and what the muxer's
// AAC track stores.

import (
	"math"
	"os"
	"testing"
	"time"

	"github.com/gen2brain/aac"
)

// loadFixtureAUs reads the ADTS fixture and returns its raw access units
// (ADTS headers stripped) plus the ADTS-reported config of the first frame.
func loadFixtureAUs(t *testing.T) ([][]byte, aac.Config) {
	t.Helper()
	data, err := os.ReadFile("testdata/aac-lc-mono-44k.adts")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var aus [][]byte
	var first aac.Config
	for off := 0; len(data) > 0; off++ {
		h, err := aac.ParseADTS(data)
		if err != nil {
			t.Fatalf("parse ADTS frame %d: %v", off, err)
		}
		if len(aus) == 0 {
			first = h.Config
		}
		aus = append(aus, data[h.HeaderLength:h.FrameLength])
		data = data[h.FrameLength:]
	}
	if len(aus) < 30 { // 1.5s at 1024 samples/frame ≈ 64 frames
		t.Fatalf("fixture yielded %d AUs, want ~64", len(aus))
	}
	return aus, first
}

func TestAACTriggerDecoderFixture(t *testing.T) {
	aus, _ := loadFixtureAUs(t)
	// ASC for AOT=2 (AAC-LC), 44100Hz (index 4), channel config 1 (mono):
	// 00010 0100 0001 000 = 0x12 0x08 (0x1210 would be stereo).
	asc := []byte{0x12, 0x08}
	dec, err := newAACTriggerDecoder(asc)
	if err != nil {
		t.Fatalf("newAACTriggerDecoder: %v", err)
	}

	var totalSamples int
	for i, au := range aus {
		pcm, err := dec.decode(au)
		if err != nil {
			t.Fatalf("decode AU %d: %v", i, err)
		}
		if len(pcm) != 1024 {
			t.Fatalf("AU %d decoded %d samples, want 1024", i, len(pcm))
		}
		totalSamples += len(pcm)
	}
	if dec.rate != 44100 || dec.channels != 1 {
		t.Fatalf("output rate/channels = %d/%d, want 44100/1", dec.rate, dec.channels)
	}
	// Audible sine mid-stream: RMS well above the noise floor. Frame 0 is
	// the encoder's silent priming frame — measure a frame from the middle.
	rms := func(s []int16) float64 {
		var sum float64
		for _, v := range s {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(s)))
	}
	mid, err := dec.decode(aus[10])
	if err != nil {
		t.Fatalf("re-decode AU 10: %v", err)
	}
	if r := rms(mid); r < 1000 {
		t.Fatalf("decoded mid-frame RMS %f suspiciously quiet (want a loud sine)", r)
	}
	if got := totalSamples; got < 44100*3/2-2048 || got > 44100*3/2+2048 {
		t.Fatalf("decoded %d samples total, want ~%d", got, 44100*3/2)
	}
}

func TestAACTriggerDecoderRejectsGarbage(t *testing.T) {
	if _, err := newAACTriggerDecoder([]byte{0xFF, 0xFF, 0xFF}); err == nil {
		t.Fatalf("garbage AudioSpecificConfig accepted")
	}
	// A valid ASC but a corrupt AU must surface as a decode error, not panic.
	dec, err := newAACTriggerDecoder([]byte{0x12, 0x08})
	if err != nil {
		t.Fatalf("newAACTriggerDecoder: %v", err)
	}
	if _, err := dec.decode([]byte{0xDE, 0xAD, 0xBE, 0xEF}); err == nil {
		t.Fatalf("corrupt access unit decoded without error")
	}
}

func TestAudioTriggerRuntimeAACIngest(t *testing.T) {
	aus, _ := loadFixtureAUs(t)
	dec, err := newAACTriggerDecoder([]byte{0x12, 0x08})
	if err != nil {
		t.Fatalf("newAACTriggerDecoder: %v", err)
	}
	cfg := DefaultAudioTriggerConfig()
	cfg.MinDBFS = -20 // a full-scale sine rides well above it
	rt := NewAudioTriggerRuntime(cfg, "cam", testAdaptiveLogger())

	var loudCalls int
	base := time.Now()
	fed := 0
	for i, au := range aus {
		pcm, err := dec.decode(au)
		if err != nil {
			t.Fatalf("decode AU %d: %v", i, err)
		}
		rt.IngestAAC(pcm, dec.rate, dec.channels, au, base.Add(time.Duration(fed)*time.Second/44100), func(time.Time) {
			loudCalls++
		})
		fed += len(pcm)
	}
	if loudCalls == 0 {
		t.Fatalf("loud window never fired over a full-scale sine stream")
	}
	// The ring must retain raw AUs (what the muxer track stores), not PCM.
	s := rt.Drain()
	if len(s) != len(aus) {
		t.Fatalf("ring retained %d samples, want %d", len(s), len(aus))
	}
	if s[0].Codec != AudioCodecAAC {
		t.Fatalf("ring sample codec = %q, want aac", s[0].Codec)
	}
	for i, au := range aus {
		if string(s[i].Data) != string(au) {
			t.Fatalf("ring AU %d does not match the raw access unit", i)
		}
		want := 1024 * time.Second / 44100 // ≈ 23.2ms
		if s[i].Dur < want-time.Millisecond || s[i].Dur > want+time.Millisecond {
			t.Fatalf("ring AU %d dur %s, want ~%s", i, s[i].Dur, want)
		}
	}
}
