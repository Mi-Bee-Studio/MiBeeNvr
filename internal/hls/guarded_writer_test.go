package hls

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type muxerFunc func(w http.ResponseWriter, r *http.Request)

func (f muxerFunc) Handle(w http.ResponseWriter, r *http.Request) { f(w, r) }

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestGuardedResponseWriterForwards(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("X-Outer", "1")
	gw := newGuardedResponseWriter(rec)
	gw.Header().Set("Content-Type", "video/mp4")
	gw.WriteHeader(http.StatusTeapot)
	if n, err := gw.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if !gw.abandon() {
		t.Fatal("abandon() = false after a response was written")
	}
	if rec.Code != http.StatusTeapot || rec.Body.String() != "abc" ||
		rec.Header().Get("Content-Type") != "video/mp4" || rec.Header().Get("X-Outer") != "1" {
		t.Fatalf("response not forwarded: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
}

func TestGuardedResponseWriterUnwritten(t *testing.T) {
	rec := httptest.NewRecorder()
	gw := newGuardedResponseWriter(rec)
	gw.Header().Set("Content-Type", "video/mp4")
	if gw.abandon() {
		t.Fatal("abandon() = true without a write")
	}
	if got := rec.Header().Get("Content-Type"); got != "" {
		t.Fatalf("unsent header leaked: %q", got)
	}
}

func TestServeMuxerRecoversPanic(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	_, done := serveMuxer(muxerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }),
		discardLogger(), "cam", httptest.NewRecorder(), r)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("done not closed after panic")
	}
}

// A muxer goroutine that wakes up after its client left must never reach the
// connection. Without the guard the late writes hit net/http's buffers (a data
// race under -race), which is what panicked inside net/http in production.
func TestServeMuxerLateWriteAfterDisconnect(t *testing.T) {
	const clients = 30
	release := make(chan struct{})
	started := make(chan struct{}, clients)
	lateErrs := make(chan error, clients)
	mux := muxerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write(make([]byte, 64<<10))
		lateErrs <- err
	})

	var handlers sync.WaitGroup
	handlers.Add(clients)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer handlers.Done()
		gw, done := serveMuxer(mux, discardLogger(), "cam", w, r)
		select {
		case <-done:
		case <-r.Context().Done():
		}
		gw.abandon()
	}))
	defer srv.Close()

	for range clients {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		<-started
		_ = c.Close()
	}
	handlers.Wait()
	close(release)
	for range clients {
		if err := <-lateErrs; !errors.Is(err, errResponseAbandoned) {
			t.Fatalf("late write error = %v, want errResponseAbandoned", err)
		}
	}
}
