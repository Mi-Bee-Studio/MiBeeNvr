package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var lf = string(rune(10))

func yamlBytes(lines ...string) []byte { return []byte(strings.Join(lines, lf)) }

func setupDB(t *testing.T, dir string) *storage.DB {
	t.Helper()
	db, err := storage.New(filepath.Join(dir, "mibee-nvr.db"))
	require.NoError(t, err)
	require.NoError(t, db.Init(context.Background()))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertRecording(t *testing.T, db *storage.DB, id string) {
	t.Helper()
	now := time.Now().UTC()
	require.NoError(t, db.InsertRecording(context.Background(), &model.Recording{
		ID:        id,
		CameraID:  "cam-test",
		FilePath:  "/mnt/data/nvr/cam-test/" + id + ".mp4",
		Format:    model.FormatH264,
		StartedAt: now.Add(-time.Minute),
		EndedAt:   now,
		Duration:  60,
		FileSize:  1024,
	}))
}

func extractBundle(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	dir := t.TempDir()
	files, err := extract(bytes.NewReader(raw), dir)
	require.NoError(t, err)
	return files
}

func bundleBytes(t *testing.T, m Manifest, yaml, db []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, writeTarBytes(tw, "manifest.json", raw))
	if yaml != nil {
		require.NoError(t, writeTarBytes(tw, "mibee-nvr.yaml", yaml))
	}
	require.NoError(t, writeTarBytes(tw, "mibee-nvr.db", db))
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

// TestExportIncludesUncheckpointedWAL is the core regression: a row that only
// exists in the WAL must still be in the exported snapshot.
func TestExportIncludesUncheckpointedWAL(t *testing.T) {
	dir := t.TempDir()
	db := setupDB(t, dir)
	insertRecording(t, db, "rec-wal")

	wal, err := os.Stat(db.Path() + "-wal")
	require.NoError(t, err)
	require.Positive(t, wal.Size(), "the inserted row must still be in the WAL for this test to mean anything")

	cfgPath := filepath.Join(dir, "mibee-nvr.yaml")
	require.NoError(t, os.WriteFile(cfgPath, yamlBytes(
		"auth:",
		"  password_hash: bcrypt-secret",
		"storage:",
		"  root_dir: /mnt/data/nvr",
	), 0o600))

	var buf bytes.Buffer
	manifest, err := ExportTo(context.Background(), &buf, db.Path(), cfgPath, "test-version", false)
	require.NoError(t, err)
	assert.Equal(t, Schema, manifest.Schema)
	assert.False(t, manifest.SecretsIncluded)
	assert.Equal(t, "/mnt/data/nvr", manifest.RecordingRoot)
	require.NotEmpty(t, manifest.DBSchemaVersion)

	files := extractBundle(t, buf.Bytes())
	require.Contains(t, files, "mibee-nvr.db")
	require.Contains(t, files, "mibee-nvr.yaml")

	snapshot, err := sql.Open("sqlite", files["mibee-nvr.db"]+"?mode=ro")
	require.NoError(t, err)
	defer snapshot.Close()
	var n int
	require.NoError(t, snapshot.QueryRow("SELECT COUNT(*) FROM recordings WHERE id='rec-wal'").Scan(&n))
	assert.Equal(t, 1, n, "VACUUM INTO must include WAL-resident rows")

	yaml, err := os.ReadFile(files["mibee-nvr.yaml"])
	require.NoError(t, err)
	assert.NotContains(t, string(yaml), "bcrypt-secret")
	assert.Contains(t, string(yaml), "REDACTED")
}

func TestExportIncludeSecrets(t *testing.T) {
	dir := t.TempDir()
	db := setupDB(t, dir)
	insertRecording(t, db, "rec-plain")
	cfgPath := filepath.Join(dir, "mibee-nvr.yaml")
	require.NoError(t, os.WriteFile(cfgPath, yamlBytes("auth:", "  password_hash: bcrypt-secret"), 0o600))

	var buf bytes.Buffer
	_, err := ExportTo(context.Background(), &buf, db.Path(), cfgPath, "v", true)
	require.NoError(t, err)
	files := extractBundle(t, buf.Bytes())
	yaml, err := os.ReadFile(files["mibee-nvr.yaml"])
	require.NoError(t, err)
	assert.Contains(t, string(yaml), "bcrypt-secret")
}

func TestStageThenApplyRestoresDatabase(t *testing.T) {
	dir := t.TempDir()
	db := setupDB(t, dir)
	insertRecording(t, db, "rec-restore")
	cfgPath := filepath.Join(dir, "mibee-nvr.yaml")
	require.NoError(t, os.WriteFile(cfgPath, yamlBytes("storage:", "  root_dir: /data"), 0o600))

	var buf bytes.Buffer
	_, err := ExportTo(context.Background(), &buf, db.Path(), cfgPath, "v", false)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	dbPath := filepath.Join(dir, "mibee-nvr.db")
	_, err = Stage(context.Background(), bytes.NewReader(buf.Bytes()), dir, dbPath, cfgPath, storage.CurrentSchemaVersion())
	require.NoError(t, err)
	applied, err := ApplyPending(dir, dbPath, cfgPath)
	require.NoError(t, err)
	assert.True(t, applied)

	restored, err := storage.New(dbPath)
	require.NoError(t, err)
	defer restored.Close()
	var n int
	require.NoError(t, restored.DB().QueryRow("SELECT COUNT(*) FROM recordings WHERE id='rec-restore'").Scan(&n))
	assert.Equal(t, 1, n)

	entries, err := os.ReadDir(filepath.Join(dir, "backup"))
	require.NoError(t, err)
	assert.NotEmpty(t, entries, "a pre-restore snapshot must be kept")
}

func TestStageRejectsChecksumMismatch(t *testing.T) {
	dir := t.TempDir()
	db := setupDB(t, dir)
	insertRecording(t, db, "rec-bad")
	var buf bytes.Buffer
	_, err := ExportTo(context.Background(), &buf, db.Path(), "", "v", false)
	require.NoError(t, err)

	files := extractBundle(t, buf.Bytes())
	rawDB, err := os.ReadFile(files["mibee-nvr.db"])
	require.NoError(t, err)
	bad := Manifest{Schema: Schema, DBSchemaVersion: strconv.Itoa(storage.CurrentSchemaVersion()), Files: map[string]FileInfo{
		"mibee-nvr.db": {Size: int64(len(rawDB)), SHA256: "deadbeef"},
	}}
	_, err = Stage(context.Background(), bytes.NewReader(bundleBytes(t, bad, nil, rawDB)), dir, filepath.Join(dir, "mibee-nvr.db"), filepath.Join(dir, "mibee-nvr.yaml"), storage.CurrentSchemaVersion())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "checksum")
}

func TestStageRejectsNewerSchema(t *testing.T) {
	dir := t.TempDir()
	db := setupDB(t, dir)
	insertRecording(t, db, "rec-new")
	var buf bytes.Buffer
	_, err := ExportTo(context.Background(), &buf, db.Path(), "", "v", false)
	require.NoError(t, err)
	files := extractBundle(t, buf.Bytes())
	rawDB, err := os.ReadFile(files["mibee-nvr.db"])
	require.NoError(t, err)
	sum, err := hashFile(files["mibee-nvr.db"])
	require.NoError(t, err)
	bad := Manifest{Schema: Schema, DBSchemaVersion: "9999", Files: map[string]FileInfo{"mibee-nvr.db": sum}}
	_, err = Stage(context.Background(), bytes.NewReader(bundleBytes(t, bad, nil, rawDB)), dir, filepath.Join(dir, "mibee-nvr.db"), "", storage.CurrentSchemaVersion())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "newer")
}

func TestApplyPendingRemovesStaleWAL(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mibee-nvr.db")
	cfgPath := filepath.Join(dir, "mibee-nvr.yaml")
	require.NoError(t, os.WriteFile(dbPath, []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(dbPath+"-wal", []byte("stale wal"), 0o600))
	require.NoError(t, os.WriteFile(dbPath+".restore-pending", []byte("new"), 0o600))
	require.NoError(t, os.WriteFile(cfgPath+".restore-pending", yamlBytes("cfg: 1"), 0o600))

	applied, err := ApplyPending(dir, dbPath, cfgPath)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.NoFileExists(t, dbPath+"-wal")
	raw, err := os.ReadFile(dbPath)
	require.NoError(t, err)
	assert.Equal(t, "new", string(raw))
}

func TestRedactYAML(t *testing.T) {
	in := yamlBytes(
		"auth:",
		"  username: admin",
		"  password_hash: abc",
		"notify:",
		"  token: xyz",
		"storage:",
		"  root_dir: /data",
	)
	out := string(RedactYAML(in))
	assert.NotContains(t, out, "abc")
	assert.NotContains(t, out, "xyz")
	assert.Contains(t, out, "username: admin")
	assert.Contains(t, out, "root_dir: /data")
}

func TestStageSkipsRedactedConfig(t *testing.T) {
	dir := t.TempDir()
	db := setupDB(t, dir)
	insertRecording(t, db, "rec-redacted")
	cfgPath := filepath.Join(dir, "mibee-nvr.yaml")
	original := yamlBytes("auth:", "  password_hash: bcrypt-secret", "storage:", "  root_dir: /data")
	require.NoError(t, os.WriteFile(cfgPath, original, 0o600))

	var buf bytes.Buffer
	_, err := ExportTo(context.Background(), &buf, db.Path(), cfgPath, "v", false)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	dbPath := filepath.Join(dir, "mibee-nvr.db")
	result, err := Stage(context.Background(), bytes.NewReader(buf.Bytes()), dir, dbPath, cfgPath, storage.CurrentSchemaVersion())
	require.NoError(t, err)
	assert.True(t, result.ConfigSkipped, "a redacted bundle must not install its config")
	assert.NoFileExists(t, cfgPath+".restore-pending")

	applied, err := ApplyPending(dir, dbPath, cfgPath)
	require.NoError(t, err)
	assert.True(t, applied)
	cfgNow, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	assert.Equal(t, string(original), string(cfgNow), "the live config must be preserved")
}
