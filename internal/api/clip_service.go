package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/clip"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/merge"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// ClipService renders share clips asynchronously and mints the short-link
// tokens (#1218). Rendering is pure-Go remuxing (no FFmpeg).
type ClipService struct {
	db      *storage.DB
	dir     string
	ttl     time.Duration
	baseURL func() string
}

func NewClipService(db *storage.DB, dataDir string, ttl time.Duration) *ClipService {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &ClipService{db: db, dir: filepath.Join(dataDir, "clips"), ttl: ttl}
}

// SetBaseURL lets the API render absolute share links behind a gateway.
func (s *ClipService) SetBaseURL(fn func() string) { s.baseURL = fn }

func (s *ClipService) Create(ctx context.Context, recordingID string, startMS, endMS int64) (*storage.ClipRow, error) {
	rec, err := s.db.GetRecording(ctx, recordingID)
	if err != nil || rec == nil {
		return nil, fmt.Errorf("recording not found")
	}
	src := rec.MergePath
	if src == "" {
		src = rec.FilePath
	}
	if src == "" {
		return nil, errors.New("recording has no file")
	}
	// No duration gate here: rec.Duration is the catalogued value and can be
	// LONGER than the file (rolling merge consumes source segments), which
	// used to reject clips of the tail with "end exceeds recording duration".
	// The renderer is the authority — clip.Cut clamps the end to the real
	// media duration and errors only when nothing remains to clip.
	row := storage.ClipRow{
		ID:          "clip-" + randHex(8),
		RecordingID: recordingID,
		CameraID:    rec.CameraID,
		Path:        filepath.Join(s.dir, "clip-"+randHex(8)+".mp4"),
		Status:      "pending",
		StartMS:     startMS,
		EndMS:       endMS,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.db.InsertClip(ctx, row); err != nil {
		return nil, err
	}
	go s.render(row, src, startMS, endMS)
	return &row, nil
}

func (s *ClipService) render(row storage.ClipRow, src string, startMS, endMS int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = s.db.UpdateClipResult(ctx, row.ID, "running", "", "", 0, 0, 0)
	res, err := clip.Cut(ctx, src, row.Path, time.Duration(startMS)*time.Millisecond, time.Duration(endMS)*time.Millisecond)
	if err != nil {
		slog.Warn("clip render failed", "clip_id", row.ID, "error", err)
		_ = s.db.UpdateClipResult(ctx, row.ID, "failed", "", err.Error(), 0, 0, 0)
		return
	}
	if uerr := s.db.UpdateClipResult(ctx, row.ID, "done", res.Path, "", res.ActualStart.Milliseconds(), res.Duration.Milliseconds(), res.Size); uerr != nil {
		slog.Warn("range clip result update failed", "clip_id", row.ID, "error", uerr)
	}
	// Operators need an explicit completion line: without it a long render is
	// indistinguishable from a stuck one (#1294 investigation on M5).
	slog.Info("range clip done", "clip_id", row.ID, "duration_ms", res.Duration.Milliseconds(), "size", res.Size)
}

// Share mints a token for a finished clip. maxDownloads 0 = unlimited.
func (s *ClipService) Share(ctx context.Context, clipID string, ttl time.Duration, maxDownloads int) (string, time.Time, error) {
	row, err := s.db.GetClip(ctx, clipID)
	if err != nil {
		return "", time.Time{}, errors.New("clip not found")
	}
	if row.Status != "done" {
		return "", time.Time{}, fmt.Errorf("clip is %s", row.Status)
	}
	if ttl <= 0 {
		ttl = s.ttl
	}
	if ttl > 7*24*time.Hour {
		ttl = 7 * 24 * time.Hour
	}
	expires := time.Now().UTC().Add(ttl)
	token := randHex(16)
	if err := s.db.CreateClipToken(ctx, storage.ClipTokenRow{Token: token, ClipID: clipID, ExpiresAt: expires, MaxDownloads: maxDownloads}); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// ShortLinkURL returns the public URL for a token.
func (s *ClipService) ShortLinkURL(token string) string {
	base := ""
	if s.baseURL != nil {
		base = s.baseURL()
	}
	return base + "/c/" + token
}

// ConsumeDownload validates a token and returns the clip path.
func (s *ClipService) ConsumeDownload(ctx context.Context, token string) (string, error) {
	clipID, err := s.db.ConsumeClipToken(ctx, token)
	if err != nil {
		return "", err
	}
	row, err := s.db.GetClip(ctx, clipID)
	if err != nil || row.Status != "done" {
		return "", storage.ErrClipTokenInvalid
	}
	return row.Path, nil
}

// PeekToken resolves a token without consuming it (used by /c/{token}).
func (s *ClipService) PeekToken(ctx context.Context, token string) (string, error) {
	clipID, exp, maxDL, downloads, err := s.db.PeekClipToken(ctx, token)
	if err != nil || time.Now().After(exp) {
		return "", storage.ErrClipTokenInvalid
	}
	if maxDL > 0 && downloads >= maxDL {
		return "", storage.ErrClipTokenInvalid
	}
	return clipID, nil
}

// Cleanup removes clips older than the TTL.
func (s *ClipService) Cleanup(ctx context.Context, now time.Time) {
	paths, err := s.db.DeleteExpiredClips(ctx, now.Add(-s.ttl))
	if err != nil {
		slog.Warn("clip cleanup failed", "error", err)
		return
	}
	for _, p := range paths {
		_ = os.Remove(p)
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// recordingSpan is the minimal wall-clock view of one recording used to plan
// a cross-recording clip (#1277).
type recordingSpan struct {
	ID       string
	Path     string
	Start    time.Time
	Duration time.Duration
}

// probeClipDuration is the sample-table probe used to enlarge a recording's
// DB duration when the file holds more than the row claims. Var so tests can
// observe which files are probed.
var probeClipDuration = func(path string) (time.Duration, bool) {
	info, err := merge.ParseSegment(path)
	if err != nil || info == nil {
		return 0, false
	}
	if d := info.EffectiveDuration(); d > 0 {
		return d, true
	}
	return 0, false
}

// planRecordingSpans turns DB rows into clip spans. Rows whose DB window ends
// before the requested start (5-minute slack for under-reported durations) are
// skipped WITHOUT probing their sample tables: a 24h lookback on a 30s-segment
// camera holds thousands of rows, and probing each made a 10s clip take ~24s
// on M5 (#1290 verification).
func planRecordingSpans(recs []model.Recording, start, end time.Time) []recordingSpan {
	const slack = 5 * time.Minute
	spans := make([]recordingSpan, 0, len(recs))
	for _, rec := range recs {
		dur := time.Duration(rec.Duration * float64(time.Second))
		if dur <= 0 {
			continue
		}
		if !rec.StartedAt.Before(end) || !rec.StartedAt.Add(dur+slack).After(start) {
			continue
		}
		if rec.FilePath != "" {
			if probed, ok := probeClipDuration(rec.FilePath); ok && probed > dur {
				dur = probed
			}
		}
		spans = append(spans, recordingSpan{ID: rec.ID, Path: rec.FilePath, Start: rec.StartedAt, Duration: dur})
	}
	return spans
}

// buildClipParts maps a wall-clock range onto per-recording slices. Only the
// first overlapping recording may start mid-file (keyframe-aligned later);
// subsequent parts start at 0 so the reference chain stays complete.
func buildClipParts(recs []recordingSpan, start, end time.Time) ([]clip.Part, string, error) {
	parts := make([]clip.Part, 0, len(recs))
	firstID := ""
	for _, rec := range recs {
		if rec.Path == "" || rec.Duration <= 0 {
			continue
		}
		recEnd := rec.Start.Add(rec.Duration)
		if !rec.Start.Before(end) || !recEnd.After(start) {
			continue
		}
		offStart := time.Duration(0)
		if start.After(rec.Start) {
			offStart = start.Sub(rec.Start)
		}
		offEnd := rec.Duration
		if end.Before(recEnd) {
			offEnd = end.Sub(rec.Start)
		}
		if offEnd <= offStart {
			continue
		}
		if firstID == "" {
			firstID = rec.ID
		} else {
			offStart = 0 // later parts begin at the file's first sample
		}
		parts = append(parts, clip.Part{Path: rec.Path, Start: offStart, End: offEnd})
	}
	if len(parts) == 0 {
		return nil, "", errors.New("no recordings overlap the requested range")
	}
	return parts, firstID, nil
}

// CreateRange queues a clip spanning one or more recordings by wall clock.
func (s *ClipService) CreateRange(ctx context.Context, cameraID string, start, end time.Time) (*storage.ClipRow, error) {
	if cameraID == "" {
		return nil, errors.New("camera_id is required")
	}
	if !end.After(start) {
		return nil, errors.New("end_at must be after start_at")
	}
	if end.Sub(start) > 10*time.Minute {
		return nil, errors.New("range exceeds the 10 minute clip limit")
	}
	recs, err := s.db.ListRecordings(ctx, model.RecordingFilter{
		CameraID: cameraID, StartTime: start.Add(-24 * time.Hour), EndTime: end.Add(time.Minute), Limit: 1000, SortOrder: "asc",
	})
	if err != nil {
		return nil, err
	}
	// Use the larger of the DB wall-window and the file's probed duration:
	// merged files occasionally report a stub mdhd (seen: 22ms for a 698s
	// recording on M5), while GB/live rows report a longer window than the
	// mdat. CutSegments clamps each part to the real sample duration, so
	// planning with the larger bound keeps the requested range reachable.
	spans := planRecordingSpans(recs, start, end)
	parts, firstID, err := buildClipParts(spans, start, end)
	if err != nil {
		return nil, err
	}
	row := storage.ClipRow{
		ID:          "clip-" + randHex(8),
		RecordingID: firstID,
		CameraID:    cameraID,
		Path:        filepath.Join(s.dir, "clip-"+randHex(8)+".mp4"),
		Status:      "pending",
		StartMS:     start.UnixMilli(),
		EndMS:       end.UnixMilli(),
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.db.InsertClip(ctx, row); err != nil {
		return nil, err
	}
	go s.renderParts(row, parts)
	return &row, nil
}

func (s *ClipService) renderParts(row storage.ClipRow, parts []clip.Part) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	_ = s.db.UpdateClipResult(ctx, row.ID, "running", "", "", 0, 0, 0)
	slog.Info("range clip rendering", "clip_id", row.ID, "camera_id", row.CameraID, "parts", len(parts))
	res, err := clip.CutSegments(ctx, row.Path, parts)
	if err != nil {
		slog.Warn("range clip render failed", "clip_id", row.ID, "error", err)
		_ = s.db.UpdateClipResult(ctx, row.ID, "failed", "", err.Error(), 0, 0, 0)
		return
	}
	if uerr := s.db.UpdateClipResult(ctx, row.ID, "done", res.Path, "", res.ActualStart.Milliseconds(), res.Duration.Milliseconds(), res.Size); uerr != nil {
		slog.Warn("range clip result update failed", "clip_id", row.ID, "error", uerr)
	}
	slog.Info("range clip done", "clip_id", row.ID, "duration_ms", res.Duration.Milliseconds(), "size", res.Size)
}
