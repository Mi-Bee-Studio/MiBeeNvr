// Package airuntime manages the browser-side ONNX Runtime WASM binary that
// used to be embedded in the server binary (#1220).
//
// The file is ~27 MiB — more than a third of the ARM64 build — while browser
// AI detection is opt-in. The server now ships only the 46 KiB JS glue and
// serves the big .wasm from <data>/ort/ once it has been fetched on demand.
//
// Downloads are pinned to one ORT version and verified by SHA-256, so a
// compromised or misconfigured mirror cannot inject code into the browser.
package airuntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// ORTVersion is the onnxruntime-web release whose glue we embed. Bump it
	// together with web/package.json and the checksum below.
	ORTVersion = "1.30.0"

	// WasmFile is the only runtime asset that is too large to embed.
	WasmFile = "ort-wasm-simd-threaded.jsep.wasm"

	// WasmSize / WasmSHA256 pin the exact bytes served to browsers.
	WasmSize   int64  = 28312028
	WasmSHA256 string = "3ad23231b5bd6d9dda55a7f84606315e0bf35b6750c28ee993c987c54cacab0f"

	// DefaultBaseURL is the public CDN path for the pinned release.
	DefaultBaseURL = "https://cdn.jsdelivr.net/npm/onnxruntime-web@" + ORTVersion + "/dist"
)

// Seams for tests: the expected size/checksum and the HTTP transport.
var (
	expectedSize   = WasmSize
	expectedSHA256 = WasmSHA256
	httpClient     = &http.Client{Timeout: 5 * time.Minute}
)

// Status describes whether the runtime asset is present on disk.
type Status struct {
	Installed     bool   `json:"installed"`
	File          string `json:"file"`
	Bytes         int64  `json:"bytes"`
	ExpectedBytes int64  `json:"expected_bytes"`
	Version       string `json:"version"`
	Source        string `json:"source"`
}

// Dir returns the asset directory under the NVR data volume.
func Dir(dataDir string) string { return filepath.Join(dataDir, "ort") }

// Path returns the full path of the pinned wasm file.
func Path(dataDir string) string { return filepath.Join(Dir(dataDir), WasmFile) }

// Check reports the current install state. A missing file is not an error.
func Check(dataDir string) Status {
	st := Status{
		File:          WasmFile,
		ExpectedBytes: WasmSize,
		Version:       ORTVersion,
		Source:        "missing",
	}
	if dataDir == "" {
		return st
	}
	info, err := os.Stat(Path(dataDir))
	if err != nil || !info.Mode().IsRegular() {
		return st
	}
	st.Installed = true
	st.Bytes = info.Size()
	st.Source = "data-dir"
	return st
}

// Fetch downloads the pinned wasm into <dataDir>/ort and verifies its size and
// SHA-256 before installing it. Partial downloads never replace a good file.
func Fetch(ctx context.Context, dataDir, baseURL string) (Status, error) {
	if strings.TrimSpace(dataDir) == "" {
		return Check(dataDir), errors.New("airuntime: data dir is unknown")
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	dir := Dir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Check(dataDir), fmt.Errorf("airuntime: create %s: %w", dir, err)
	}

	url := strings.TrimRight(baseURL, "/") + "/" + WasmFile
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Check(dataDir), fmt.Errorf("airuntime: build request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Check(dataDir), fmt.Errorf("airuntime: download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Check(dataDir), fmt.Errorf("airuntime: download %s: HTTP %d", url, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(dir, "."+WasmFile+".*")
	if err != nil {
		return Check(dataDir), fmt.Errorf("airuntime: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName) // no-op after a successful rename
	}()

	hasher := sha256.New()
	// One byte over the expected size is enough to detect a wrong payload
	// without buffering 27 MiB twice.
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, expectedSize+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		return Check(dataDir), fmt.Errorf("airuntime: write: %w", copyErr)
	}
	if closeErr != nil {
		return Check(dataDir), fmt.Errorf("airuntime: close: %w", closeErr)
	}
	if written != expectedSize {
		return Check(dataDir), fmt.Errorf("airuntime: size mismatch: got %d bytes, want %d", written, expectedSize)
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(got, expectedSHA256) {
		return Check(dataDir), fmt.Errorf("airuntime: checksum mismatch: got %s, want %s", got, expectedSHA256)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return Check(dataDir), fmt.Errorf("airuntime: chmod: %w", err)
	}
	if err := os.Rename(tmpName, Path(dataDir)); err != nil {
		return Check(dataDir), fmt.Errorf("airuntime: install: %w", err)
	}
	return Check(dataDir), nil
}

// BaseURLFromEnv lets offline installs point at a mirror.
func BaseURLFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("NVR_ORT_BASE_URL")); v != "" {
		return v
	}
	return DefaultBaseURL
}
