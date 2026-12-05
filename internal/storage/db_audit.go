package storage

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// AuditEntry is one append-only record of a mutating request (#1223).
type AuditEntry struct {
	ID     int64     `json:"id"`
	TS     time.Time `json:"ts"`
	Actor  string    `json:"actor"`
	Role   string    `json:"role"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	Result string    `json:"result"`
	IP     string    `json:"ip"`
	Detail string    `json:"detail,omitempty"`
}

// AuditFilter selects entries for the admin API. Zero fields mean "any".
type AuditFilter struct {
	From   time.Time
	To     time.Time
	Actor  string
	Action string
	Result string // exact match ("success" / "denied"); empty = any
	Limit  int
}

// InsertAuditEntries writes a batch in one transaction. The audit logger calls
// this from its own goroutine, never from a request path.
func (d *DB) InsertAuditEntries(ctx context.Context, entries []AuditEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("audit insert begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO audit_log(ts, actor, role, action, target, result, ip, detail) VALUES(?,?,?,?,?,?,?,?)")
	if err != nil {
		return fmt.Errorf("audit insert prepare: %w", err)
	}
	defer stmt.Close()
	for _, e := range entries {
		ts := e.TS
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		if _, err := stmt.ExecContext(ctx, ts.UTC().Format("2006-01-02 15:04:05.999999999"), e.Actor, e.Role, e.Action, e.Target, e.Result, e.IP, e.Detail); err != nil {
			return fmt.Errorf("audit insert: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("audit insert commit: %w", err)
	}
	return nil
}

// ListAuditEntries returns newest-first entries matching the filter.
func (d *DB) ListAuditEntries(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	where := []string{"1=1"}
	args := []any{}
	if !f.From.IsZero() {
		where = append(where, "ts >= ?")
		args = append(args, f.From.UTC().Format("2006-01-02 15:04:05.999999999"))
	}
	if !f.To.IsZero() {
		where = append(where, "ts <= ?")
		args = append(args, f.To.UTC().Format("2006-01-02 15:04:05.999999999"))
	}
	if f.Actor != "" {
		where = append(where, "actor = ?")
		args = append(args, f.Actor)
	}
	if f.Action != "" {
		where = append(where, "action LIKE ?")
		args = append(args, f.Action+"%")
	}
	if f.Result != "" {
		where = append(where, "result = ?")
		args = append(args, f.Result)
	}
	limit := f.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	args = append(args, limit)
	q := "SELECT id, ts, actor, role, action, target, result, ip, detail FROM audit_log WHERE " +
		strings.Join(where, " AND ") + " ORDER BY id DESC LIMIT ?"
	rows, err := d.readConn().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("audit list: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var ts string
		if err := rows.Scan(&e.ID, &ts, &e.Actor, &e.Role, &e.Action, &e.Target, &e.Result, &e.IP, &e.Detail); err != nil {
			return nil, fmt.Errorf("audit scan: %w", err)
		}
		if t, perr := parseTime(ts); perr == nil {
			e.TS = t
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteAuditBefore prunes entries older than t (retention sweep).
func (d *DB) DeleteAuditBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := d.db.ExecContext(ctx, "DELETE FROM audit_log WHERE ts < ?", t.UTC().Format("2006-01-02 15:04:05.999999999"))
	if err != nil {
		return 0, fmt.Errorf("audit prune: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// CountAuditEntries is used by tests and status reporting.
func (d *DB) CountAuditEntries(ctx context.Context) (int64, error) {
	var n int64
	err := d.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_log").Scan(&n)
	return n, err
}
