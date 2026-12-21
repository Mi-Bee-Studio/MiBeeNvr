# NVR phone QR binding — QR code and binding panel layout design

> For #178 (multi-account binding model) and NVR-side binding management. Entry: Web console → Settings → Remote access (P2P panel), top "Scan to bind on phone" card.
> Implementation: `web/src/routes/settings/P2pBindingCard.svelte` (mounted by `P2pPanel.svelte`).

## 1. Goals

- An NVR administrator (admin role) opens Settings and immediately sees a **scannable binding QR code**; the phone app scans it to run the binding verification flow.
- One screen answers three questions: **which code to scan, which NVR local account it binds to, how many accounts are bound / what the quota is**.
- The binding list and "Unbind" sit next to the QR code: re-binding requires clicking unbind on the NVR first, and this is the only unbind entry point.

## 2. Desktop layout (≥ 720px)

```text
┌─ SettingsCard: Scan to bind on phone ────────────────────────────────────────┐
│                                                                              │
│  ┌─────────────────────┐   ┌─ Right info panel ────────────────────────────┐  │
│  │  ╭───────────────╮  │   │ 1. Open MiBee Scout → Remote → Scan to bind   │  │
│  │  │               │  │   │ 2. Scan this QR code; the app verifies the    │  │
│  │  │   QR 208×208  │  │   │    unique binding and quota automatically     │  │
│  │  │  (white/black)│  │   │ 3. To re-bind, unbind here first to free slot │  │
│  │  ╰───────────────╯  │   │                                               │  │
│  │  Authorized account: admin │ Bound 2 / 3 accounts                        │  │
│  │  [Admin authorized] badge  │ (Platform unreachable: amber hint + QR OK)  │  │
│  │  Expires in 4:32  Refresh  │ ┌─────────────────────────────────────────┐ │  │
│  │                            │ │ NVR account admin  App account alice [Unbind] │
│  │                            │ │ NVR account guest1 App account bob   [Unbind] │
│  └─────────────────────┘   │ └─────────────────────────────────────────┘ │  │
│                            └──────────────────────────────────────────────┘  │
└──────────────────────────────────────────────────────────────────────────────┘
```

- **Grid**: `grid-template-columns: minmax(220px, 280px) minmax(0, 1fr)`, gap `1.25rem` (20px).
- **Left QR panel (fixed width 220–280px)**:
  - QR canvas **208×208 px**, `uqr` generates SVG, four-module quiet zone (component sets `viewBox="-4 -4 size+8"`), **always white background `#ffffff` + near-black modules `#111111`** (does not follow light/dark theme, keeps scanning reliable).
  - White rounded frame `padding: 12px; border-radius: 16px; border: 1px solid rgba(148,163,184,.35); box-shadow: 0 4px 14px rgba(15,23,42,.08)`, layered above the card.
  - Below it: `Authorized NVR account: <admin>` + green pill badge "Admin authorized" (`#047857` text / `rgba(16,185,129,.12)` background / `rgba(16,185,129,.3)` border).
  - Next row: `Expires in m:ss` + blue text button "Refresh QR code". After expiry a translucent white overlay covers the QR: "QR code expired" + primary blue (`#2563eb`) button "Refresh QR code".
- **Right info panel (flexible width)**:
  - Three-step ordered list (numbers bold `#2563eb`), `0.875rem`, compact line height.
  - Quota summary: `Bound accounts: {used} / {quota}` (bold). Conditional small hint line below (`0.75rem`, amber `#b45309`):
    - not registered on platform: "Not registered on the platform yet: the first scan binds the current app account first";
    - platform status fetch failed: "Unable to read binding status from the platform; the QR code still works for first-time binding".
  - Binding list: one rounded row (`padding: 10px 12px; border: 1px solid rgba(148,163,184,.28); border-radius: 12px`), left side two columns: `NVR account` (small uppercase label + bold value) and `App account`; right side red-outlined small button "Unbind" (`#dc2626` / `rgba(239,68,68,.4)`). Empty state: dashed-border rounded box "No app accounts are bound to this NVR yet".
  - Unbind confirmation uses the shared `ConfirmDialog` (danger variant): `Unbind "{account}"? This NVR account can then be bound by another app account`.

## 3. Mobile (< 720px)

Single-column stack: QR panel centered (`align-items: center`), steps/quota/list span full width below; long `App account` values wrap with `word-break: break-all` instead of truncating.

## 4. State machine and polling

| State | Display |
|---|---|
| Loading | Skeleton (title bar + 44px placeholder blocks) |
| Load failed | Red error box + "Retry" button |
| First bind (not registered) | QR usable + amber first-bind hint; default quota 3 |
| Registered, platform OK | QR + binding list + `used / quota` |
| Platform unreachable | Keep QR and last list/default quota + amber hint |
| QR expired (5 minutes) | Overlay "QR code expired" + refresh button; local 1s countdown |
| Unbinding | Row unbind button disabled, confirm dialog `loading` |

- Entering the card calls `GET /api/p2p/binding` (generates a new QR + reads platform state).
- Polls `GET /api/p2p/binding/status` every 6 seconds (**does not rotate the QR**); binding list refreshes after phone binding/unbind.
- "Refresh QR code" calls `POST /api/p2p/binding/qr` (new nonce/expiry, old code invalid immediately).
- Unbind calls `POST /api/p2p/binding/unbind {nvr_account}`; the NVR backend exchanges its device key for a device token and calls platform `POST /api/device/bindings/unbind`; on platform failure the UI reports an error and keeps the list unchanged (fail closed).

## 5. QR payload and security

- Payload: `mibee://bind?v=1&d=<device_id>&p=<product_id>&u=<nvr_local_account>&e=<exp_unix>&n=<nonce>&k=<pubkey_b64url>&sig=<sig_b64url>`.
- Signature: device Ed25519 key (`p2p.device_key` / default `<config>.key`) signs
  `mibee-bind-qr:v1:<product>:<device>:<nvr_account>:<exp>:<nonce>:<pubkey>`.
- TTL 5 minutes; RBAC enforces admin role for `/api/p2p*`; the QR only represents the authorization of the **currently signed-in NVR local admin account**.
- The app scans it and first calls `POST /api/enrollment/binding/verify` for secondary verification (unique binding / app account not occupying another slot / quota), then `POST /api/enrollment/qr-bind` to persist; the same local account cannot be bound by another app account until unbound.

## 6. Copy (four languages)

All strings live under the `settings.p2p.bind*` keys in `web/src/lib/i18n/{zh,en,ja,ru}.json` (23 keys); `npm run i18n:check` verifies key sets and placeholders match.
