# Xiaomi API

## Xiaomi Cloud Authentication

**Endpoint:** `POST /api/xiaomi/auth`

Authenticate with Xiaomi cloud services.

**Request Body:**
```json
{
  "username": "xiaomi@example.com",
  "password": "password123"
}
```

**Request:**
```bash
curl -u username:password \
  -X POST \
  -H "Content-Type: application/json" \
  -d '{
    "username": "xiaomi@example.com",
    "password": "password123"
  }' \
  "http://localhost:9090/api/xiaomi/auth"
```

**Response:**
```json
{
  "user_id": "1234567890",
  "token": "xiaomi_token_123",
  "region": "cn"
}
```

## Get Xiaomi Captcha

**Endpoint:** `POST /api/xiaomi/captcha`

Get captcha for Xiaomi authentication.

**Request Body:**
```json
{
  "username": "xiaomi@example.com"
}
```

**Request:**
```bash
curl -u username:password \
  -X POST \
  -H "Content-Type: application/json" \
  -d '{
    "username": "xiaomi@example.com"
  }' \
  "http://localhost:9090/api/xiaomi/captcha"
```

**Response:**
```json
{
  "captcha_id": "captcha_123",
  "captcha_image": "base64_encoded_image"
}
```

## Verify Xiaomi Captcha

**Endpoint:** `POST /api/xiaomi/verify`

Verify captcha and complete authentication.

**Request Body:**
```json
{
  "captcha_id": "captcha_123",
  "captcha_code": "ABC123",
  "username": "xiaomi@example.com",
  "password": "password123"
}
```

**Request:**
```bash
curl -u username:password \
  -X POST \
  -H "Content-Type: application/json" \
  -d '{
    "captcha_id": "captcha_123",
    "captcha_code": "ABC123",
    "username": "xiaomi@example.com",
    "password": "password123"
  }' \
  "http://localhost:9090/api/xiaomi/verify"
```

**Response:**
```json
{
  "user_id": "1234567890",
  "token": "xiaomi_token_123",
  "region": "cn"
}
```

## Start Xiaomi QR Login

**Endpoint:** `POST /api/xiaomi/qr/start`

Opens a Xiaomi QR login session (scan with the Mi Home app — no password
typed anywhere). The returned `qr` is an image URL on Xiaomi's side; show it
to the user as-is. `session_id` is for polling. The long-polling target is
kept server-side only — it alone can mint the passToken once the scan is
confirmed, so it is never sent to the frontend.

**Request body (optional):**
```json
{
  "region": "cn"
}
```

**Response:**
```json
{
  "session_id": "r4nd0ms3ss10n",
  "qr": "https://account.xiaomi.com/.../qr?...",
  "expires_in": 300
}
```

## Poll Xiaomi QR Login

**Endpoint:** `GET /api/xiaomi/qr/poll?session_id=...`

Reads the session status and answers at once: the server keeps the hold on
Xiaomi in the background, so polling every ~2 s is enough. `waiting` — not
scanned yet; `scanned` — scanned, confirmation on the phone still pending
(keep polling for both); `expired` — start a new session; on confirmation
the response is `status: "ok"` and the credentials are persisted (same as
the password flow).

**Response (waiting):**
```json
{ "status": "waiting" }
```

**Response (scanned, awaiting confirmation):**
```json
{ "status": "scanned" }
```

**Response (expired):**
```json
{ "status": "expired" }
```

**Response (success):**
```json
{ "status": "ok", "user_id": "1234567890" }
```

## List Xiaomi Devices

**Endpoint:** `GET /api/xiaomi/devices`

Get list of Xiaomi devices from cloud.

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/xiaomi/devices"
```

**Response:**
```json
{
  "devices": [
    {
      "did": "camera_did_123",
      "name": "Front Door Camera",
      "model": "xiaomi.camera.v2",
      "online": true
    }
  ]
}
```

## Sync Xiaomi Devices

**Endpoint:** `POST /api/xiaomi/sync`

Sync Xiaomi devices with local configuration.

**Request:**
```bash
curl -u username:password \
  -X POST \
  "http://localhost:9090/api/xiaomi/sync"
```

**Response:**
```json
{
  "synced": 2,
  "added": 1,
  "removed": 0
}
```

## Check Xiaomi Vendor

**Endpoint:** `GET /api/xiaomi/check-vendor`

Check the vendor protocol for a Xiaomi device by DID. CS2 and TUTK return `compatible: true`; vendor IDs map as `1=tutk`, `3=agora`, `4=cs2`, `6=mtp` (other IDs numerically), and unimplemented `mtp`/`agora`/unknown transports return `compatible: false` with a `message`. When the integration is disabled, no token is configured, or the lookup fails, the endpoint returns `vendor: "unknown"` with `compatible: true` (no false blocks on uncertainty).

**Query Parameters:**

| Parameter | Type | Required | Description | Example |
|-----------|------|----------|-------------|---------|
| `did` | string | Yes | Device DID to check | `camera_did_123` |

**Request:**
```bash
curl -u username:password \
  "http://localhost:9090/api/xiaomi/check-vendor?did=camera_did_123"
```

**Response (CS2 device):**
```json
{
  "vendor": "cs2",
  "compatible": true
}
```

**Response (TUTK / legacy device):**
```json
{
  "vendor": "tutk",
  "compatible": true
}
```

**Response (unknown — integration disabled, no token, or lookup error):**
```json
{
  "vendor": "unknown",
  "compatible": true
}
```

**Response (unimplemented transport, e.g. MTP):**
```json
{
  "vendor": "mtp",
  "compatible": false,
  "message": "Xiaomi transport \"mtp\" is not supported yet"
}
```

## Xiaomi PTZ and Device Control Extensions

The following endpoints apply to cameras with `protocol: "xiaomi"`; the unified PTZ endpoints `/api/cameras/{id}/ptz/*` also work for Xiaomi cameras.

| Method & Path | Description |
|---|---|
| `GET /api/cameras/{id}/ptz/status` | Reads `pan`, `tilt`, `moving` via `0x112 {"operation":6}` / `0x113` |
| `GET /api/cameras/{id}/ptz/presets` | Reads Mi Home cloud MIoT saved positions (`token`, `name`) |
| `POST /api/cameras/{id}/ptz/presets/{token}/goto` | Recalls a cloud preset (works with preset patrol) |
| `POST /api/cameras/{id}/xiaomi/control` | Whitelisted controls: `spotlight` / `siren` (`enabled` bool), `spotlight_brightness` (0–100) |
| `GET /api/cameras/{id}/xiaomi/events?minutes=60&limit=10` | Mi Home cloud event list (RC4 encrypted GET, ~20–30s delay) |
| `GET /api/cameras/{id}/xiaomi/events/image?fileId=&stoId=` | Event thumbnail JPEG (AES-128-CBC decrypted) |
| `POST /api/cameras/{id}/xiaomi/onvif/ptz` | Minimal ONVIF PTZ SOAP proxy (`ContinuousMove`/`Stop`/`GetStatus`/`GetPresets`/`GotoPreset`) |
| `GET /api/cameras/{id}/xiaomi/sd/files` | Reads SD card file list via CS2 channel 1 RDT command 6 |
| `GET /api/cameras/{id}/xiaomi/sd/events?day=YYYYMMDD` | Reads SD card event types via RDT command 11 |
| `POST /api/cameras/{id}/xiaomi/playback` | MISS `0x10D` playback from an exact file start (`start`/`speed`/`channel`) |
| `POST /api/cameras/{id}/xiaomi/playback/live` | Returns to live video |

```bash
# Read PTZ status and presets
curl -u admin:password http://localhost:9090/api/cameras/cam-xxxx/ptz/status
curl -u admin:password http://localhost:9090/api/cameras/cam-xxxx/ptz/presets

# Toggle spotlight / siren
curl -u admin:password -H "Content-Type: application/json" \
  -d '{"action":"spotlight","enabled":true}' \
  http://localhost:9090/api/cameras/cam-xxxx/xiaomi/control
```
