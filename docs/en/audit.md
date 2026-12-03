# Audit Log

Since v0.15 the NVR records **mutating requests** in an `audit_log` table, so "who changed what, when" has an answer.

## What is recorded

- Every non-GET/HEAD/OPTIONS API request (failed logins included: a 401 lands as `denied`);
- Fields: UTC timestamp, actor (BasicAuth username; session-token requests as `session`), role (currently `admin` until the role model lands), method, path, result (`success` / `denied` / `error`), client IP.

**Not recorded**: request bodies, query strings (avoids leaking `?token=`), response bodies.

## Reading it

As an administrator:

```bash
# latest 100
curl -u admin:password 'http://<nvr-host>:9090/api/audit?limit=100'

# filter by actor/action/time (RFC3339)
curl -u admin:password 'http://<nvr-host>:9090/api/audit?actor=family&action=DELETE&from=2026-12-01T00:00:00Z'

# CSV export
curl -u admin:password -o audit.csv 'http://<nvr-host>:9090/api/audit/export.csv?limit=5000'
```

The JSON response is `{ "entries": [...], "count": N }»; each entry carries `id, ts, actor, role, action, target, result, ip, detail».

## Writing and retention

- Auditing is **asynchronous**: a request only performs a non-blocking enqueue; a slow disk never slows the operation. A full queue drops entries and counts them.
- Batched inserts (every second or 64 entries); entries older than **30 days** are pruned hourly.
- The table is created by schema v45 automatically.

## Notes

- Multi-user roles are not here yet (the rest of #1223), so `role» is always `admin» for now; the real role will be recorded once it lands.
- Auditing is retrospective; enforcement lives in the upcoming RBAC middleware.
