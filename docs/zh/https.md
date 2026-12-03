# HTTPS 部署指南

> 目标：让浏览器以**安全上下文（Secure Context）**打开 MiBee NVR。这一页覆盖「内置 TLS」与「反向代理」两种形态、证书从哪里来、各客户端怎么信任，以及只有 HTTPS 才能解锁的能力。

## 1. 为什么值得配 HTTPS

Web 界面在 `http://<IP>:9090` 下能完整使用（录像、回放、HLS / FLV / WS 直播都正常），但浏览器会把这种来源判定为**非安全上下文**，禁用一批 API：

| 能力 | 用在哪 | HTTP（非 localhost） | HTTPS |
|---|---|---|---|
| WebCodecs `VideoDecoder` | H.264 / H.265 硬件解码播放路径 | ❌ 不可用 | ✅ |
| `getUserMedia` | 双向语音对讲、SIP 门铃通话、GB28181 对讲 | ❌ 拿不到麦克风 | ✅ |
| `navigator.clipboard` | 复制转推地址 / API Key | ⚠️ 退回 `execCommand` 兜底 | ✅ |
| Service Worker | 前端资源缓存与更新（`sw.js`） | ⚠️ 视浏览器而定 | ✅ |
| 传输加密 | BasicAuth、会话 token、录像流 | ❌ 明文，同网段可嗅探 | ✅ |

> **最关键的是 WebCodecs。** H.265 在 HTTP 下只能走 libde265 WASM 软解：4K / 2.5K 相机在 ARM 级 CPU 上解码跟不上，播放器会退化成「每个 GOP 出一帧」的幻灯片；H.264 在 HTTP 下**没有** WASM 兜底，只能依赖 WebRTC / FLV / HLS 等替代链路。配好 HTTPS 后两类相机都能走回硬件解码。
>
> 反过来：只在局域网看低分辨率、也不需要对讲时，HTTP 依然可用。HTTPS 不是必须项，是**解锁项**。

## 2. 先选形态

| 形态 | 证书来源 | 适合 | 代价 |
|---|---|---|---|
| **A. 内置 TLS + 自签证书** | 自己生成 | 无域名、纯局域网、单机 | 每台客户端信任一次根证书 |
| **B. 内置 TLS + 自有证书** | Let's Encrypt / 内网 CA | 有域名，或已有内网 PKI | 需要处理续期 |
| **C. Caddy 反代** | Caddy 自动申请 | 有域名 + 公网 / DDNS，最省心 | 多一个进程和 80/443 端口 |
| **D. nginx 反代** | 已有证书 | 已有 nginx 或统一入口 | 配置项多，容易漏 WebSocket / SSE |

内置 TLS 是**第二个监听器**，与原有 HTTP 同时工作（`:9090` 不会被关掉），所以可以随时加、随时撤。反向代理形态**不需要**开启内置 TLS —— 让反代终止 TLS，NVR 只监听回环地址。

## 3. 形态 A：内置自签证书（局域网首选）

### 3.1 生成证书

浏览器早已忽略 `CN`，只看 `subjectAltName`（SAN）。**必须把访问用的 IP 和主机名都写进 SAN**，否则换一种访问方式就报 `ERR_CERT_COMMON_NAME_INVALID`。

**v0.15 起可一键完成**：设置 → 常规 →「HTTPS（自签证书）」→「生成并启用」。系统自动收集本机所有网卡 IP、`localhost`、`127.0.0.1`、`::1` 写入 SAN，签发 ECDSA P-256、有效期 825 天的证书到数据目录 `tls/`，并把 `server.tls_listen` 设为 `:9443`；重启后生效。点「下载证书」得到 `mibee-nvr-ca.crt`，按 §9 安装为受信任根证书。证书已存在时不会静默覆盖，需显式点「重新生成证书」。

下面的 openssl 步骤适用于旧版本或需要自定义 CN/SAN 的场景。

```bash
sudo install -d -m 700 /var/lib/mibee-nvr/tls
cd /var/lib/mibee-nvr/tls

sudo openssl req -x509 -newkey rsa:2048 -sha256 -days 825 -nodes \
  -keyout nvr.key -out nvr.crt \
  -subj "/CN=mibee-nvr.local" \
  -addext "subjectAltName=DNS:mibee-nvr.local,DNS:mibee-nvr,IP:192.168.1.10"
```

把 `192.168.1.10` 换成 NVR 的实际地址（有多个地址就继续追加 `IP:`）。`-addext` 需要 OpenSSL 1.1.1+；更老的环境写一个临时 `.cnf` 再用 `-config` 传入。

> 有效期：iOS / macOS 对**用户手动添加的根证书**要求 ≤ 825 天且 SHA-256（公共 CA 签发的服务器证书是 ≤ 398 天）。825 天够用一年半，到期前重签一次即可。

### 3.2 打开内置 TLS

```yaml
server:
  listen: "127.0.0.1:9090"   # 反代/纯 HTTPS 场景建议收回回环，见 §3.4
  tls_listen: ":9443"        # 新增的 HTTPS 监听器
  cert_file: /var/lib/mibee-nvr/tls/nvr.crt
  key_file: /var/lib/mibee-nvr/tls/nvr.key
```

```bash
sudo systemctl restart mibee-nvr
journalctl -u mibee-nvr -n 20 | grep -i https   # 应出现 "MiBee NVR HTTPS listening"
```

访问 `https://192.168.1.10:9443`。第一次会看到证书警告，**此时页面还不是安全上下文**，点「继续访问」不一定能解锁 WebCodecs（各浏览器策略不同）——正确做法是把证书装进信任库。

> 只填 `tls_listen` 而漏了 `cert_file` / `key_file` 时，启动校验会直接报错退出：
> `server.tls_listen ":9443" is set but server.cert_file / server.key_file are missing`。

### 3.3 把证书装进信任库

| 平台 | 操作 |
|---|---|
| Windows | 双击 `nvr.crt` → 安装证书 → **本地计算机** → 「受信任的根证书颁发机构」；或管理员执行 `certutil -addstore -f ROOT nvr.crt` |
| macOS | 钥匙串访问 → 系统 → 导入 `nvr.crt` → 双击 → 信任 → 「始终信任」 |
| Linux（系统库） | `sudo cp nvr.crt /usr/local/share/ca-certificates/mibee-nvr.crt && sudo update-ca-certificates` |
| Linux（Chrome / Chromium） | 走 NSS 库：`certutil -d sql:$HOME/.pki/nssdb -A -t "C,," -n "MiBee NVR" -i nvr.crt` |
| Android | 设置 → 安全 → 加密与凭据 → 安装证书 → **CA 证书**（属于用户证书；部分 App 只信系统证书） |
| iOS / iPadOS | 传 `.crt` 到设备 → 设置 → 通用 → VPN 与设备管理 → 安装描述文件 → **再**到 设置 → 通用 → 关于本机 → 证书信任设置 → 打开「完全信任」 |
| 智能电视 / 机顶盒 | 通常无法导入 → 改用形态 C（正式证书） |

导入后**彻底重启浏览器**（部分平台需要重启系统），地址栏应变成正常的锁标。

### 3.4 安全提示

- 反代或只用 HTTPS 时，把内置 HTTP 监听收回回环：`listen: "127.0.0.1:9090"`。否则同一网段仍能走明文端口绕过 TLS。
- 自签证书本身就是一张「根证书」，私钥泄露等于可以伪造任意站点。**给 NVR 单独生成一张、只用于这一个地址**，不要复用到别处。
- 私钥权限 `600`，属主是 NVR 运行用户；不要放在 Web 可访问的目录。
- 尽量用主机名而不是 IP 访问（配合 mDNS `mibee-nvr.local` 或路由器 DHCP 保留），换 IP 后证书不会失效。

## 4. 形态 B：内置 TLS + 自有证书

已有域名或内网 CA 时，把证书路径直接指过去：

```yaml
server:
  tls_listen: ":9443"
  cert_file: /etc/letsencrypt/live/nvr.example.com/fullchain.pem
  key_file:  /etc/letsencrypt/live/nvr.example.com/privkey.pem
```

要点：

- **必须用 `fullchain.pem`**（叶子 + 中间证书）。只给叶子证书时，桌面浏览器常会自动补链而正常，Android / iOS / 部分播放器则会报「证书链不完整」。
- 证书**不热加载**：`certbot renew` 成功后需要 `systemctl restart mibee-nvr`。可以挂一个 deploy hook：
  ```sh
  # /etc/letsencrypt/renewal-hooks/deploy/mibee-nvr.sh
  #!/bin/sh
  systemctl restart mibee-nvr
  ```
- 内网 PKI（mkcert / step-ca / 企业 CA）更省事：签一张含内网域名的证书，客户端装根证书后无警告，也不用处理 ACME。
- 还需要保留 `:9090` 给只支持 HTTP 的脚本或 ffmpeg？可以，但请把 HTTP 监听绑到回环，或只在内网防火墙上放行 9443。

## 5. 形态 C：Caddy 反代（公网 / DDNS 首选）

Caddy 会自动申请并续期 Let's Encrypt 证书，WebSocket 自动透传：

```caddyfile
{
    email admin@example.com
}

nvr.example.com {
    reverse_proxy 127.0.0.1:9090 {
        flush_interval -1        # SSE / FLV / HLS：禁用响应缓冲
    }
    header {
        Strict-Transport-Security "max-age=31536000"
    }
}
```

- 确认 Caddy 能看到 80 / 443（ACME HTTP-01），或改用 DNS-01 插件；没有公网 80 端口时只能走 DNS-01。
- `flush_interval -1` 让 SSE（`/api/events`）与 FLV / HLS 分片立即下发。事件成批到达、直播延迟累积时先查这一项。
- **不要额外开 `encode`**：NVR 自身已对 JSON 响应做 gzip，反代再压一次对 SSE 与流式分片有害。
- HSTS 只在确定长期保留 HTTPS 时开启；先给 300 秒的短 `max-age` 验证几天再加长。
- NVR 侧把监听收到回环：`listen: "127.0.0.1:9090"`，这样只有 Caddy 能访问明文端口。
- Docker 部署时 `127.0.0.1` 指的是**容器内**回环：要么让 NVR 监听 `0.0.0.0:9090` 但不发布该端口，要么把 Caddy 与 NVR 放进同一个 compose 网络、用服务名互访。

## 6. 形态 D：nginx 反代

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    server_name nvr.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;              # nginx < 1.25.1 用: listen 443 ssl http2;
    http2 on;
    server_name nvr.example.com;

    ssl_certificate     /etc/letsencrypt/live/nvr.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/nvr.example.com/privkey.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_session_cache   shared:SSL:10m;

    client_max_body_size 0;      # 模型 / 固件上传；默认 1m 会 413

    location / {
        proxy_pass http://127.0.0.1:9090;
        proxy_http_version 1.1;
        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade           $http_upgrade;
        proxy_set_header Connection        $connection_upgrade;

        proxy_buffering off;         # SSE / FLV / HLS 低延迟
        proxy_request_buffering off; # 上传直通
        proxy_read_timeout 1h;       # SSE、WebSocket、大录像下载
        proxy_send_timeout 1h;
    }
}
```

必须检查的四项：

1. **`Upgrade` / `Connection`** 没透传 → WebSocket 一直 400，直播全黑（只有 HLS 能出来）。
2. **`proxy_buffering off`** 缺失 → `/api/events` 事件成批到达、FLV 卡顿。
3. **`client_max_body_size`** 太小 → 上传模型 / 固件 413。
4. **`proxy_read_timeout`** 太短（默认 60s）→ 长时间无数据的录像下载 / SSE 被掐断。

带宽敏感的环境可以把「不缓冲」只加在流式位置：

```nginx
location = /api/events {
    proxy_pass http://127.0.0.1:9090;
    proxy_buffering off;
    proxy_read_timeout 1h;
}

location ~ ^/api/cameras/.*/stream {
    proxy_pass http://127.0.0.1:9090;
    proxy_buffering off;
}
```

## 7. 端口与协议矩阵

配好 TLS 之后，「哪些端口还要额外放行 / 配置」是另一个问题：

| 服务 | 默认端口 | HTTPS 后的变化 |
|---|---|---|
| Web UI / REST | 9090（HTTP）、9443（内置 HTTPS） | 反代形态只需 443 |
| WebSocket 直播 / 音频 / 对讲 / VOD | 同 Web 端口 | 前端按 `location.protocol` 自动用 `wss://`，无需改配置 |
| HLS（`index.m3u8` + 分片） | 同 Web 端口 | 同源，无需额外配置 |
| HTTP-FLV | 同 Web 端口 | 需要反代不缓冲 |
| WebRTC WHEP | 信令同 Web 端口，媒体走 ICE / UDP | 反代不代理媒体；跨网段需 STUN / TURN（见[远程访问](remote-access.md)） |
| P2P 远程访问 | 出站 WSS + 中继 | 不受反代影响，本身有端到端加密 |
| RTSP 输出 | 8554 | **明文**，不要暴露公网 |
| FTP | 2121 | **无法反代**，需要直连或走 VPN |
| SRT / RTMP 推流接入 | 9000 / 1935 | 与网页 TLS 无关；SRT 可单独配 `tls_cert` / `tls_key` |
| WebDAV | 同 Web 端口（`/dav/`） | 跟随页面协议 |
| DLNA | 49152 | 局域网发现用途，通常不需要 TLS |

## 8. 反向代理下的行为差异

- **真实客户端 IP**：NVR 日志与限流看到的是反代地址。nginx 已带 `X-Forwarded-For`，但 NVR 目前不解析它 —— 排查「谁在刷接口」请看反代的 access log。
- **`server.advertise_url`**：ONVIF 摄像头回推事件（`wsnt:Notify`）用的是这个地址。启用 HTTPS 后要改成外部可达的 `https://...`，否则回推失败并退回轮询。
- **会话 token**：由 NVR 自己签发，与 TLS 无关；重启服务会重新签名，浏览器需重新登录（自动化脚本注意这一点）。
- **CSP**：NVR 下发的策略是 `connect-src 'self' ws: wss:`，允许页面发起 `wss://`，不需要为 TLS 改代码。
- **网关 / iframe 部署**：fnOS 一类「统一网关 + Unix socket」的形态不经过 TCP TLS 监听器，与本文的证书配置互不影响。
- **子路径反代**：反代到 `https://host/nvr/` 一类前缀需要额外改写，推荐整域或独立子域直出。

## 9. 客户端信任矩阵

| 客户端 | 自签证书 | 内网 CA | 公共 CA（Let's Encrypt） |
|---|---|---|---|
| Windows / macOS 浏览器 | ✅ 手动信任 | ✅ | ✅ |
| Android Chrome | ✅ 用户证书 | ✅（需设备策略允许） | ✅ |
| iOS / iPadOS Safari | ⚠️ 需装描述文件 + 完全信任 | ⚠️ 同上 | ✅ |
| 智能电视 / 老设备 | ❌ 多数无法导入 | ⚠️ 看机型 | ✅ |
| Home Assistant | ✅ 需把 CA 放进容器信任库 | ✅ | ✅ |
| 手机 App | 取决于 App 是否信任用户 CA | ⚠️ | ✅ |

结论：**家里只有几台手机 / 电脑 → 自签够用；有电视、有访客、接了智能家居 → 直接上正式证书（Caddy 最省事）。**

## 10. 排障

| 症状 | 原因 | 处理 |
|---|---|---|
| `ERR_CERT_AUTHORITY_INVALID` | 根证书未安装 | 按 §3.3 导入并重启浏览器 |
| `ERR_CERT_COMMON_NAME_INVALID` | SAN 不含当前访问的域名 / IP | 重签证书，把该名称加进 SAN |
| 页面正常，但 H.265 仍是幻灯片 | 页面不是安全上下文 | DevTools 执行 `window.isSecureContext` 与 `typeof VideoDecoder`；若为 `false` / `undefined`，说明证书没有被真正信任 |
| 对讲按钮点了没反应 | `getUserMedia` 被拒 | 同上，先确认是安全上下文；再看浏览器麦克风权限 |
| WebSocket 400 / 直播全黑 | 反代未透传 `Upgrade` | 补 `proxy_set_header Upgrade/Connection` |
| `/api/events` 事件成批延迟 | 反代缓冲 | `proxy_buffering off` / Caddy `flush_interval -1` |
| 上传大文件 413 | 反代体积限制 | `client_max_body_size 0` |
| `tls: failed to find any PEM data` | 证书格式不对（DER / PFX）或路径错 | 转成 PEM，核对路径与读权限 |
| 服务起不来，日志报 `tls_listen ... cert_file ... missing` | YAML 漏字段 | 补 `cert_file` / `key_file` |
| 证书到期 | 忘了续期 | `openssl x509 -enddate -noout -in nvr.crt`；配置续期 hook |

## 11. 验证清单

```bash
# 1. 监听器在
sudo ss -ltnp | grep -E '9090|9443'

# 2. 证书链与有效期
openssl s_client -connect 192.168.1.10:9443 -servername mibee-nvr.local </dev/null 2>/dev/null \
  | openssl x509 -noout -subject -dates -ext subjectAltName

# 3. 接口可达
curl -sS -o /dev/null -w '%{http_code}\n' https://192.168.1.10:9443/api/health
```

浏览器里逐项确认：

- [ ] Console：`window.isSecureContext === true`
- [ ] Console：`typeof VideoDecoder !== 'undefined'`
- [ ] Network → WS：`wss://.../stream/ws` 返回 `101`
- [ ] H.265 相机宫格流畅（不再是逐 GOP 静帧）
- [ ] 双向对讲弹出麦克风授权
- [ ] 手机（装好证书后）打开无警告

## 12. 与远程访问方案的关系

- **P2P**：传输自带端到端加密，不需要公网证书；但**浏览器页面**仍受安全上下文规则约束，要解锁 WebCodecs / 对讲，隧道出口同样要提供 HTTPS。
- **Cloudflare Tunnel**：边缘自动 HTTPS，源站可以是 HTTP 回环。
- **Tailscale**：`tailscale serve` / `tailscale cert` 可以直接拿到受信任证书，相当于免费的内网 HTTPS。

详见[远程访问](remote-access.md)。
