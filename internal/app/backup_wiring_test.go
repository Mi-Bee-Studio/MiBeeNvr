package app

import (
	"path/filepath"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

// TestBackupSchedulerWiring guards #63 scheduled backups: enabled config
// constructs and registers the service; RunFree starts/stops cleanly.
func TestBackupSchedulerWiring(t *testing.T) {
	cfg := &config.Config{}
	cfg.ApplyDefaults()
	cfg.Storage.RootDir = t.TempDir()
	cfg.Storage.DBPath = filepath.Join(cfg.Storage.RootDir, "nvr.db")
	cfg.BackupSchedule.Enabled = true
	cfg.BackupSchedule.Retention = 3
	cfg.BackupSchedule.Interval = "24h"

	configPath := filepath.Join(cfg.Storage.RootDir, "mibee-nvr.yaml")
	a, err := RunFree(cfg, configPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = a.Stop() })

	svcs := a.Services()
	require.Contains(t, svcs, "backup-scheduler")
}
