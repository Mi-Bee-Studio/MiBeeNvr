package hls

import (
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"sync"
)

// errResponseAbandoned is returned to a muxer goroutine that writes after the
// HTTP handler it served has already returned.
var errResponseAbandoned = errors.New("hls: response abandoned")

// guardedResponseWriter decouples gohlslib's handler goroutine from the real
// http.ResponseWriter.
//
// gohlslib waits for segments on a sync.Cond and never looks at the request
// context, so its goroutine can outlive our handler (timeout or client
// disconnect) and write later. Touching an http.ResponseWriter after the
// handler returned is a data race on net/http's pooled buffers: it corrupts
// the bufio.Writer and panics inside net/http itself, in the connection
// goroutine, where no recover of ours can stop it from taking the process
// down. Once abandon has returned, nothing reaches the real writer anymore.
//
// It also records whether anything was written at all: gohlslib no-ops on
// file names it never registered, which used to surface as HTTP 200 with an
// empty body (#772); the caller turns that into a 404.
type guardedResponseWriter struct {
	// header is private to the muxer goroutine and only copied to w when the
	// response starts, so late Header() mutations cannot race with net/http.
	header http.Header

	mu        sync.Mutex
	w         http.ResponseWriter
	wrote     bool
	abandoned bool
}

func newGuardedResponseWriter(w http.ResponseWriter) *guardedResponseWriter {
	return &guardedResponseWriter{w: w, header: w.Header().Clone()}
}

func (g *guardedResponseWriter) Header() http.Header {
	if g.header == nil {
		g.header = http.Header{}
	}
	return g.header
}

func (g *guardedResponseWriter) WriteHeader(code int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.abandoned {
		return
	}
	g.startLocked()
	g.w.WriteHeader(code)
}

func (g *guardedResponseWriter) Write(b []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.abandoned {
		return 0, errResponseAbandoned
	}
	g.startLocked()
	return g.w.Write(b)
}

func (g *guardedResponseWriter) startLocked() {
	if !g.wrote {
		g.wrote = true
		maps.Copy(g.w.Header(), g.header)
	}
}

// abandon detaches the underlying writer, waiting for an in-flight Write, and
// reports whether a response had been started.
func (g *guardedResponseWriter) abandon() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.abandoned = true
	return g.wrote
}

// muxerHandler is the part of gohlslib.Muxer needed to serve a request.
type muxerHandler interface {
	Handle(w http.ResponseWriter, r *http.Request)
}

// serveMuxer runs mux.Handle in a goroutine; done is closed when it finishes.
// The caller must call abandon on the returned writer before returning or
// touching w itself.
func serveMuxer(mux muxerHandler, logger *slog.Logger, cameraID string, w http.ResponseWriter, r *http.Request) (*guardedResponseWriter, <-chan struct{}) {
	gw := newGuardedResponseWriter(w)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if rv := recover(); rv != nil {
				logger.Warn("HLS muxer handler recovered from panic",
					"camera_id", cameraID, "panic", rv)
			}
		}()
		mux.Handle(gw, r)
	}()
	return gw, done
}
