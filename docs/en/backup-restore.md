# Backup and Restore (config + metadata database)

A backup bundle contains the **configuration** and the **recording index database**, and **not the recordings themselves**. Use it to migrate hardware, replace a disk, reinstall, or keep a safety snapshot before risky changes.

## Scheduled backups (`backup_schedule:`)

Disabled by default. When enabled, the NVR writes a transaction-consistent bundle once per interval to a local directory (and optionally uploads it to the configured S3 store), pruning old bundles by count. Exports are paced by the shared background I/O budget (`backup` consumer) so `VACUUM INTO` does not starve recording writes.

```yaml
backup_schedule:
  enabled: false
  interval: 24h                # Go duration, >= 1h (24h = daily, 168h = weekly)
  directory: ""                # default: <data_dir>/backup/scheduled
  retention: 7                 # bundles to keep (oldest pruned first)
  include_secrets: false       # default: credentials redacted in the YAML
  s3_prefix: ""                # optional; requires storage.remote.enabled
```

- The service starts after one full interval (no startup I/O spike) and stops cleanly before the database closes.
- `GET /api/backup/schedule` (admin-only) reports the effective settings, `last_run_at`, `last_path`, `last_size` and `last_error`; **Settings → Backup & Restore** displays the same status.
- Bundles are written to a temporary file and atomically renamed; local pruning keeps the newest `retention` files. `s3_prefix` uploads to S3 via `storage.remote` (remote-side pruning is not yet implemented).
- Manual export/restore above works independently of the schedule.

## Export

### Web API

While signed in:

```bash
curl -u admin:your-password http://<nvr-host>:9090/api/backup -o mibee-nvr-backup.tar.gz
```

- The database is exported with `VACUUM INTO`, giving a **transaction-consistent** snapshot (rows still in the WAL are included) without stopping the service.
- Export is **redacted by default**: passwords, tokens, API keys and P2P credentials become `REDACTED`. Add `?include_secrets=1` only when you trust where the file will be stored.
- Contents: `manifest.json` (versions, schema, timestamp, recording root, per-file SHA-256), `mibee-nvr.yaml`, `mibee-nvr.db`.

### CLI

```bash
mibee-nvr backup --config /mnt/data/nvr/mibee-nvr.yaml --out /tmp/nvr-backup.tar.gz
```

Add `--include-secrets` to keep the full configuration.

## Restore

### Web API

```bash
curl -u admin:your-password -F backup=@nvr-backup.tar.gz http://<nvr-host>:9090/api/backup/restore
```

Returns `restart_required: true` plus the bundle manifest. **A running database is never replaced in place**: files are staged as `*.restore-pending` and installed by the service on the next start, avoiding half-written files or a WAL mismatch.

### CLI (stop the service first)

```bash
sudo systemctl stop mibee-nvr
mibee-nvr restore --config /mnt/data/nvr/mibee-nvr.yaml --from /tmp/nvr-backup.tar.gz --yes
sudo systemctl start mibee-nvr
```

Without `--yes` the command refuses to run — a deliberate fat-finger guard.

## Validation and rollback

Before anything is staged:

1. `manifest.schema` must match;
2. the database schema version must not be newer than this build;
3. every file's SHA-256 is verified;
4. SQLite `PRAGMA integrity_check` must pass.

The current config and database are then snapshotted to `<data-dir>/backup/pre-restore-<timestamp>/`, and only afterwards are the new files staged. An interrupted or rejected restore leaves live data untouched.

## Notes

- **Recordings are not in the bundle.** After a restore, index rows may point at files that do not exist on the new host; keep the same mount path or move the media and use the `repair` commands.
- A redacted export contains `REDACTED` credentials; re-enter them after restoring. This is intentional.
- Installations with a custom `storage.db_path` should use the CLI `restore` (it honours the configured path); the startup installer assumes the default database location under the data directory.
- The pre-existing `POST /api/backup` still writes a local database file on the server (listed by `GET /api/backups`); `GET /api/backup` on this page is the downloadable, cross-machine bundle.
