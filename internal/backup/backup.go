// Package backup exports and stages a transaction-consistent copy of the
// NVR's configuration and metadata database (#1216).
//
// The database is exported with VACUUM INTO, never by copying the file: the
// live database runs in WAL mode, so a plain copy can miss transactions still
// in the WAL. Recording media is deliberately NOT included — a backup is
// kilobytes to tens of megabytes, not terabytes.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Schema identifies the bundle layout. Bump only on breaking changes.
const Schema = "mibee-backup/1"

// Limits for restore inputs: a metadata DB is ~100 MB today; 2 GiB leaves room
// for years of index growth while bounding a malicious upload.
const (
	MaxDBBytes     int64 = 2 << 30
	MaxConfigBytes int64 = 1 << 20
	MaxManifest    int64 = 1 << 20
)

// FileInfo pins size and content hash of one archive member.
type FileInfo struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest describes a backup bundle.
type Manifest struct {
	Schema          string              `json:"schema"`
	AppVersion      string              `json:"app_version"`
	DBSchemaVersion string              `json:"db_schema_version"`
	CreatedAt       time.Time           `json:"created_at"`
	RecordingRoot   string              `json:"recording_root,omitempty"`
	SecretsIncluded bool                `json:"secrets_included"`
	Files           map[string]FileInfo `json:"files"`
}

// ResolveDataDir guesses the data volume from the config location and the
// Docker env var. Mirrors the runtime's own resolution closely enough for the
// startup restore hook.
func ResolveDataDir(configPath string) string {
	if d := strings.TrimSpace(os.Getenv("NVR_DATA_DIR")); d != "" {
		return d
	}
	if configPath != "" {
		return filepath.Dir(configPath)
	}
	return "/mnt/data/nvr"
}

// ExportTo writes a gzip-compressed tar bundle to w. includeSecrets keeps the
// raw YAML; by default every credential-looking value is replaced with
// "REDACTED" so the bundle is safe to store or hand to support.
func ExportTo(ctx context.Context, w io.Writer, dbPath, cfgPath, appVersion string, includeSecrets bool) (Manifest, error) {
	if dbPath == "" {
		return Manifest{}, fmt.Errorf("backup: database path is empty")
	}
	tmpDB, err := os.CreateTemp("", "mibee-backup-*.db")
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: temp db: %w", err)
	}
	tmpPath := tmpDB.Name()
	if err := tmpDB.Close(); err != nil {
		return Manifest{}, err
	}
	defer os.Remove(tmpPath)
	if err := vacuumInto(ctx, dbPath, tmpPath); err != nil {
		return Manifest{}, err
	}
	dbInfo, err := hashFile(tmpPath)
	if err != nil {
		return Manifest{}, err
	}
	dbSchema, err := readSchemaVersion(tmpPath)
	if err != nil {
		return Manifest{}, err
	}

	var cfgBytes []byte
	if cfgPath != "" {
		raw, err := os.ReadFile(cfgPath)
		if err != nil && !os.IsNotExist(err) {
			return Manifest{}, fmt.Errorf("backup: read config: %w", err)
		}
		cfgBytes = raw
		if !includeSecrets {
			cfgBytes = RedactYAML(cfgBytes)
		}
	}
	cfgInfo := FileInfo{Size: int64(len(cfgBytes))}
	if len(cfgBytes) > 0 {
		sum := sha256.Sum256(cfgBytes)
		cfgInfo.SHA256 = hex.EncodeToString(sum[:])
	}

	manifest := Manifest{
		Schema:          Schema,
		AppVersion:      appVersion,
		DBSchemaVersion: dbSchema,
		CreatedAt:       time.Now().UTC(),
		RecordingRoot:   recordingRoot(cfgBytes),
		SecretsIncluded: includeSecrets,
		Files: map[string]FileInfo{
			"mibee-nvr.db":   dbInfo,
			"mibee-nvr.yaml": cfgInfo,
		},
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, err
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := writeTarBytes(tw, "manifest.json", manifestBytes); err != nil {
		return Manifest{}, err
	}
	if len(cfgBytes) > 0 {
		if err := writeTarBytes(tw, "mibee-nvr.yaml", cfgBytes); err != nil {
			return Manifest{}, err
		}
	}
	if err := writeTarFile(tw, "mibee-nvr.db", tmpPath, dbInfo.Size); err != nil {
		return Manifest{}, err
	}
	if err := tw.Close(); err != nil {
		return Manifest{}, err
	}
	if err := gz.Close(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// RedactYAML replaces credential-looking values, preserving indentation and
// the document structure so the restored config still parses (with placeholders
// that force the operator to re-enter secrets).
var yamlSecretKey = regexp.MustCompile(`(?i)^(\s*[A-Za-z0-9_.-]*(password|passwd|secret|token|api_key|apikey|private_key)[A-Za-z0-9_.-]*\s*:)\s*.*$`)

func RedactYAML(in []byte) []byte {
	lines := strings.Split(string(in), "\n")
	for i, line := range lines {
		if yamlSecretKey.MatchString(line) {
			lines[i] = yamlSecretKey.ReplaceAllString(line, `${1} "REDACTED"`)
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func recordingRoot(cfg []byte) string {
	if len(cfg) == 0 {
		return ""
	}
	re := regexp.MustCompile(`(?m)^\s*root_dir:\s*"?([^"\n#]+)"?`)
	m := re.FindSubmatch(cfg)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}

func vacuumInto(ctx context.Context, dbPath, outPath string) error {
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(15000)")
	if err != nil {
		return fmt.Errorf("backup: open db: %w", err)
	}
	defer db.Close()
	quoted := strings.ReplaceAll(outPath, "'", "''")
	if _, err := db.ExecContext(ctx, "VACUUM INTO '"+quoted+"'"); err != nil {
		return fmt.Errorf("backup: vacuum into: %w", err)
	}
	return nil
}

func readSchemaVersion(dbPath string) (string, error) {
	db, err := sql.Open("sqlite", dbPath+"?mode=ro")
	if err != nil {
		return "", fmt.Errorf("backup: open snapshot: %w", err)
	}
	defer db.Close()
	var v string
	err = db.QueryRow("SELECT value FROM schema_meta WHERE key='schema_version'").Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("backup: read schema version: %w", err)
	}
	return v, nil
}

func hashFile(path string) (FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return FileInfo{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return FileInfo{}, err
	}
	return FileInfo{Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

func writeTarBytes(tw *tar.Writer, name string, data []byte) error {
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: time.Now()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func writeTarFile(tw *tar.Writer, name, path string, size int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: size, ModTime: time.Now()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// ParseSchemaVersion converts the manifest's schema string for comparisons.
func ParseSchemaVersion(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}
