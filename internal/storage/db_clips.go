package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ClipRow is one generated share clip (#1218).
type ClipRow struct {
	ID          string
	RecordingID string
	CameraID    string
	Path        string
	Status      string // pending|running|done|failed
	Error       string
	StartMS     int64
	EndMS       int64
	ActualMS    int64
	DurationMS  int64
	SizeBytes   int64
	CreatedAt   time.Time
}

// ClipTokenRow is a share token: decoupled from the clip so it can expire or
// be revoked without deleting the file.
type ClipTokenRow struct {
	Token        string
	ClipID       string
	ExpiresAt    time.Time
	MaxDownloads int
	Downloads    int
}

func (d *DB) InsertClip(ctx context.Context, c ClipRow) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO clips
		(id, recording_id, camera_id, path, status, error, start_ms, end_ms, actual_ms, duration_ms, size_bytes, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.RecordingID, c.CameraID, c.Path, c.Status, c.Error, c.StartMS, c.EndMS, c.ActualMS, c.DurationMS, c.SizeBytes, c.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (d *DB) UpdateClipResult(ctx context.Context, id, status, path, errMsg string, actualMS, durationMS, size int64) error {
	_, err := d.db.ExecContext(ctx, `UPDATE clips SET status=?, path=?, error=?, actual_ms=?, duration_ms=?, size_bytes=? WHERE id=?`,
		status, path, errMsg, actualMS, durationMS, size, id)
	return err
}

func (d *DB) GetClip(ctx context.Context, id string) (*ClipRow, error) {
	row := d.readConn().QueryRowContext(ctx, `SELECT id, recording_id, camera_id, path, status, error, start_ms, end_ms, actual_ms, duration_ms, size_bytes, created_at FROM clips WHERE id=?`, id)
	var c ClipRow
	var created string
	if err := row.Scan(&c.ID, &c.RecordingID, &c.CameraID, &c.Path, &c.Status, &c.Error, &c.StartMS, &c.EndMS, &c.ActualMS, &c.DurationMS, &c.SizeBytes, &created); err != nil {
		return nil, err
	}
	c.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return &c, nil
}

func (d *DB) CreateClipToken(ctx context.Context, t ClipTokenRow) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO clip_tokens (token, clip_id, expires_at, max_downloads, downloads) VALUES (?,?,?,?,0)`,
		t.Token, t.ClipID, t.ExpiresAt.UTC().Format(time.RFC3339Nano), t.MaxDownloads)
	return err
}

var ErrClipTokenInvalid = errors.New("clip token invalid")

// ConsumeClipToken validates expiry/max-downloads and increments the counter
// atomically, returning the clip id.
func (d *DB) ConsumeClipToken(ctx context.Context, token string) (string, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	var clipID, expires string
	var maxDownloads, downloads int
	err = tx.QueryRowContext(ctx, `SELECT clip_id, expires_at, max_downloads, downloads FROM clip_tokens WHERE token=?`, token).Scan(&clipID, &expires, &maxDownloads, &downloads)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrClipTokenInvalid
	}
	if err != nil {
		return "", err
	}
	exp, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || time.Now().After(exp) {
		return "", ErrClipTokenInvalid
	}
	if maxDownloads > 0 && downloads >= maxDownloads {
		return "", ErrClipTokenInvalid
	}
	if _, err := tx.ExecContext(ctx, `UPDATE clip_tokens SET downloads=downloads+1 WHERE token=?`, token); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return clipID, nil
}

// DeleteExpiredClips removes rows (and returns their files) older than TTL.
func (d *DB) DeleteExpiredClips(ctx context.Context, olderThan time.Time) ([]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT path FROM clips WHERE created_at < ?`, olderThan.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err == nil && p != "" {
			paths = append(paths, p)
		}
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM clip_tokens WHERE clip_id IN (SELECT id FROM clips WHERE created_at < ?)`, olderThan.UTC().Format(time.RFC3339Nano)); err != nil {
		return paths, err
	}
	_, err = d.db.ExecContext(ctx, `DELETE FROM clips WHERE created_at < ?`, olderThan.UTC().Format(time.RFC3339Nano))
	return paths, err
}

func (d *DB) PeekClipToken(ctx context.Context, token string) (string, time.Time, int, int, error) {
	var clipID, expires string
	var maxDownloads, downloads int
	err := d.readConn().QueryRowContext(ctx, `SELECT clip_id, expires_at, max_downloads, downloads FROM clip_tokens WHERE token=?`, token).
		Scan(&clipID, &expires, &maxDownloads, &downloads)
	if err != nil {
		return "", time.Time{}, 0, 0, ErrClipTokenInvalid
	}
	exp, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return "", time.Time{}, 0, 0, ErrClipTokenInvalid
	}
	return clipID, exp, maxDownloads, downloads, nil
}
