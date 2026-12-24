package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// parseTime's shape-based fast paths must agree with the legacy fallback
// sequence on every accepted format (including UTC conversion for RFC3339).
func TestParseTimeFastPathsExact(t *testing.T) {
	cases := []struct {
		input string
		want  time.Time
	}{
		{"2026-04-30 15:30:00", time.Date(2026, 4, 30, 15, 30, 0, 0, time.UTC)},
		{"2026-04-30 15:30:00.123456789", time.Date(2026, 4, 30, 15, 30, 0, 123456789, time.UTC)},
		{"2026-04-30T15:30:00Z", time.Date(2026, 4, 30, 15, 30, 0, 0, time.UTC)},
		{"2026-04-30T15:30:00+08:00", time.Date(2026, 4, 30, 7, 30, 0, 0, time.UTC)},
		{"2026-04-30T15:30:00.123456789+08:00", time.Date(2026, 4, 30, 7, 30, 0, 123456789, time.UTC)},
	}
	for _, tc := range cases {
		got, err := parseTime(tc.input)
		require.NoError(t, err, tc.input)
		require.True(t, tc.want.Equal(got), "input %q: want %v, got %v", tc.input, tc.want, got)
	}
}

// scanRecordingRows preallocates from the query limit (capped) and must handle
// result sets both smaller and larger than the hint without dropping or aliasing rows.
func TestScanRecordingRowsCapacityHint(t *testing.T) {
	ctx := context.Background()
	db, err := New(filepath.Join(t.TempDir(), "cap_hint.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(ctx))

	const count = 300
	base := time.Date(2026, 4, 30, 15, 0, 0, 0, time.UTC)
	for i := range count {
		start := base.Add(time.Duration(i) * time.Minute)
		require.NoError(t, db.InsertRecording(ctx, &model.Recording{
			ID:          fmt.Sprintf("cap-%03d", i),
			CameraID:    "cam-cap",
			FilePath:    fmt.Sprintf("/tmp/cap-%03d.mp4", i),
			Format:      model.FormatH264,
			StartedAt:   start,
			EndedAt:     start.Add(time.Minute),
			Duration:    60,
			FileSize:    1024,
			FrameCount:  1800,
			MergeStatus: model.MergeStatusPending,
		}))
	}

	for _, tc := range []struct {
		name  string
		limit int
	}{
		{"unbounded", 0},
		{"small-limit", 10},
		{"above-default", 400},
		{"clamped-limit", 99999},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recs, err := db.ListRecordings(ctx, model.RecordingFilter{CameraID: "cam-cap", Limit: tc.limit})
			require.NoError(t, err)
			want := count
			if tc.limit > 0 && tc.limit < want {
				want = tc.limit
			}
			require.Len(t, recs, want)
			require.Equal(t, "cap-299", recs[0].ID)
			require.Equal(t, base.Add(299*time.Minute), recs[0].StartedAt.UTC())
			require.Equal(t, base.Add(300*time.Minute), recs[0].EndedAt.UTC())
			require.Equal(t, fmt.Sprintf("cap-%03d", count-want), recs[want-1].ID)
			require.Equal(t, base.Add(time.Duration(count-want)*time.Minute), recs[want-1].StartedAt.UTC())
		})
	}
}
