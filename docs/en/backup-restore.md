# Backup and Restore (config + metadata database)

A backup bundle contains the **configuration** and the **recording index database**, and **not the recordings themselves**. Use it to migrate hardware, replace a disk, reinstall, or keep a safety snapshot before risky changes.

## Export

### Web API

While signed in:

```bash
curl -u admin:your-password http://<nvr-host>:9090/api/backup -o mibee-nvr-backup.tar.gz
```

- The database is exported with `VACUUM INTO», giving a **transaction-consistent** snapshot (rows still in the WAL are included) without stopping the service.
- Export is **redacted by default**: passwords, tokens, API keys and P2P credentials become `REDACTED». Add `?include_secrets=1» only when you trust where the file will be stored.
- Contents: `manifest.json» (versions, schema, timestamp, recording root, per-file SHA-256), `mibee-nvr.yaml», `mibee-nvr.db».

### CLI

```bash
mibee-nvr backup --config /mnt/data/nvr/mibee-nvr.yaml --out /tmp/nvr-backup.tar.gz
```

Add `--include-secrets» to keep the full configuration.

## Restore

### Web API

```bash
curl -u admin:your-password -F backup=@nvr-backup.tar.gz http://<nvr-host>:9090/api/backup/restore
```

Returns `restart_required: true» plus the bundle manifest. **A running database is never replaced in place**: files are staged as `*.restore-pending» and installed by the service on the next start, avoiding half-written files or a WAL mismatch.

### CLI (stop the service first)

```bash
sudo systemctl stop mibee-nvr
mibee-nvr restore --config /mnt/data/nvr/mibee-nvr.yaml --from /tmp/nvr-backup.tar.gz --yes
sudo systemctl start mibee-nvr
```

Without `--yes» the command refuses to run — a deliberate fat-finger guard.

## Validation and rollback

Before anything is staged:

1. `manifest.schema» must match;
2. the database schema version must not be newer than this build;
3. every file's SHA-256 is verified;
4. SQLite `PRAGMA integrity_check» must pass.

The current config and database are then snapshotted to `<data-dir>/backup/pre-restore-<timestamp>/», and only afterwards are the new files staged. An interrupted or rejected restore leaves live data untouched.

## Notes

- **Recordings are not in the bundle.** After a restore, index rows may point at files that do not exist on the new host; keep the same mount path or move the media and use the `repair» commands.
- A redacted export contains `REDACTED» credentials; re-enter them after restoring. This is intentional.
- Installations with a custom `storage.db_path» should use the CLI `restore» (it honours the configured path); the startup installer assumes the default database location under the data directory.
- The pre-existing `POST /api/backup» still writes a local database file on the server (listed by `GET /api/backups»); `GET /api/backup» on this page is the downloadable, cross-machine bundle.
