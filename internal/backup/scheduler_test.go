package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/iobudget"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/objectstore"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

type fakeBudget struct {
	mu       sync.Mutex
	consumer string
	bytes    int64
	calls    int
	err      error
}

func (f *fakeBudget) Wait(_ context.Context, consumer string, n int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.consumer = consumer
	f.bytes = n
	return f.err
}

type fakeStore struct {
	mu    sync.Mutex
	keys  []string
	sizes []int64
}

func (f *fakeStore) Put(_ context.Context, key string, body io.Reader, size int64) (string, error) {
	b, err := io.ReadAll(body)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	f.sizes = append(f.sizes, int64(len(b)))
	return "etag", nil
}

func (f *fakeStore) Head(_ context.Context, _ string) (objectstore.ObjectInfo, error) {
	return objectstore.ObjectInfo{}, errors.New("not implemented")
}

func (f *fakeStore) GetRange(_ context.Context, _ string, _, _ int64) (io.ReadCloser, objectstore.ObjectInfo, error) {
	return nil, objectstore.ObjectInfo{}, errors.New("not implemented")
}

func makeBackupFixture(t *testing.T) (dbPath, cfgPath string) {
	t.Helper()
	dir := t.TempDir()
	dbPath = filepath.Join(dir, "nvr.db")
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE schema_meta(key TEXT PRIMARY KEY, value TEXT); INSERT INTO schema_meta(key,value) VALUES('schema_version','50'); CREATE TABLE recordings(id TEXT); INSERT INTO recordings(id) VALUES('rec-1');`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	cfgPath = filepath.Join(dir, "mibee-nvr.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("storage:\n  root_dir: /tmp/nvr\nauth:\n  password_hash: secret\n"), 0o600))
	return dbPath, cfgPath
}

func readBundleFile(t *testing.T, path, name string) []byte {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if h.Name == name {
			b, err := io.ReadAll(tr)
			require.NoError(t, err)
			return b
		}
	}
	t.Fatalf("%s not found in %s", name, path)
	return nil
}

func readBundleManifest(t *testing.T, path string) Manifest {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if h.Name == "manifest.json" {
			b, err := io.ReadAll(tr)
			require.NoError(t, err)
			var m Manifest
			require.NoError(t, json.Unmarshal(b, &m))
			return m
		}
	}
	t.Fatal("manifest.json not found")
	return Manifest{}
}

func TestBackupScheduleConfigDefaultsAndValidation(t *testing.T) {
	var cfg config.Config
	cfg.ApplyDefaults()
	require.Equal(t, "24h", cfg.BackupSchedule.Interval)
	require.Equal(t, 7, cfg.BackupSchedule.Retention)
	require.False(t, cfg.BackupSchedule.Enabled)
	require.False(t, cfg.BackupSchedule.IncludeSecrets)

	cfg.BackupSchedule.Interval = "30m"
	_, err := cfg.BackupSchedule.IntervalDuration()
	require.Error(t, err)
	cfg.BackupSchedule.Interval = "168h"
	d, err := cfg.BackupSchedule.IntervalDuration()
	require.NoError(t, err)
	require.Equal(t, 7*24*time.Hour, d)
}

func TestSchedulerRunOnceExportRetentionAndBudget(t *testing.T) {
	dbPath, cfgPath := makeBackupFixture(t)
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	budget := &fakeBudget{}
	s, err := NewScheduler(Options{
		Config: config.BackupScheduleConfig{Enabled: true, Interval: "24h", Retention: 2},
		DBPath: dbPath, ConfigPath: cfgPath, AppVersion: "test",
		IOBudget: budget,
		Now:      func() time.Time { return now },
	})
	require.NoError(t, err)
	require.Equal(t, filepath.Join(ResolveDataDir(cfgPath), "backup", "scheduled"), s.ResolveDir())

	ctx := context.Background()
	for i := range 3 {
		now = now.Add(24 * time.Hour)
		res, err := s.RunOnce(ctx)
		require.NoError(t, err)
		require.Greater(t, res.Size, int64(0))
		require.Equal(t, "50", res.Manifest.DBSchemaVersion)
		require.False(t, res.Manifest.SecretsIncluded)
		// Default bundle redacts yaml credentials.
		require.NotContains(t, string(readBundleFile(t, res.Path, "mibee-nvr.yaml")), "password_hash: secret")
		_ = i
	}
	require.Equal(t, 3, budget.calls)
	require.Equal(t, iobudget.ConsumerBackup, budget.consumer)
	require.Greater(t, budget.bytes, int64(0))

	entries, err := os.ReadDir(s.ResolveDir())
	require.NoError(t, err)
	require.Len(t, entries, 2, "retention must keep at most 2 bundles")
	st := s.Status()
	require.True(t, st.Enabled)
	require.Equal(t, 2, st.Retention)
	require.Equal(t, "24h", st.Interval)
	require.Empty(t, st.LastError)
	require.NotNil(t, st.LastRunAt)
	require.Greater(t, st.LastSize, int64(0))
	// Oldest (day 21) pruned, days 22/23 kept.
	m := readBundleManifest(t, filepath.Join(s.ResolveDir(), "mibee-backup-20261223-010000.tar.gz"))
	require.Equal(t, Schema, m.Schema)
}

func TestSchedulerReconfigureAndS3Upload(t *testing.T) {
	dbPath, cfgPath := makeBackupFixture(t)
	store := &fakeStore{}
	s, err := NewScheduler(Options{
		Config: config.BackupScheduleConfig{Enabled: true, Interval: "24h", Retention: 3, S3Prefix: "nvr/backups"},
		DBPath: dbPath, ConfigPath: cfgPath, AppVersion: "test",
		Store: store,
	})
	require.NoError(t, err)
	require.NoError(t, s.Reconfigure(config.BackupScheduleConfig{
		Enabled: true, Interval: "168h", Retention: 5, IncludeSecrets: true, S3Prefix: "nvr/backups",
	}))
	st := s.Status()
	require.Equal(t, "168h", st.Interval)
	require.Equal(t, 5, st.Retention)
	require.True(t, st.IncludeSecrets)

	res, err := s.RunOnce(context.Background())
	require.NoError(t, err)
	require.Len(t, store.keys, 1)
	require.True(t, strings.HasPrefix(store.keys[0], "nvr/backups/mibee-backup-"))
	require.Equal(t, res.Size, store.sizes[0])
	// include_secrets=1 keeps plaintext config in bundle.
	require.Contains(t, string(readBundleFile(t, res.Path, "mibee-nvr.yaml")), "password_hash: secret")
}

func TestSchedulerDisabledRunReturns(t *testing.T) {
	dbPath, cfgPath := makeBackupFixture(t)
	s, err := NewScheduler(Options{
		Config: config.BackupScheduleConfig{Enabled: false},
		DBPath: dbPath, ConfigPath: cfgPath,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	s.Run(ctx) // must return immediately without exporting
	entries, err := os.ReadDir(s.ResolveDir())
	require.True(t, os.IsNotExist(err) || len(entries) == 0)
}
