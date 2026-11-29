package storage

// ui_state.go — generic per-key UI document store (#1207).
//
// The surveillance wall keeps its layout in localStorage by default; when the
// operator opts into NVR persistence the same JSON document is written here so
// every browser on the device shares one layout. Rows are opaque to storage:
// validation lives at the API boundary, this layer only guarantees
// one-row-per-key and a write timestamp.
//
// Last-write-wins is intentional — there is no revision/ETag machinery.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// GetUIState reads one document. found=false means the key was never written
// (a normal empty state, not an error); updatedAt is zero in that case.
func (d *DB) GetUIState(ctx context.Context, key string) (value string, updatedAt time.Time, found bool, err error) {
	defer d.observeQuery("GetUIState", time.Now())

	var raw string
	err = d.readConn().QueryRowContext(ctx,
		"SELECT value, updated_at FROM ui_state WHERE key = ?", key).Scan(&value, &raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", time.Time{}, false, nil
		}
		return "", time.Time{}, false, err
	}
	ts, err := parseTime(raw)
	if err != nil {
		return "", time.Time{}, false, err
	}
	return value, ts, true, nil
}

// SetUIState upserts one document and returns the write instant (UTC) that was
// stored alongside it.
func (d *DB) SetUIState(ctx context.Context, key, value string) (time.Time, error) {
	defer d.observeQuery("SetUIState", time.Now())

	now := time.Now().UTC()
	_, err := d.db.ExecContext(ctx,
		"INSERT INTO ui_state (key, value, updated_at) VALUES (?, ?, ?) "+
			"ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at",
		key, value, timeToDB(now))
	if err != nil {
		return time.Time{}, err
	}
	return now, nil
}

// DeleteUIState removes one document. Deleting a missing key is a no-op.
func (d *DB) DeleteUIState(ctx context.Context, key string) error {
	defer d.observeQuery("DeleteUIState", time.Now())

	_, err := d.db.ExecContext(ctx, "DELETE FROM ui_state WHERE key = ?", key)
	return err
}
