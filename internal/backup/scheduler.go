package backup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/iobudget"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/objectstore"
)

const bundleNamePrefix = "mibee-backup-"

// Options configures a scheduled backup runner.
type Options struct {
	Config     config.BackupScheduleConfig
	DBPath     string
	ConfigPath string
	AppVersion string
	DataDir    string // optional override for ResolveDataDir
	IOBudget   iobudget.Limiter
	Store      objectstore.Store // optional S3 destination (Config.S3Prefix)
	Logger     *slog.Logger
	Now        func() time.Time // injectable for deterministic tests
}

// Status is the observable state of the backup scheduler.
type Status struct {
	Enabled        bool       `json:"enabled"`
	Interval       string     `json:"interval"`
	Directory      string     `json:"directory"`
	Retention      int        `json:"retention"`
	IncludeSecrets bool       `json:"include_secrets"`
	S3Prefix       string     `json:"s3_prefix"`
	LastRunAt      *time.Time `json:"last_run_at,omitempty"`
	LastPath       string     `json:"last_path,omitempty"`
	LastSize       int64      `json:"last_size,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	NextRunAt      *time.Time `json:"next_run_at,omitempty"`
}

// RunResult describes one completed scheduled backup.
type RunResult struct {
	Path     string
	Size     int64
	Manifest Manifest
}

// Scheduler periodically exports transaction-consistent backup bundles and
// prunes old ones (#63). It is paced by the shared I/O budget so VACUUM INTO
// cannot starve foreground recording writes.
type Scheduler struct {
	mu       sync.Mutex
	running  bool
	opts     Options
	interval time.Duration
	dir      string
	log      *slog.Logger
	now      func() time.Time
	status   Status
}

func NewScheduler(opts Options) (*Scheduler, error) {
	var interval time.Duration
	if opts.Config.Enabled {
		var err error
		interval, err = opts.Config.IntervalDuration()
		if err != nil {
			return nil, err
		}
		if opts.Config.Retention <= 0 {
			return nil, fmt.Errorf("backup_schedule.retention must be > 0")
		}
	}
	dir := opts.Config.Directory
	if dir == "" {
		dataDir := opts.DataDir
		if dataDir == "" {
			dataDir = ResolveDataDir(opts.ConfigPath)
		}
		dir = filepath.Join(dataDir, "backup", "scheduled")
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Scheduler{
		opts:     opts,
		interval: interval,
		dir:      dir,
		log:      log,
		now:      now,
		status:   statusFromConfig(opts.Config, dir),
	}, nil
}

// StatusFromConfig builds the observable status for a disabled/unstarted
// schedule (no scheduler instance is constructed when disabled).
func StatusFromConfig(cfg config.BackupScheduleConfig) Status {
	return statusFromConfig(cfg, cfg.Directory)
}

func statusFromConfig(cfg config.BackupScheduleConfig, dir string) Status {
	return Status{
		Enabled:        cfg.Enabled,
		Interval:       cfg.Interval,
		Directory:      dir,
		Retention:      cfg.Retention,
		IncludeSecrets: cfg.IncludeSecrets,
		S3Prefix:       cfg.S3Prefix,
	}
}

// Status returns a snapshot of the scheduler's configuration and last run.
func (s *Scheduler) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Reconfigure applies updated backup schedule settings at runtime.
func (s *Scheduler) Reconfigure(cfg config.BackupScheduleConfig) error {
	interval, err := cfg.IntervalDuration()
	if err != nil {
		return err
	}
	if cfg.Retention <= 0 {
		return fmt.Errorf("backup_schedule.retention must be > 0")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opts.Config = cfg
	s.interval = interval
	if cfg.Directory != "" {
		s.dir = cfg.Directory
	}
	s.status = statusFromConfig(cfg, s.dir)
	return nil
}

// Run blocks until ctx is cancelled, exporting one bundle per interval. It is a
// no-op when the schedule is disabled. The first export happens after one full
// interval so startup I/O is never spiked.
func (s *Scheduler) Run(ctx context.Context) {
	s.mu.Lock()
	enabled := s.opts.Config.Enabled
	interval := s.interval
	s.mu.Unlock()
	if !enabled || interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	s.setNextRun(s.now().Add(interval))
	for {
		select {
		case <-ctx.Done():
			s.setNextRun(time.Time{})
			return
		case <-t.C:
			if _, err := s.RunOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
				s.log.Warn("scheduled backup failed", "error", err)
			}
			s.setNextRun(s.now().Add(interval))
		}
	}
}

func (s *Scheduler) setNextRun(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.IsZero() {
		s.status.NextRunAt = nil
	} else {
		v := t
		s.status.NextRunAt = &v
	}
}

// RunOnce executes one backup immediately (also used by tests and manual
// trigger hooks). Concurrent calls return an error instead of overlapping.
func (s *Scheduler) RunOnce(ctx context.Context) (RunResult, error) {
	if !s.mu.TryLock() {
		return RunResult{}, errors.New("scheduled backup already in progress")
	}
	defer s.mu.Unlock()
	if s.running {
		return RunResult{}, errors.New("scheduled backup already in progress")
	}
	s.running = true
	defer func() { s.running = false }()

	start := s.now()
	finish := func(path string, size int64, manifest Manifest, err error) (RunResult, error) {
		at := s.now()
		s.status.LastRunAt = &at
		s.status.LastPath = path
		s.status.LastSize = size
		if err != nil {
			s.status.LastError = err.Error()
		} else {
			s.status.LastError = ""
		}
		return RunResult{Path: path, Size: size, Manifest: manifest}, err
	}

	// Charge the shared I/O budget before VACUUM INTO so background backup
	// reads yield to foreground recording writes (#63 / #751).
	est := int64(8 << 20)
	if fi, err := os.Stat(s.opts.DBPath); err == nil && fi.Size() > est {
		est = fi.Size()
	}
	if s.opts.IOBudget != nil {
		if err := s.opts.IOBudget.Wait(ctx, iobudget.ConsumerBackup, est); err != nil {
			return finish("", 0, Manifest{}, err)
		}
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return finish("", 0, Manifest{}, fmt.Errorf("backup dir: %w", err))
	}

	name := fmt.Sprintf("%s%s.tar.gz", bundleNamePrefix, start.UTC().Format("20060102-150405"))
	tmp := filepath.Join(s.dir, "."+name+".tmp")
	final := filepath.Join(s.dir, name)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return finish("", 0, Manifest{}, fmt.Errorf("create backup: %w", err))
	}
	bw := bufio.NewWriterSize(f, 256<<10)
	manifest, err := ExportTo(ctx, bw, s.opts.DBPath, s.opts.ConfigPath, s.opts.AppVersion, s.opts.Config.IncludeSecrets)
	if err == nil {
		err = bw.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return finish("", 0, Manifest{}, fmt.Errorf("export backup: %w", err))
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return finish("", 0, Manifest{}, fmt.Errorf("rename backup: %w", err))
	}
	fi, err := os.Stat(final)
	if err != nil {
		return finish("", 0, Manifest{}, err)
	}
	if err := s.pruneLocal(); err != nil {
		s.log.Warn("scheduled backup local prune failed", "error", err)
	}
	if s.opts.Store != nil && s.opts.Config.S3Prefix != "" {
		if err := s.uploadS3(ctx, final, name, fi.Size()); err != nil {
			s.log.Warn("scheduled backup S3 upload failed", "error", err)
		}
	}
	s.log.Info("scheduled backup completed", "path", final, "bytes", fi.Size(), "db_schema", manifest.DBSchemaVersion)
	return finish(final, fi.Size(), manifest, nil)
}

func (s *Scheduler) pruneLocal() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, bundleNamePrefix) && strings.HasSuffix(name, ".tar.gz") {
			files = append(files, name)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	for i := s.opts.Config.Retention; i < len(files); i++ {
		p := filepath.Join(s.dir, files[i])
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (s *Scheduler) uploadS3(ctx context.Context, final, name string, size int64) error {
	f, err := os.Open(final)
	if err != nil {
		return err
	}
	defer f.Close()
	key := strings.Trim(s.opts.Config.S3Prefix, "/") + "/" + name
	_, err = s.opts.Store.Put(ctx, key, f, size)
	return err
}

// ResolveDir exposes the effective local destination directory.
func (s *Scheduler) ResolveDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dir
}
