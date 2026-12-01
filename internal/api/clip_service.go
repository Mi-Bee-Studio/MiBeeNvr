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
	if rec.Duration > 0 && float64(endMS)/1000 > rec.Duration+1 {
		return nil, fmt.Errorf("end exceeds recording duration (%.1fs)", rec.Duration)
	}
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
	_ = s.db.UpdateClipResult(ctx, row.ID, "done", res.Path, "", res.ActualStart.Milliseconds(), res.Duration.Milliseconds(), res.Size)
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
