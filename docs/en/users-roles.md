# Users and Roles

Since v0.15 the NVR supports multiple accounts and three roles. **Without `auth.users» the behaviour is identical to before**: the legacy `auth.username / password_hash» pair is treated as one admin.

## Configuration

```yaml
auth:
  users:
    - username: admin
      password_hash: "$2a$10$..."   # generate with: mibee-nvr hash-password 'secret'
      role: admin
    - username: family
      password_hash: "$2a$10$..."
      role: viewer
    - username: ops
      password_hash: "$2a$10$..."
      role: operator
```

Generate a hash:

```bash
mibee-nvr hash-password 'your-password'
```

Accounts under `auth.users» must use `password_hash» (plaintext `password» is not supported there).

## Role matrix

| Capability | viewer | operator | admin |
|---|---|---|---|
| Live / playback / download (GET) | ✅ | ✅ | ✅ |
| Camera CRUD, start/stop, PTZ, presets, rediscovery, doorbell answer, notification test | ❌ | ✅ | ✅ |
| Delete recordings, cleanup, storage migration, settings, API keys, P2P, license, backup/restore, audit | ❌ | ❌ | ✅ |

- Writes **default to admin**: a new route that forgets classification fails closed, never open.
- **Audit, settings, backups, P2P, licensing and diagnostics** are control-plane surfaces: they require admin even for GET, so a viewer read is 403 too.
- `mbv_» API keys (Vision / Home Assistant) stay **admin-equivalent**.
- Share sessions (`mbviewer_») remain read-only and camera-scoped.

## Audit

The audit `role» field now carries the real role; writes rejected by RBAC land as `denied» with the login username as actor (session-token requests as `session»).

## Not yet available

- A Settings → Users & permissions UI (configure YAML and restart for now).
- Frontend hiding of write controls (the backend enforces; hiding is cosmetic).
