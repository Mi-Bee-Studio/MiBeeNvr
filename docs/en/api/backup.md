> **Config + metadata bundle:** `GET /api/backup` streams a transaction-consistent `.tar.gz` (default redacted; `?include_secrets=1` for full config), `POST /api/backup/restore` stages a restore, and `GET /api/backup/schedule` (admin) reports the optional `backup_schedule` state. See [Backup and Restore](../backup-restore.md).

# Backup API

## Create Backup

**Endpoint:** `POST /api/backup`

Create a backup of the database.

**Request:**
```bash
curl -u username:password \
  -X POST \
  "http://localhost:9090/api/backup"
```

**Response:**
```json
{
  "status": "created",
  "file": "nvr-backup-20240101-123456.db"
}
```

## List Backups

**Endpoint:** `GET /api/backups`

List available backup files.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/backups"
```

**Response:**
```json
["nvr-backup-20240101-123456.db", "nvr-backup-20240102-091234.db"]
```
