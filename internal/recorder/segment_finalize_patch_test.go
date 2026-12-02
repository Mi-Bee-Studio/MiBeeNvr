package recorder

import (
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/require"
)

type patchRecordingMuxer struct {
	mu sync.Mutex
	d  time.Duration
}

func (m *patchRecordingMuxer) Close() error { return nil }

func (m *patchRecordingMuxer) PatchLastVideoSampleDuration(d time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.d = d
	return nil
}

// A single-frame segment's sample duration is the first-frame clamp (1ms).
// The finalize skeleton must replace it with the segment's wall span so the
// merged timeline stays truthful (#1297).
func TestFinalizeSegmentPatchesSingleFrameDuration(t *testing.T) {
	store, err := storage.NewManager(t.TempDir())
	require.NoError(t, err)
	tempPath, finalPath, err := store.CreateSegment("cam-one", "h264")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(tempPath, []byte("stub"), 0o644))

	m := &patchRecordingMuxer{}
	db := &ghostCountingDB{}
	FinalizeSegment(SegmentFinalizeParams{
		Log:        slog.Default(),
		CameraID:   "cam-one",
		Store:      store,
		DB:         db,
		Muxer:      m,
		TempPath:   tempPath,
		FinalPath:  finalPath,
		SegStart:   time.Now().Add(-7 * time.Second),
		FrameCount: 1,
		Format:     model.FormatH264,
	})

	m.mu.Lock()
	got := m.d
	m.mu.Unlock()
	require.GreaterOrEqual(t, got, 5*time.Second)
	require.Equal(t, 1, db.count())
}
