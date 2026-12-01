// Package audit records mutating requests without ever blocking them (#1223).
//
// Requests hand entries to a bounded channel; a single goroutine batches them
// into SQLite. When the channel is full the entry is dropped and counted —
// auditing is important, but it must never slow down or fail the operation it
// observes. Retention is enforced by the same goroutine once an hour.
package audit

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/authctx"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// DefaultRetention matches the default recording retention horizon.
const DefaultRetention = 30 * 24 * time.Hour

// Logger is the async audit writer.
type Logger struct {
	db        *storage.DB
	ch        chan storage.AuditEntry
	dropped   atomic.Uint64
	written   atomic.Uint64
	retention time.Duration

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// New starts the writer goroutine. Call Stop on shutdown (tests must).
func New(db *storage.DB, retention time.Duration) *Logger {
	if retention <= 0 {
		retention = DefaultRetention
	}
	l := &Logger{
		db:        db,
		ch:        make(chan storage.AuditEntry, 1024),
		retention: retention,
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	go l.run()
	return l
}

// Record enqueues an entry. Never blocks.
func (l *Logger) Record(e storage.AuditEntry) {
	if l == nil {
		return
	}
	select {
	case l.ch <- e:
	default:
		l.dropped.Add(1)
	}
}

// Dropped / Written expose counters for metrics and tests.
func (l *Logger) Dropped() uint64 { return l.dropped.Load() }
func (l *Logger) Written() uint64 { return l.written.Load() }

// Stop flushes what is queued and ends the goroutine.
func (l *Logger) Stop() {
	if l == nil {
		return
	}
	l.stopOnce.Do(func() {
		close(l.stopCh)
		<-l.doneCh
	})
}

func (l *Logger) run() {
	defer close(l.doneCh)
	batch := make([]storage.AuditEntry, 0, 64)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := l.db.InsertAuditEntries(ctx, batch)
		cancel()
		if err == nil {
			l.written.Add(uint64(len(batch)))
		}
		batch = batch[:0]
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		select {
		case e := <-l.ch:
			batch = append(batch, e)
			if len(batch) >= cap(batch) {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-prune.C:
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = l.db.DeleteAuditBefore(ctx, time.Now().Add(-l.retention))
			cancel()
		case <-l.stopCh:
			for {
				select {
				case e := <-l.ch:
					batch = append(batch, e)
				default:
					flush()
					return
				}
			}
		}
	}
}

// statusRecorder captures the status code for the audit line.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Middleware records every mutating request after it completes. Query strings
// are deliberately NOT stored: stream URLs carry session tokens.
func (l *Logger) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		rec := &statusRecorder{ResponseWriter: w}
		holder := &authctx.Holder{}
		next.ServeHTTP(rec, r.WithContext(authctx.WithHolder(r.Context(), holder)))
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		actor := "anonymous"
		if u, _, ok := r.BasicAuth(); ok && u != "" {
			actor = u
		} else if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			actor = "session"
		}
		role := "anonymous"
		if holder.Username != "" {
			actor = holder.Username
		}
		if holder.Role != "" {
			role = holder.Role
		}
		result := "success"
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			result = "denied"
		case status >= 400:
			result = "error"
		}
		host := r.RemoteAddr
		if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			host = h
		}
		l.Record(storage.AuditEntry{
			TS:     time.Now().UTC(),
			Actor:  actor,
			Role:   role,
			Action: r.Method,
			Target: r.URL.Path,
			Result: result,
			IP:     host,
		})
	})
}
