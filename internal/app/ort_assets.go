package app

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// serveOrtAsset serves browser AI-runtime files from the data directory, with
// the embedded SPA tree as fallback (#1220). The big .wasm is no longer
// embedded, so a fresh install answers 404 here until it is fetched on demand;
// the small .mjs glue stays embedded and is handled by the static file server.
func serveOrtAsset(w http.ResponseWriter, r *http.Request, dataRoot, urlPath string) bool {
	if dataRoot == "" || !strings.HasPrefix(urlPath, "/ort/") {
		return false
	}
	name := path.Base(urlPath)
	if name == "." || name == "/" || name == "" || strings.Contains(name, "..") {
		return false
	}
	if !strings.HasSuffix(name, ".wasm") && !strings.HasSuffix(name, ".mjs") {
		return false
	}
	f, err := os.Open(filepath.Join(dataRoot, "ort", name))
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	switch {
	case strings.HasSuffix(name, ".wasm"):
		w.Header().Set("Content-Type", "application/wasm")
	case strings.HasSuffix(name, ".mjs"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, name, st.ModTime(), f)
	return true
}
