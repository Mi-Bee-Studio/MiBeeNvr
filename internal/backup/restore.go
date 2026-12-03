package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Pending describes a staged restore waiting for the next service start.
type Pending struct {
	Manifest   Manifest  `json:"manifest"`
	StagedAt   time.Time `json:"staged_at"`
	DBPath     string    `json:"db_path"`
	ConfigPath string    `json:"config_path"`
}

// Result reports what Stage accepted.
type Result struct {
	Manifest Manifest
	// ConfigSkipped is true when the bundle carried a redacted config: the
	// database is restored, but the live config is kept (a "REDACTED"
	// password hash would lock the operator out).
	ConfigSkipped bool
}

// Stage validates a bundle and writes it next to the live files as
// *.restore-pending. Nothing live is touched: the swap happens in
// ApplyPending at the next start, so a killed restore cannot corrupt a
// running installation.
func Stage(ctx context.Context, r io.Reader, dataDir, dbPath, cfgPath string, currentSchema int) (Result, error) {
	if dataDir == "" || dbPath == "" {
		return Result{}, fmt.Errorf("backup: data dir and db path are required")
	}
	work, err := os.MkdirTemp(filepath.Join(dataDir, "backup"), "restore-*")
	if err != nil {
		if mkErr := os.MkdirAll(filepath.Join(dataDir, "backup"), 0o755); mkErr != nil {
			return Result{}, fmt.Errorf("backup: prepare workspace: %w", mkErr)
		}
		work, err = os.MkdirTemp(filepath.Join(dataDir, "backup"), "restore-*")
		if err != nil {
			return Result{}, fmt.Errorf("backup: workspace: %w", err)
		}
	}
	defer os.RemoveAll(work)

	files, err := extract(r, work)
	if err != nil {
		return Result{}, err
	}
	manifest, err := decodeManifest(files["manifest.json"])
	if err != nil {
		return Result{}, err
	}
	if manifest.Schema != Schema {
		return Result{}, fmt.Errorf("backup: unsupported bundle schema %q (want %q)", manifest.Schema, Schema)
	}
	if currentSchema > 0 {
		got, convErr := strconv.Atoi(strings.TrimSpace(manifest.DBSchemaVersion))
		if convErr != nil {
			return Result{}, fmt.Errorf("backup: invalid db schema version %q", manifest.DBSchemaVersion)
		}
		if got > currentSchema {
			return Result{}, fmt.Errorf("backup: bundle db schema %d is newer than this build (%d)", got, currentSchema)
		}
	}
	dbPathTmp, ok := files["mibee-nvr.db"]
	if !ok {
		return Result{}, fmt.Errorf("backup: bundle has no mibee-nvr.db")
	}
	if err := verifyChecksum(manifest, "mibee-nvr.db", dbPathTmp); err != nil {
		return Result{}, err
	}
	if yamlTmp, ok := files["mibee-nvr.yaml"]; ok {
		if err := verifyChecksum(manifest, "mibee-nvr.yaml", yamlTmp); err != nil {
			return Result{}, err
		}
	}
	if err := integrityOK(dbPathTmp); err != nil {
		return Result{}, err
	}
	if err := backupCurrent(ctx, dataDir, dbPath, cfgPath); err != nil {
		return Result{}, err
	}
	if err := copyFile(dbPathTmp, dbPath+".restore-pending"); err != nil {
		return Result{}, fmt.Errorf("backup: stage db: %w", err)
	}
	result := Result{Manifest: manifest}
	if yamlTmp, ok := files["mibee-nvr.yaml"]; ok {
		raw, readErr := os.ReadFile(yamlTmp)
		if readErr != nil {
			return Result{}, fmt.Errorf("backup: read staged config: %w", readErr)
		}
		if bytes.Contains(raw, []byte("REDACTED")) {
			// Refuse to install a config whose credentials were stripped: the
			// operator keeps the live config and re-applies the database only.
			result.ConfigSkipped = true
		} else if err := copyFile(yamlTmp, cfgPath+".restore-pending"); err != nil {
			return Result{}, fmt.Errorf("backup: stage config: %w", err)
		}
	}
	pending := Pending{Manifest: manifest, StagedAt: time.Now().UTC(), DBPath: dbPath, ConfigPath: cfgPath}
	raw, _ := json.MarshalIndent(pending, "", "  ")
	if err := os.WriteFile(filepath.Join(dataDir, "backup", "pending.json"), raw, 0o600); err != nil {
		return Result{}, fmt.Errorf("backup: write pending marker: %w", err)
	}
	return result, nil
}

// ApplyPending installs staged files. It runs before the database is opened,
// so the WAL/SHM of the old database are removed rather than replayed against
// the new one.
func ApplyPending(dataDir, dbPath, cfgPath string) (bool, error) {
	applied := false
	pendingDB := dbPath + ".restore-pending"
	if _, err := os.Stat(pendingDB); err == nil {
		for _, suffix := range []string{"-wal", "-shm"} {
			_ = os.Remove(dbPath + suffix)
		}
		if err := os.Rename(pendingDB, dbPath); err != nil {
			return false, fmt.Errorf("backup: install database: %w", err)
		}
		applied = true
	}
	pendingCfg := cfgPath + ".restore-pending"
	if _, err := os.Stat(pendingCfg); err == nil {
		if err := os.Rename(pendingCfg, cfgPath); err != nil {
			return false, fmt.Errorf("backup: install config: %w", err)
		}
		applied = true
	}
	if applied {
		_ = os.Remove(filepath.Join(dataDir, "backup", "pending.json"))
	}
	return applied, nil
}

func extract(r io.Reader, dir string) (map[string]string, error) {
	gz, err := gzip.NewReader(io.LimitReader(r, MaxDBBytes+MaxConfigBytes+MaxManifest+1<<20))
	if err != nil {
		return nil, fmt.Errorf("backup: not a gzip bundle: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	out := map[string]string{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("backup: read archive: %w", err)
		}
		name := hdr.Name
		var limit int64
		switch name {
		case "manifest.json":
			limit = MaxManifest
		case "mibee-nvr.yaml":
			limit = MaxConfigBytes
		case "mibee-nvr.db":
			limit = MaxDBBytes
		default:
			return nil, fmt.Errorf("backup: unexpected archive member %q", name)
		}
		if hdr.Size < 0 || hdr.Size > limit {
			return nil, fmt.Errorf("backup: %s is too large (%d bytes)", name, hdr.Size)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, err
		}
		if _, err := io.CopyN(f, tr, hdr.Size); err != nil {
			f.Close()
			return nil, fmt.Errorf("backup: extract %s: %w", name, err)
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		out[name] = path
	}
	return out, nil
}

func decodeManifest(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("backup: manifest missing: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("backup: manifest invalid: %w", err)
	}
	if m.Files == nil {
		return Manifest{}, fmt.Errorf("backup: manifest has no checksums")
	}
	return m, nil
}

func verifyChecksum(m Manifest, name, path string) error {
	want, ok := m.Files[name]
	if !ok {
		return fmt.Errorf("backup: manifest missing checksum for %s", name)
	}
	got, err := hashFile(path)
	if err != nil {
		return err
	}
	if got.Size != want.Size || !strings.EqualFold(got.SHA256, want.SHA256) {
		return fmt.Errorf("backup: %s checksum mismatch", name)
	}
	return nil
}

func integrityOK(dbPath string) error {
	db, err := sql.Open("sqlite", dbPath+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return fmt.Errorf("backup: open staged db: %w", err)
	}
	defer db.Close()
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return fmt.Errorf("backup: integrity check: %w", err)
	}
	if !strings.EqualFold(result, "ok") {
		return fmt.Errorf("backup: integrity check failed: %s", result)
	}
	return nil
}

// backupCurrent snapshots the live config and database before a restore, so an
// operator can roll back even after ApplyPending.
func backupCurrent(ctx context.Context, dataDir, dbPath, cfgPath string) error {
	dir := filepath.Join(dataDir, "backup", "pre-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("backup: create pre-restore dir: %w", err)
	}
	if _, err := os.Stat(dbPath); err == nil {
		if err := vacuumInto(ctx, dbPath, filepath.Join(dir, "mibee-nvr.db")); err != nil {
			return fmt.Errorf("backup: snapshot current db: %w", err)
		}
	}
	if cfgPath != "" {
		if raw, err := os.ReadFile(cfgPath); err == nil {
			if err := os.WriteFile(filepath.Join(dir, "mibee-nvr.yaml"), raw, 0o600); err != nil {
				return fmt.Errorf("backup: snapshot current config: %w", err)
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, st.ModTime(), st.ModTime())
}
