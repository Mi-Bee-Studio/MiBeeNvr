package config

import (
	"fmt"
	"time"
)

// BackupScheduleConfig configures automatic periodic metadata/config backups
// (#63). Disabled by default — manual export/restore via the Web UI remains
// the default workflow.
type BackupScheduleConfig struct {
	Enabled        bool   `yaml:"enabled"`
	Interval       string `yaml:"interval"`        // Go duration, default "24h"; min 1h
	Directory      string `yaml:"directory"`       // local destination; default "<data_dir>/backup/scheduled"
	Retention      int    `yaml:"retention"`       // number of bundles to keep, default 7
	IncludeSecrets bool   `yaml:"include_secrets"` // default false (credentials redacted)
	S3Prefix       string `yaml:"s3_prefix"`       // optional S3 key prefix (requires storage.remote)
}

func (c *BackupScheduleConfig) ApplyDefaults() {
	if c.Interval == "" {
		c.Interval = "24h"
	}
	if c.Retention <= 0 {
		c.Retention = 7
	}
}

// IntervalDuration parses and validates the backup cadence.
func (c BackupScheduleConfig) IntervalDuration() (time.Duration, error) {
	d, err := time.ParseDuration(c.Interval)
	if err != nil {
		return 0, fmt.Errorf("backup_schedule.interval: %w", err)
	}
	if d < time.Hour {
		return 0, fmt.Errorf("backup_schedule.interval must be >= 1h (got %s)", c.Interval)
	}
	return d, nil
}
