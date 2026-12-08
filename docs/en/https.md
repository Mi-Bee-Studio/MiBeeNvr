# HTTPS Deployment Guide

> Goal: make the browser open MiBee NVR as a **Secure Context**. This page covers the two shapes — the built-in TLS listener and a TLS-terminating reverse proxy — where the certificate comes from, how each client trusts it, and what HTTPS actually unlocks.

## 1. Why bother with HTTPS

The web UI works fine on `http://<IP>:9090` (recording, playback, HLS / FLV / WS live streams all run), but browsers classify that origin as a **non-secure context** and disable a set of APIs:

| Capability | Used by | HTTP (not localhost) | HTTPS |
|---|---|---|---|
| WebCodecs `VideoDecoder` | Hardware-decoded H.264 / H.265 playback | ❌ unavailable | ✅ |
| `getUserMedia` | Two-way audio, SIP doorbell calls, GB28181 talk | ❌ no microphone | ✅ |
| `navigator.clipboard` | Copy push-out URL / API key | ⚠️ falls back to `execCommand` | ✅ |
| Service Worker | Frontend asset cache and updates (`sw.js`) | ⚠️ browser-dependent | ✅ |
| Transport encryption | BasicAuth, session tokens, recording streams | ❌ plaintext, sniffable on the LAN | ✅ |

> **WebCodecs is the one that matters.** On HTTP, H.265 can only be decoded in software by libde265 WASM: 4K / 2.5K cameras outrun the decoder on ARM-class CPUs and the player degrades into a slideshow — one frame per GOP. H.264 has **no** WASM fallback at all on HTTP and must rely on WebRTC / FLV / HLS instead. With HTTPS both codecs get back on the hardware path.
>
> The other way round: if you only watch low-resolution streams on the LAN and never use the intercom, HTTP remains usable. HTTPS is not a requirement — it is an **unlock**.

## 2. Pick a shape first

| Shape | Certificate source | Good for | Cost |
|---|---|---|---|
| **A. Built-in TLS + self-signed** | Generated locally | No domain, LAN only, single box | Trust the root once per client |
| **B. Built-in TLS + your own cert** | Let's Encrypt / internal CA | You have a domain or an internal PKI | You handle renewal |
| **C. Caddy reverse proxy** | Caddy obtains it | Domain + public IP / DDNS, least effort | One more process, ports 80/443 |
| **D. nginx reverse proxy** | Existing certificate | You already run nginx or a gateway | Many knobs, easy to miss WebSocket / SSE |

The built-in TLS listener is a **second listener**: plain HTTP on `:9090` keeps running, so you can add or drop HTTPS at any time. With a reverse proxy you do **not** need the built-in listener at all — let the proxy terminate TLS and bind the NVR to loopback.

## 3. Shape A: built-in TLS with a self-signed certificate (best for LAN)

### 3.1 Generate the certificate

Browsers have ignored `CN` for years and only look at `subjectAltName` (SAN). **Put every IP and hostname you will browse to into the SAN**, otherwise the other spelling fails with `ERR_CERT_COMMON_NAME_INVALID`.

```bash
sudo install -d -m 700 /var/lib/mibee-nvr/tls
cd /var/lib/mibee-nvr/tls

sudo openssl req -x509 -newkey rsa:2048 -sha256 -days 825 -nodes \
  -keyout nvr.key -out nvr.crt \
  -subj "/CN=mibee-nvr.local" \
  -addext "subjectAltName=DNS:mibee-nvr.local,DNS:mibee-nvr,IP:192.168.1.10"
```

Replace `192.168.1.10` with the NVR's address (add more `IP:` entries if it has several). `-addext` needs OpenSSL 1.1.1+; on older systems write a temporary `.cnf` and pass it with `-config`.

> Validity: iOS / macOS require **user-installed root certificates** to be ≤ 825 days and SHA-256 (public CAs are limited to 398 days for server certificates). 825 days buys you a year and a half; re-sign before it expires.

### 3.2 Enable the built-in TLS listener

```yaml
server:
  listen: "127.0.0.1:9090"   # recommended once HTTPS-only, see §3.4
  tls_listen: ":9443"        # the extra HTTPS listener
  cert_file: /var/lib/mibee-nvr/tls/nvr.crt
  key_file: /var/lib/mibee-nvr/tls/nvr.key
```

```bash
sudo systemctl restart mibee-nvr
journalctl -u mibee-nvr -n 20 | grep -i https   # expect "MiBee NVR HTTPS listening"
```

Browse to `https://192.168.1.10:9443`. The first visit shows a certificate warning, and **the page is not a secure context yet** — clicking through does not reliably unlock WebCodecs (browser policies differ). Import the certificate instead.

> Setting `tls_listen` without `cert_file` / `key_file` fails startup validation with:
> `server.tls_listen ":9443" is set but server.cert_file / server.key_file are missing`.

### 3.3 Import the certificate into the trust store

| Platform | Steps |
|---|---|
| Windows | Double-click `nvr.crt` → Install Certificate → **Local Machine** → "Trusted Root Certification Authorities"; or as admin run `certutil -addstore -f ROOT nvr.crt` |
| macOS | Keychain Access → System → import `nvr.crt` → double-click → Trust → "Always Trust" |
| Linux (system store) | `sudo cp nvr.crt /usr/local/share/ca-certificates/mibee-nvr.crt && sudo update-ca-certificates` |
| Linux (Chrome / Chromium) | Uses NSS: `certutil -d sql:$HOME/.pki/nssdb -A -t "C,," -n "MiBee NVR" -i nvr.crt` |
| Android | Settings → Security → Encryption & credentials → Install a certificate → **CA certificate** (a user certificate; some apps only trust system ones) |
| iOS / iPadOS | Transfer the `.crt` → Settings → General → VPN & Device Management → install profile → **then** Settings → General → About → Certificate Trust Settings → enable "Full Trust" |
| Smart TVs / set-top boxes | Usually cannot import anything → use shape C (public certificate) |

Restart the browser completely afterwards (some platforms need a reboot of the OS). The address bar should show a normal padlock.

### 3.4 Security notes

- With a reverse proxy, or HTTPS-only, bind the plain HTTP listener to loopback: `listen: "127.0.0.1:9090"`. Otherwise the LAN can still bypass TLS by using the HTTP port.
- A self-signed certificate *is* a root CA; leaking its key means anyone can impersonate any site. **Generate one per NVR, scoped to that address**, never reuse it elsewhere.
- Keep the key at mode `600`, owned by the NVR service user, outside any web-served directory.
- Prefer a hostname over an IP (mDNS `mibee-nvr.local`, or a DHCP reservation), so the certificate survives an address change.

## 4. Shape B: built-in TLS with your own certificate

If you already have a domain or an internal CA, point the paths at the real files:

```yaml
server:
  tls_listen: ":9443"
  cert_file: /etc/letsencrypt/live/nvr.example.com/fullchain.pem
  key_file:  /etc/letsencrypt/live/nvr.example.com/privkey.pem
```

Notes:

- **Use `fullchain.pem`** (leaf + intermediates). Desktop browsers often fetch the missing intermediate silently; Android / iOS / media players instead report an incomplete chain.
- **Certificates hot-reload per handshake**: every new TLS handshake reads `cert_file` / `key_file` from disk, so an in-place `certbot renew` takes effect immediately **without restarting** the service (existing connections keep running while new handshakes receive the renewed certificate).
- An internal PKI (mkcert / step-ca / enterprise CA) is less work: sign one certificate for the internal hostname, install the root on clients, skip ACME entirely.
- Still need `:9090` for scripts or ffmpeg that only speak HTTP? Fine — bind it to loopback, or only allow 9443 through the firewall.

## 5. Shape C: Caddy reverse proxy (best for public / DDNS)

Caddy obtains and renews Let's Encrypt certificates automatically and proxies WebSocket out of the box:

```caddyfile
{
    email admin@example.com
}

nvr.example.com {
    reverse_proxy 127.0.0.1:9090 {
        flush_interval -1        # SSE / FLV / HLS: no response buffering
    }
    header {
        Strict-Transport-Security "max-age=31536000"
    }
}
```

- Make sure Caddy can reach ports 80 / 443 (ACME HTTP-01) or configure a DNS-01 plugin; without a public port 80 only DNS-01 works.
- `flush_interval -1` pushes SSE (`/api/events`) and FLV / HLS fragments out immediately. If events arrive in bursts or live latency accumulates, check this first.
- **Do not add `encode`**: the NVR already gzips JSON responses, and a second compression pass is harmful for SSE and streaming fragments.
- Enable HSTS only once you are sure HTTPS stays; start with a short `max-age` (e.g. 300) for a few days.
- Bind the NVR to loopback: `listen: "127.0.0.1:9090"`, so only Caddy can reach the plaintext port.
- In Docker, `127.0.0.1` means the **container's** loopback: either listen on `0.0.0.0:9090` without publishing that port, or put Caddy and the NVR on the same compose network and address it by service name.

## 6. Shape D: nginx reverse proxy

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
    listen 443 ssl;              # nginx < 1.25.1: listen 443 ssl http2;
    http2 on;
    server_name nvr.example.com;

    ssl_certificate     /etc/letsencrypt/live/nvr.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/nvr.example.com/privkey.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_session_cache   shared:SSL:10m;

    client_max_body_size 0;      # model / firmware uploads; the 1m default returns 413

    location / {
        proxy_pass http://127.0.0.1:9090;
        proxy_http_version 1.1;
        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade           $http_upgrade;
        proxy_set_header Connection        $connection_upgrade;

        proxy_buffering off;         # SSE / FLV / HLS low latency
        proxy_request_buffering off; # stream uploads through
        proxy_read_timeout 1h;       # SSE, WebSocket, large recording downloads
        proxy_send_timeout 1h;
    }
}
```

Four things to verify:

1. **`Upgrade` / `Connection`** not forwarded → WebSocket returns 400 and every live tile stays black (only HLS still works).
2. **`proxy_buffering off`** missing → `/api/events` arrives in bursts and FLV stutters.
3. **`client_max_body_size`** too small → model / firmware uploads get 413.
4. **`proxy_read_timeout`** too short (60s default) → long quiet recording downloads or SSE get cut off.

On bandwidth-sensitive links, disable buffering only where it matters:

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

## 7. Ports and protocols

Once TLS is settled, the next question is which ports still need opening or configuring:

| Service | Default port | Change with HTTPS |
|---|---|---|
| Web UI / REST | 9090 (HTTP), 9443 (built-in HTTPS) | Reverse-proxy setups only need 443 |
| WebSocket live / audio / talk / VOD | same as web | The frontend derives `wss://` from `location.protocol`; no config change |
| HLS (`index.m3u8` + fragments) | same as web | Same origin, nothing to do |
| HTTP-FLV | same as web | Requires an unbuffered proxy |
| WebRTC WHEP | signalling on the web port, media over ICE / UDP | Proxies do not carry media; cross-subnet needs STUN / TURN (see [Remote Access](remote-access.md)) |
| P2P remote access | outbound WSS + relay | Unaffected by the proxy; already end-to-end encrypted |
| RTSP output | 8554 | **Plaintext** — never expose it publicly |
| FTP | 2121 | **Cannot be reverse-proxied**; direct or over VPN |
| SRT / RTMP ingest | 9000 / 1935 | Unrelated to web TLS; SRT has its own `tls_cert` / `tls_key` |
| WebDAV | same as web (`/dav/`) | Follows the page protocol |
| DLNA | 49152 | LAN discovery, TLS usually unnecessary |

## 8. Behaviour behind a reverse proxy

- **Client IP**: the NVR logs and rate limiter see the proxy address. nginx sends `X-Forwarded-For`, but the NVR does not parse it today — check the proxy access log when hunting for who is hammering the API.
- **`server.advertise_url`**: this is the base URL ONVIF cameras use to POST event notifications (`wsnt:Notify`). After enabling HTTPS, set it to the externally reachable `https://...` or push events fail and the camera falls back to polling.
- **Session tokens**: issued by the NVR itself, independent of TLS. A service restart re-signs them, so browsers must log in again — automation scripts should refresh the token after every deploy.
- **CSP**: the policy the NVR sends is `connect-src 'self' ws: wss:`, so `wss://` works without code changes.
- **Gateway / iframe deployments**: unified gateways such as fnOS talk over a Unix socket, not the TCP TLS listener, so they are unaffected by this page.
- **Sub-path proxying**: serving under `https://host/nvr/` needs extra rewriting; a whole host or a dedicated subdomain is much safer.

## 9. Client trust matrix

| Client | Self-signed | Internal CA | Public CA (Let's Encrypt) |
|---|---|---|---|
| Windows / macOS browsers | ✅ manual trust | ✅ | ✅ |
| Android Chrome | ✅ user certificate | ✅ (device policy permitting) | ✅ |
| iOS / iPadOS Safari | ⚠️ profile + full trust required | ⚠️ same | ✅ |
| Smart TVs / old devices | ❌ usually cannot import | ⚠️ model-dependent | ✅ |
| Home Assistant | ✅ CA must go into the container trust store | ✅ | ✅ |
| Mobile apps | Depends on whether the app trusts user CAs | ⚠️ | ✅ |

Rule of thumb: **a couple of phones and laptops → self-signed is fine; TVs, guests, or smart-home integrations → go for a real certificate (Caddy is the least work).**

## 10. Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `ERR_CERT_AUTHORITY_INVALID` | Root certificate not installed | Import per §3.3 and restart the browser |
| `ERR_CERT_COMMON_NAME_INVALID` | SAN lacks the hostname / IP you used | Re-sign with that name in the SAN |
| Page loads but H.265 is still a slideshow | Not a secure context | In DevTools check `window.isSecureContext` and `typeof VideoDecoder`; `false` / `undefined` means the certificate is not actually trusted |
| Intercom button does nothing | `getUserMedia` refused | Same check first, then the browser microphone permission |
| WebSocket 400 / all tiles black | Proxy drops `Upgrade` | Add `proxy_set_header Upgrade/Connection` |
| `/api/events` arrives in bursts | Proxy buffering | `proxy_buffering off` / Caddy `flush_interval -1` |
| 413 on large uploads | Proxy body limit | `client_max_body_size 0` |
| `tls: failed to find any PEM data` | Wrong format (DER / PFX) or wrong path | Convert to PEM, verify path and read permission |
| Service exits with `tls_listen ... cert_file ... missing` | Incomplete YAML | Add `cert_file` / `key_file` |
| Certificate expired | Renewal forgotten | `openssl x509 -enddate -noout -in nvr.crt`; wire up a renewal hook |

## 11. Verification checklist

```bash
# 1. Listeners are up
sudo ss -ltnp | grep -E '9090|9443'

# 2. Chain and validity
openssl s_client -connect 192.168.1.10:9443 -servername mibee-nvr.local </dev/null 2>/dev/null \
  | openssl x509 -noout -subject -dates -ext subjectAltName

# 3. API reachable
curl -sS -o /dev/null -w '%{http_code}\n' https://192.168.1.10:9443/api/health
```

In the browser:

- [ ] Console: `window.isSecureContext === true`
- [ ] Console: `typeof VideoDecoder !== 'undefined'`
- [ ] Network → WS: `wss://.../stream/ws` returns `101`
- [ ] H.265 camera tiles are smooth (no longer one still frame per GOP)
- [ ] Two-way audio prompts for the microphone
- [ ] A phone opens it without warnings (after installing the certificate)

## 12. How this relates to remote access

- **P2P**: the transport is end-to-end encrypted and needs no public certificate; but the **browser page** still obeys secure-context rules, so the tunnel exit must serve HTTPS to unlock WebCodecs / intercom.
- **Cloudflare Tunnel**: HTTPS at the edge, the origin can stay on HTTP loopback.
- **Tailscale**: `tailscale serve` / `tailscale cert` hand you a trusted certificate — effectively free LAN HTTPS.

See [Remote Access](remote-access.md) for the full comparison.
