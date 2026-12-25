# Audit Log

Since v0.15 the NVR records **mutating requests** in an `audit_log` table, so "who changed what, when" has an answer.

## What is recorded

- Every non-GET/HEAD/OPTIONS API request (failed logins included: a 401 lands as `denied`);
- Fields: UTC timestamp, actor (BasicAuth username; session-token requests as `session`), role (the authenticated role — RBAC since v0.15), method, path, result (`success` / `denied` / `error`), client IP.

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

The JSON response is `{ "entries": [...], "count": N }`; each entry carries `id, ts, source, actor, role, action, target, result, ip, detail` (`id` is omitted for in-memory audio entries).

### Audio-access events

Recording WAV downloads and live-listening sessions are also recorded in an in-memory ring (200 newest entries, newest first) and merged into `/api/audit` and `/api/audit/export.csv` with `source: "audio"` and `action: "audio:wav"` / `audio:live`; HTTP audit rows carry `source: "http"`. Filter with `?source=all|http|audio` (default `all`); actor/action/result text filters apply to HTTP rows only. The CSV adds `source` and `detail` columns.

## Writing and retention

- Auditing is **asynchronous**: a request only performs a non-blocking enqueue; a slow disk never slows the operation. A full queue drops entries and counts them.
- Batched inserts (every second or 64 entries); entries older than **30 days** are pruned hourly.
- The table is created by schema v45 automatically.

## Notes

- Multi-user roles and RBAC are enforced since v0.15 — see [Users and Roles](users-roles.md). The `role` field records the authenticated role, and a write rejected by RBAC is stored with `result=denied`.
- Auditing is retrospective; the RBAC middleware makes the allow/deny decision before the handler runs.

## Not the same thing as "model decision audit"

Some competing products (e.g. OpenNVR) use "audit" to mean **model decision auditing** — recording which model weight fingerprint produced each alert. MiBee NVR's audit log is a different dimension: **who changed what NVR configuration, and when** (the `/api/audit` endpoint above). Same word, different things — don't conflate the two when comparing products.
