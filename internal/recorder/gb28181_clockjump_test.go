package recorder

import (
	"context"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/streamhub"
	"github.com/stretchr/testify/require"
)

// TestGB28181Recorder_AdaptiveSparseNoFalseClockJump reproduces the .62.104
// "RTP clock jumped gap=5.0xxs every ~30s" symptom (#75): in adaptive
// timelapse mode disk writes are intentionally sparse, so the gap between
// WRITTEN AUs is not an RTP clock-domain discontinuity. The guard must key
// off consecutive RECEIVED AUs instead.
func TestGB28181Recorder_AdaptiveSparseNoFalseClockJump(t *testing.T) {
	cam := "adaptive-jump-cam"
	store, err := storage.NewManager(t.TempDir())
	require.NoError(t, err)
	cfg := DefaultAdaptiveConfig()
	cfg.TimelapseInterval = 30 * time.Second
	cfg.NoVideoExit = true // keep timelapse stable for this white-box test
	rec := NewGB28181Recorder(GB28181Config{
		CameraID:      cam,
		Encoding:      "h264",
		SegmentDur:    10 * time.Minute,
		Store:         store,
		RecordEnabled: true,
		Adaptive:      &cfg,
	}, nil)
	rec.Hub = streamhub.New()
	rec.Hub.SetCameraID(cam)
	require.NoError(t, rec.Start(context.Background()))
	rec.OnInvite()
	defer func() { _ = rec.Stop() }()

	sps := []byte{0x67, 0x42, 0x80, 0x0A}
	pps := []byte{0x68, 0xCE, 0x3C, 0x80}
	idr := []byte{0x65, 0x88, 0x80, 0x00}
	pframe := []byte{0x41, 0x9A, 0x24, 0x80}

	const base = int64(90000)
	rec.WriteNALU([][]byte{sps, pps, idr}, base, true) // opens segment, lastPtsTicks = base

	// Enter sparse mode as if the calm threshold had elapsed.
	rec.gate.t.setMode(adaptiveTimelapse, time.Now(), "test")
	rec.gate.t.lastSparseWrite = time.Now()
	before := RTPClockJumpCount(cam)

	// 6 seconds of continuous received AUs (180 @30fps): all disk writes
	// skipped by the sparse gate, but RTP timestamps advance smoothly.
	for i := 1; i <= 180; i++ {
		rec.WriteNALU([][]byte{pframe}, base+int64(i)*3000, false)
	}
	// Resume normal mode (e.g. activity/audio trigger) and write one AU:
	// 6s ahead of the last WRITTEN AU (> maxClockJumpTicks), only 33ms ahead
	// of the last RECEIVED AU.
	rec.gate.t.setMode(adaptiveNormal, time.Now(), "test")
	rec.WriteNALU([][]byte{pframe}, base+181*3000, false)

	require.Equal(t, before, RTPClockJumpCount(cam),
		"sparse adaptive write gap must not be reported as an RTP clock jump")
	require.NoError(t, rec.Stop())
	require.Len(t, gbFiles(t, store, cam), 1,
		"segment must stay open across intentional sparse write gaps")
}
