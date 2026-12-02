package api

import (
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// A 24h lookback on a 30s-segment camera holds thousands of rows; probing each
// sample table made clip planning take ~24s on M5. Rows that cannot overlap
// the requested range must be skipped without touching the filesystem.
func TestPlanRecordingSpansSkipsNonOverlappingRows(t *testing.T) {
	start := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Second)

	var probed []string
	orig := probeClipDuration
	probeClipDuration = func(path string) (time.Duration, bool) {
		probed = append(probed, path)
		return 0, false
	}
	t.Cleanup(func() { probeClipDuration = orig })

	recs := make([]model.Recording, 0, 200)
	old := start.Add(-20 * time.Hour)
	for i := 0; i < 199; i++ {
		recs = append(recs, model.Recording{
			ID:        "old",
			FilePath:  "/old.mp4",
			StartedAt: old.Add(time.Duration(i) * 30 * time.Second),
			Duration:  30,
		})
	}
	recs = append(recs, model.Recording{
		ID:        "hit",
		FilePath:  "/hit.mp4",
		StartedAt: start.Add(-2 * time.Second),
		Duration:  30,
	})

	spans := planRecordingSpans(recs, start, end)
	require.Len(t, spans, 1)
	require.Equal(t, "hit", spans[0].ID)
	require.Equal(t, []string{"/hit.mp4"}, probed)
}

// The probe may only ENLARGE a span: a stub-mdhd row keeps its DB window.
func TestPlanRecordingSpansPrefersLargerDuration(t *testing.T) {
	start := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	orig := probeClipDuration
	probeClipDuration = func(path string) (time.Duration, bool) { return 5 * time.Minute, true }
	t.Cleanup(func() { probeClipDuration = orig })

	recs := []model.Recording{{
		ID:        "rec",
		FilePath:  "/rec.mp4",
		StartedAt: start,
		Duration:  60,
	}}
	spans := planRecordingSpans(recs, start, start.Add(10*time.Second))
	require.Len(t, spans, 1)
	require.Equal(t, 5*time.Minute, spans[0].Duration)

	probeClipDuration = func(path string) (time.Duration, bool) { return 10 * time.Second, true }
	spans = planRecordingSpans(recs, start, start.Add(10*time.Second))
	require.Equal(t, 60*time.Second, spans[0].Duration)
}
