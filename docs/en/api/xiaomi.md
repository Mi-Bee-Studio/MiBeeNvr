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

Check the vendor protocol for a Xiaomi device by DID. As of v0.9.0 both CS2 and TUTK (legacy) protocols are supported, so this endpoint returns `compatible: true` for both. The `vendor` field tells you which protocol the device uses so the UI can pick the right transport. The endpoint also returns `compatible: true` with `vendor: "unknown"` when the Xiaomi integration is disabled, no token is configured, or the vendor lookup errors (the pre-add gate never blocks on uncertainty).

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
