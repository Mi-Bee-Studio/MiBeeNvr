# 小米 API

## 小米云认证

**端点：** `POST /api/xiaomi/auth`

通过小米云服务进行认证。

**请求体：**
```json
{
  "username": "xiaomi@example.com",
  "password": "password123"
}
```

**请求：**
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

**响应：**
```json
{
  "user_id": "1234567890",
  "token": "xiaomi_token_123",
  "region": "cn"
}
```

## 获取小米验证码

**端点：** `POST /api/xiaomi/captcha`

获取小米认证所需的验证码。

**请求体：**
```json
{
  "username": "xiaomi@example.com"
}
```

**请求：**
```bash
curl -u username:password \
  -X POST \
  -H "Content-Type: application/json" \
  -d '{
    "username": "xiaomi@example.com"
  }' \
  "http://localhost:9090/api/xiaomi/captcha"
```

**响应：**
```json
{
  "captcha_id": "captcha_123",
  "captcha_image": "base64_encoded_image"
}
```

## 验证小米验证码

**端点：** `POST /api/xiaomi/verify`

验证验证码并完成认证。

**请求体：**
```json
{
  "captcha_id": "captcha_123",
  "captcha_code": "ABC123",
  "username": "xiaomi@example.com",
  "password": "password123"
}
```

**请求：**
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

**响应：**
```json
{
  "user_id": "1234567890",
  "token": "xiaomi_token_123",
  "region": "cn"
}
```

## 发起小米扫码登录

**端点：** `POST /api/xiaomi/qr/start`

开启一次小米扫码登录会话（米家 App 扫一扫，无需输入密码）。返回的 `qr` 是小米侧二维码图片地址，直接展示给用户即可；`session_id` 用于轮询。长轮询目标只在服务端保存——拿到它即可在扫码确认后换取 passToken，故绝不回传前端。

**请求体（可选）：**
```json
{
  "region": "cn"
}
```

**响应：**
```json
{
  "session_id": "r4nd0ms3ss10n",
  "qr": "https://account.xiaomi.com/.../qr?...",
  "expires_in": 300
}
```

## 轮询小米扫码登录

**端点：** `GET /api/xiaomi/qr/poll?session_id=...`

读取扫码会话的当前状态，**立即返回**——对小米的长轮询由服务端在后台保持，前端每隔约 2 秒读取一次即可。`waiting` 表示尚未扫码，`scanned` 表示已扫码、等待用户在手机上确认（两者都继续轮询）；`expired` 表示会话过期，需重新发起；扫码确认后返回 `status: "ok"`，凭据已自动落盘（与密码登录一致）。

**响应（等待中）：**
```json
{ "status": "waiting" }
```

**响应（已扫码，等待确认）：**
```json
{ "status": "scanned" }
```

**响应（已过期）：**
```json
{ "status": "expired" }
```

**响应（登录成功）：**
```json
{ "status": "ok", "user_id": "1234567890" }
```

## 列出小米设备

**端点：** `GET /api/xiaomi/devices`

从云端获取小米设备列表。

**请求：**
```bash
curl -u username:password \
  "http://localhost:9090/api/xiaomi/devices"
```

**响应：**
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

## 同步小米设备

**端点：** `POST /api/xiaomi/sync`

将小米设备与本地配置同步。

**请求：**
```bash
curl -u username:password \
  -X POST \
  "http://localhost:9090/api/xiaomi/sync"
```

**响应：**
```json
{
  "synced": 2,
  "added": 1,
  "removed": 0
}
```

## 检查小米供应商

**端点：** `GET /api/xiaomi/check-vendor`

通过 DID 检查小米设备的供应商协议。CS2 与 TUTK 均已实现，返回 `compatible: true`；`1=tutk`、`3=agora`、`4=cs2`、`6=mtp` 及其它数值按云响应映射，未实现的 `mtp`/`agora`/未知传输返回 `compatible: false` 并附 `message`。小米集成被禁用、未配置 token 或查询出错时返回 `vendor: "unknown"` 且 `compatible: true`（不对不确定状态误拦截）。


**查询参数：**

| 参数 | 类型 | 必填 | 描述 | 示例 |
|-----------|------|----------|-------------|---------|
| `did` | string | 是 | 要检查的设备 DID | `camera_did_123` |

**请求：**
```bash
curl -u username:password \
  "http://localhost:9090/api/xiaomi/check-vendor?did=camera_did_123"
```

**响应（CS2 设备）：**
```json
{
  "vendor": "cs2",
  "compatible": true
}
```

**响应（TUTK / 旧版设备）：**
```json
{
  "vendor": "tutk",
  "compatible": true
}
```

**响应（未知 —— 集成禁用、无 token 或查询出错）：**
```json
{
  "vendor": "unknown",
  "compatible": true
}
```

**响应（未实现的传输，如 MTP）：**
```json
{
  "vendor": "mtp",
  "compatible": false,
  "message": "Xiaomi transport \"mtp\" is not supported yet"
}
```

## 小米云台与设备控制扩展

以下端点作用于 `protocol: "xiaomi"` 的摄像头；统一 PTZ 端点 `/api/cameras/{id}/ptz/*` 对小米同样可用。

| 方法与路径 | 说明 |
|---|---|
| `GET /api/cameras/{id}/ptz/status` | 通过 `0x112 {"operation":6}` / `0x113` 读取 `pan`、`tilt`、`moving` |
| `GET /api/cameras/{id}/ptz/presets` | 从米家云 MIoT 读取已保存位置，返回 `presets` 数组（`token`、`name`） |
| `POST /api/cameras/{id}/ptz/presets/{token}/goto` | 调用云 MIoT 预置位；可与预设巡航共用 |
| `POST /api/cameras/{id}/xiaomi/control` | 白名单设备控制：`spotlight` / `siren`（`enabled` 布尔）、`spotlight_brightness`（0–100） |
| `GET /api/cameras/{id}/xiaomi/events?minutes=60&limit=10` | 米家云事件列表（RC4 加密 GET，约 20–30s 延迟） |
| `GET /api/cameras/{id}/xiaomi/events/image?fileId=&stoId=` | 事件缩略图 JPEG（AES-128-CBC 解密） |
| `POST /api/cameras/{id}/xiaomi/onvif/ptz` | 最小 ONVIF PTZ SOAP 代理（`ContinuousMove`/`Stop`/`GetStatus`/`GetPresets`/`GotoPreset`） |
| `GET /api/cameras/{id}/xiaomi/sd/files` | CS2 channel 1 RDT 命令 6 读取 SD 卡文件列表 |
| `GET /api/cameras/{id}/xiaomi/sd/events?day=YYYYMMDD` | RDT 命令 11 读取 SD 卡事件类型 |
| `POST /api/cameras/{id}/xiaomi/playback` | MISS `0x10D` 从精确文件起始秒回放（`start`/`speed`/`channel`） |
| `POST /api/cameras/{id}/xiaomi/playback/live` | 切回实时视频 |


```bash
# 读取云台位置与预置位
curl -u admin:password http://localhost:9090/api/cameras/cam-xxxx/ptz/status
curl -u admin:password http://localhost:9090/api/cameras/cam-xxxx/ptz/presets

# 打开聚光灯 / 开启警笛
curl -u admin:password -H "Content-Type: application/json" \
  -d '{"action":"spotlight","enabled":true}' \
  http://localhost:9090/api/cameras/cam-xxxx/xiaomi/control
```
