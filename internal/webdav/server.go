// SPDX-License-Identifier: MIT

package webdav

import (
	"context"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/google/uuid"
	"golang.org/x/net/webdav"
)

var webdavLogger = slogx.Component("webdav")

// Server provides a WebDAV server for browsing and optionally uploading camera recordings.
type Server struct {
	store      *storage.Manager
	pathPrefix string
	authMW     func(http.Handler) http.Handler
	db         *storage.DB
	readWrite  atomic.Bool
	// enabled gates the whole handler (settings PUT hook): disabled answers
	// 404 like an unmounted route. The route itself stays mounted — router
	// mutations are not possible post-boot.
	enabled atomic.Bool
}

// NewServer creates a new WebDAV server.
// store provides the root directory for served files.
// pathPrefix is the URL prefix (e.g. "/dav").
// authMW is an optional authentication middleware; pass nil to skip auth.
// db is the database for registering uploaded recordings; may be nil if readWrite is false.
// readWrite controls whether write operations (PUT, MKCOL, DELETE, etc.) are allowed.
func NewServer(store *storage.Manager, pathPrefix string, authMW func(http.Handler) http.Handler, db *storage.DB, readWrite bool) *Server {
	if pathPrefix == "" {
		pathPrefix = "/dav"
	}
	s := &Server{
		store:      store,
		pathPrefix: pathPrefix,
		authMW:     authMW,
		db:         db,
	}
	s.readWrite.Store(readWrite)
	s.enabled.Store(true)
	return s
}

// SetReadWrite hot-swaps the write-method gate (settings PUT hook) — the
// next request reads it, no restart.
func (s *Server) SetReadWrite(rw bool) {
	s.readWrite.Store(rw)
}

// SetEnabled hot-swaps the whole-handler gate (settings PUT hook). The route
// stays mounted; disabled answers 404 like an unmounted route.
func (s *Server) SetEnabled(on bool) {
	s.enabled.Store(on)
}

// statusCapturingWriter wraps http.ResponseWriter to capture the status code.
type statusCapturingWriter struct {
	http.ResponseWriter
	statusCode int
}

func (w *statusCapturingWriter) WriteHeader(code int) {
	w.statusCode = code
	w.ResponseWriter.WriteHeader(code)
}

// Handler returns an http.Handler that serves WebDAV requests.
// When readWrite is false, only PROPFIND, GET, HEAD, and OPTIONS are allowed.
// When readWrite is true, all WebDAV methods are permitted and PUT uploads
// are automatically registered in the database.
func (s *Server) Handler() http.Handler {
	davHandler := &webdav.Handler{
		Prefix:     s.pathPrefix,
		FileSystem: webdav.Dir(s.store.RootDir()),
		LockSystem: webdav.NewMemLS(),
	}

	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.enabled.Load() {
			http.NotFound(w, r)
			return
		}
		// Enforce path prefix: the cleaned URL path must stay under the configured prefix.
		// This prevents path traversal via path normalization (e.g., /dav/../secret.txt
		// normalizes to /secret.txt which would be outside the /dav prefix but still within
		// the webdav.Dir filesystem root). Without this check, files in rootDir but outside
		// the URL prefix are accessible despite the prefix configuration.
		cleanedPath := path.Clean(r.URL.Path)
		prefix := path.Clean(s.pathPrefix)
		if !strings.HasPrefix(cleanedPath+"/", prefix+"/") {
			http.Error(w, "Forbidden: path outside WebDAV prefix", http.StatusForbidden)
			return
		}

		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, "PROPFIND":
			davHandler.ServeHTTP(w, r)
		case http.MethodPut, "MKCOL", http.MethodDelete, "COPY", "MOVE", "LOCK", "UNLOCK":
			if !s.readWrite.Load() {
				http.Error(w, "Forbidden: read-only WebDAV server", http.StatusForbidden)
				return
			}
			if r.Method == http.MethodPut {
				s.handlePut(w, r, davHandler)
				return
			}
			davHandler.ServeHTTP(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	if s.authMW != nil {
		handler = s.authMW(handler)
	}

	return handler
}

// handlePut processes a PUT request, delegates to the WebDAV handler, and
// registers the uploaded file in the database on success.
func (s *Server) handlePut(w http.ResponseWriter, r *http.Request, davHandler *webdav.Handler) {
	cw := &statusCapturingWriter{ResponseWriter: w, statusCode: http.StatusOK}
	davHandler.ServeHTTP(cw, r)

	if cw.statusCode != http.StatusOK && cw.statusCode != http.StatusCreated && cw.statusCode != http.StatusNoContent {
		return
	}

	if s.db == nil {
		return
	}

	// Extract relative file path from request URL (strip prefix)
	relPath := strings.TrimPrefix(r.URL.Path, s.pathPrefix)
	relPath = strings.TrimPrefix(relPath, "/")
	if relPath == "" {
		return
	}

	// Validate the relative path stays within storage root (defense-in-depth).
	// The prefix enforcement above already ensures the path is under /dav, but
	// this adds an extra layer of protection.
	fullPath, err := storage.ValidatePath(s.store.RootDir(), relPath)
	if err != nil {
		webdavLogger.Warn("path validation failed for uploaded file", "path", relPath, "error", err)
		return
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		webdavLogger.Warn("failed to stat uploaded file", "path", relPath, "error", err)
		return
	}

	// Extract camera name from first path segment
	parts := strings.SplitN(relPath, "/", 3)
	cameraName := parts[0]
	if cameraName == "" {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	cameraID := s.resolveOrCreateCamera(ctx, cameraName)
	if cameraID == "" {
		webdavLogger.Warn("failed to resolve camera for upload", "camera", cameraName, "path", relPath)
		return
	}

	// Determine format from file extension
	format := formatFromExtension(relPath)

	recording := &model.Recording{
		ID:          uuid.New().String(),
		CameraID:    cameraID,
		FilePath:    relPath,
		Format:      format,
		StartedAt:   info.ModTime(),
		EndedAt:     info.ModTime(),
		Duration:    0,
		FileSize:    info.Size(),
		FrameCount:  1,
		MergeStatus: model.MergeStatusPending,
	}

	if err := s.db.InsertRecording(ctx, recording); err != nil {
		webdavLogger.Warn("failed to register uploaded recording", "path", relPath, "error", err)
		return
	}

	webdavLogger.Info(
		"registered uploaded recording",
		"id", recording.ID,
		"camera_id", cameraID,
		"path", relPath,
		"size", info.Size(),
		"format", format,
	)
}

// resolveOrCreateCamera finds an existing camera by name or creates a new one.
func (s *Server) resolveOrCreateCamera(ctx context.Context, name string) string {
	cameras, err := s.db.ListCameras(ctx)
	if err == nil {
		for _, c := range cameras {
			if c.Name == name {
				return c.ID
			}
		}
	}

	id := camera.GenerateCameraID()
	err = s.db.UpsertCamera(ctx, id, name, string(model.ProtoHTTP), string(model.EncJPEG), "", "", "", "", "", "", "")
	if err != nil {
		webdavLogger.Warn("failed to auto-create camera", "id", id, "name", name, "error", err)
		return ""
	}

	webdavLogger.Info("auto-created camera from WebDAV upload", "id", id, "name", name)
	return id
}

// formatFromExtension determines the recording format from a file path extension.
func formatFromExtension(path string) model.Format {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".avi", ".mp4", ".mkv", ".mov", ".ts":
		return model.FormatH264
	case ".jpg", ".jpeg":
		return model.FormatMJPEG
	default:
		return model.FormatH264
	}
}
