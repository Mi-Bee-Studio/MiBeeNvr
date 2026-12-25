/**
 * Base HTTP client — auth, generic fetch wrappers
 */
import { t } from '$lib/i18n';
import { APP_BASE } from '$lib/base-path';

// Session token storage.
//
// The browser holds a stateless HMAC-signed session token (issued by
// /api/auth/login or /api/setup). It is kept in localStorage (NOT sessionStorage)
// so that opening a new tab or restarting the browser does NOT force a re-login.
// localStorage is shared across same-origin tabs, which is exactly the behavior
// users expect from an NVR dashboard.
//
// The token NEVER contains the password — only a username + expiry, signed by
// the server with a per-process pepper. See internal/middleware/token.go for the
// signing/verification scheme. Sliding renewal happens transparently: when the
// server sees a token nearing expiry it returns a fresh one in the
// X-Renewed-Token response header, and apiRequest swaps it in here.
const TOKEN_KEY = 'mibee_nvr_token';
// Renewed-token response header (must match internal/middleware/token.go).
const RENEWED_TOKEN_HEADER = 'X-Renewed-Token';
// Must match internal/middleware/token.go: the renewed token's absolute expiry.
const RENEWED_TOKEN_EXPIRES_HEADER = 'X-Renewed-Token-Expires-At';
// Mirror of middleware.TokenTTL; used only when the server omits an expiry.
const SESSION_TTL_MS = 2 * 60 * 60 * 1000;
// sessionStorage flag marking an EXPLICIT logout. The token TTL is 2h with
// sliding renewal only on live requests, so a window backgrounded past the TTL
// (e.g. the fnOS desktop app minimized overnight) wakes up unauthenticated and
// must re-mint via gateway SSO instead of hitting the login wall. An explicit
// logout must NOT be auto-bounced back in by that recovery path — the flag
// says "the user chose to leave" and survives reloads within the window
// (sessionStorage), while a fresh window/app relaunch starts clean and resumes
// SSO as before.
const LOGOUT_FLAG = 'mibee_nvr_logged_out';
// Event dispatched by an external session refresher (the wall kiosk watchdog)
// right after writing a fresh token to localStorage. A browser tab's active
// WebCodecs streams are opened with ?token=<oldToken> and stop retrying once
// they hit their offline cap, so merely replacing localStorage is not enough:
// reload the document to re-handshake every stream with the new token.
export const TOKEN_REFRESH_EVENT = 'mibee-nvr-token-updated';

if (typeof window !== 'undefined') {
  window.addEventListener(TOKEN_REFRESH_EVENT, () => {
    window.location.reload();
  });
}

export interface AuthCredentials {
  username: string;
  password: string;
}

export interface LoginResponse {
  status: string;
  token?: string;
  expires_at?: string;
}

export interface ApiError {
  error: string;
  code?: string;
}

// API error with machine-readable code for i18n mapping
export class ApiRequestError extends Error {
  constructor(
    message: string,
    public code?: string,
    // Seconds until the auth lockout lifts (RATE_LIMITED responses only).
    // The login page turns this into a localized "wait N minutes" hint.
    public retryAfterSeconds?: number,
  ) {
    super(message);
    this.name = 'ApiRequestError';
  }
}

export interface HealthCheck {
  status: 'ok' | 'warning' | 'error';
  message?: string;
}

export interface HealthResponse {
  status: 'ok' | 'degraded' | 'unhealthy';
  checks: Record<string, HealthCheck>;
  uptime: string;
  setup_required?: boolean;
  // True only when the backend considers this request "local": a loopback
  // connection (RemoteAddr 127.0.0.1/::1) with a loopback Host header and no
  // proxy/gateway headers, AND auth.local_bypass enabled. The SPA uses it to
  // skip the login page for local access.
  local_access?: boolean;
  // True when this request arrived through the unified gateway with a
  // verified NAS identity. The SPA suppresses its Authorization header
  // exactly when this is set (#938) — see getAuthHeader().
  gateway?: boolean;
  // True when that gateway identity is a NAS admin — the only identity the
  // gateway SSO endpoint mints a session for. A non-admin gateway identity
  // authorizes nothing on the NVR; the SPA must then carry its own session
  // token via ?token= (see gatewayAuthUrl) instead of relying on SSO (#1148).
  gateway_admin?: boolean;
}

export interface SystemStats {
  cpu: {
    total: number;
    idle: number;
    iowait: number;
  };
  memory: {
    total: number;
    available: number;
    process_rss: number;
  };
  network: {
    bytes_sent: number;
    bytes_recv: number;
  };
  load?: {
    one: number;
    five: number;
    fifteen: number;
  };
  disk?: {
    path: string;
    total_bytes: number;
    free_bytes: number;
    used_pct: number;
    watermark_pct: number;
    status: 'ok' | 'high' | 'unknown';
  };
  uptime: string;
  timestamp: number;
  // DB write-transaction panel (#759); nil until two poll samples exist.
  db?: {
    sources: Array<{
      name: string;
      total: number;
      per_second: number;
      avg_ms: number;
    }>;
  };
}

// --- Session token storage (localStorage) ---------------------------------

interface StoredSession {
  token: string;
  expiresAt: number; // epoch ms
}

function readSession(): StoredSession | null {
  try {
    const raw = localStorage.getItem(TOKEN_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as StoredSession;
    if (!parsed || typeof parsed.token !== 'string' || typeof parsed.expiresAt !== 'number') {
      return null;
    }
    return parsed;
  } catch (e) {
    console.warn('Failed to parse stored session:', e);
    return null;
  }
}

// Store the session token returned by /api/auth/login (or /api/setup). The
// token is kept in localStorage so the session survives new tabs and browser
// restarts. expiresAt is the absolute epoch-ms expiry (from the server's
// expires_at RFC3339 field, or Date.now()+fallback if absent).
export function storeToken(token: string, expiresAtIso?: string): void {
  let expiresAt: number;
  if (expiresAtIso) {
    const t = Date.parse(expiresAtIso);
    expiresAt = Number.isNaN(t) ? Date.now() + SESSION_TTL_MS : t;
  } else {
    expiresAt = Date.now() + SESSION_TTL_MS;
  }
  const session: StoredSession = { token, expiresAt };
  localStorage.setItem(TOKEN_KEY, JSON.stringify(session));
  // Any successful token mint means the user is (back) in — drop the explicit
  // logout marker so wake-up SSO recovery resumes for this window.
  sessionStorage.removeItem(LOGOUT_FLAG);
}

// Get the raw session token, or null if absent/expired. Expired tokens are
// purged on read so a stale localStorage entry doesn't fool isAuthenticated().
export function getToken(): string | null {
  const s = readSession();
  if (!s) return null;
  if (Date.now() >= s.expiresAt) {
    // Locally expired — clear it so the next navigation goes to login cleanly.
    localStorage.removeItem(TOKEN_KEY);
    return null;
  }
  return s.token;
}

// Force a re-login from anywhere (raw fetches outside the api client, e.g.
// the WebRTC WHEP exchange): clears the stale token and routes to the login
// page. Exported so media players that bypass apiRequest() can share the
// exact 401 semantics — without this a token invalidated by a server restart
// left them retrying forever on dead credentials, rendering black tiles.
export function forceRelogin(): void {
  clearToken();
  window.location.hash = '#/login';
}

// Clear the stored session token (logout).
export function clearToken(): void {
  localStorage.removeItem(TOKEN_KEY);
}

// Silently swap in a renewed token delivered via the X-Renewed-Token response
// header, preserving the original expiry scheme. No-op when the header is absent
// or the value looks invalid.
function maybeApplyRenewedToken(response: Response): void {
  const renewed = response.headers.get(RENEWED_TOKEN_HEADER);
  if (!renewed) return;
  // The server just minted a token with a FULL TTL. Keeping the previous
  // expiresAt here made getToken() purge the still-valid token at the old
  // deadline (the "logged out after a while" bug): adopt the server expiry,
  // or fall back to a full TTL when an older server sends only the token.
  const expiryHeader = response.headers.get(RENEWED_TOKEN_EXPIRES_HEADER);
  const parsedExpiry = expiryHeader ? Date.parse(expiryHeader) : NaN;
  const expiresAt = Number.isNaN(parsedExpiry) ? Date.now() + SESSION_TTL_MS : parsedExpiry;
  localStorage.setItem(TOKEN_KEY, JSON.stringify({ token: renewed, expiresAt } as StoredSession));
}

// Local-access bypass state. When true, the browser is running on the machine
// that hosts the NVR itself AND the operator enabled auth.local_bypass: the
// backend then skips credential checks for loopback requests with no
// proxy/gateway headers, and the SPA mirrors that by skipping the login page.
// (The exact gate lives in internal/middleware/auth.go — IsLocalIP only
// matches loopback, HasProxyHeaders blocks proxied requests, and the provider
// toggles on auth.local_bypass.)
let localBypass = false;

// Whether the current page load is served through the unified gateway (the
// request to /api/health carried a gateway-verified NAS identity; see the
// `gateway` field). Behind the gateway an Authorization header is hijacked by
// the gateway as ITS session credential, so API calls must go headerless and
// ride the forwarded identity instead. Direct access to the same listener
// (which a base-path deployment also serves — same document, same prefix)
// must send the Bearer token. The old inference "base path configured ⇒
// gateway" broke every direct login on such deployments: login succeeded,
// the first authenticated call came back headerless, 401'd, and the route
// guard bounced the user back to the login page in a loop (#938).
let gatewayFronted = false;
// True when the gateway identity seen at boot is a NAS ADMIN (health
// `gateway_admin`, #1148). Only admins get a gateway SSO session; a
// non-admin identity must carry its own NVR session token — via ?token= on
// API calls (see gatewayAuthUrl) since the Authorization header stays
// suppressed under any gateway fronting.
let gatewayAdmin = false;

// Query /api/health (public) to learn whether the backend considers the current
// request local (see /api/health local_access), and whether it arrived through
// the unified gateway (see /api/health gateway). Called once during app
// bootstrap, before the router gates on isAuthenticated(). Bounded by a 3s
// timeout so a hung backend cannot block mount() forever. If the health probe
// fails, gatewayFronted stays false and API calls send the Bearer header —
// correct for every deployment except a gateway whose session is dead, which
// is already the guarded-reload path.
export async function checkLocalBypass(): Promise<boolean> {
  try {
    const health = await healthCheck(AbortSignal.timeout(3000));
    if (health.local_access) {
      localBypass = true;
    }
    gatewayFronted = health.gateway === true;
    gatewayAdmin = health.gateway_admin === true;
  } catch {
    // Health check failed or timed out — leave localBypass false; the login
    // page will show.
  }
  return localBypass;
}

// Whether the current page load is fronted by the unified gateway (see
// gatewayFronted above). Exported for tests.
export function isGatewayFronted(): boolean {
  return gatewayFronted;
}

// Whether the fronting gateway identity is a NAS admin (see gatewayAdmin
// above). Exported for tests.
export function isGatewayAdmin(): boolean {
  return gatewayAdmin;
}

// Auth for API fetches under gateway fronting, by identity:
//   - direct access: no change — the Bearer header applies (see getAuthHeader)
//   - gateway admin: no change — the gateway SSO session authorizes every
//     request; a token in the URL would only leak into gateway logs
//   - gateway NON-admin: the suppressed Bearer header and the absent SSO
//     identity would leave every call unauthenticated (the exact #1148
//     bounce loop), so the session token rides as ?token= instead — the
//     same channel WS/FLV/WHEP players already use through the gateway.
//     Tradeoff: the token becomes visible in gateway access logs; mbs_
//     tokens are 2h HMACs with server-side revocation, so exposure is
//     bounded.
function gatewayAuthUrl(url: string): string {
  if (!gatewayFronted || gatewayAdmin) return url;
  return appendAuthToken(url);
}

// Check if user is authenticated (has a non-expired session token, OR the
// browser is running on the NVR host machine and local access is bypassed).
export function isAuthenticated(): boolean {
  return getToken() !== null || localBypass;
}

// Whether the current browser session rides the auth.local_bypass loopback
// exemption — there is no credential session to log out of, so the UI hides
// the logout entry in this state (issue #516).
export function isLocalBypass(): boolean {
  return localBypass;
}

// Parse an API response body as JSON, tolerating the plain-text auth
// rejection a fronting unified gateway produces: HTTP 200 + body "invalid
// token". Primary cause (fixed separately): the fnOS gateway treats any
// Authorization header as its own credential — getAuthHeader() now omits the
// header entirely in gateway mode. This layer remains as resilience for the
// gateway's other plain-text refusals (dead desktop session; transient
// per-request bounces — observed live 2026-09-20 with sibling requests
// succeeding in the same millisecond). A bare response.json() throws a raw
// SyntaxError ("Unexpected token 'i'", field-reported) that no caller
// handles. Here the text is read first and parsed; a plain-text body on an
// OK status is the proxy speaking. Callers pass a refetch closure so early
// rejections are retried with growing delays, and only when every retry
// also refuses does this surface as a typed error + global event (App
// re-bootstraps with one guarded reload).
const GATEWAY_BOUNCE_RETRY_DELAYS_MS = [1200, 3000];

function dispatchGatewayAuth(body: string): void {
  window.dispatchEvent(
    new CustomEvent('nvr-gateway-auth', {
      detail: { body: body.slice(0, 120) },
    }),
  );
}

type JsonAttempt<T> = { ok: true; value: T } | { ok: false; gatewayBody?: string };

async function attemptParse<T>(response: Response): Promise<JsonAttempt<T>> {
  const text = await response.text();
  try {
    return { ok: true, value: JSON.parse(text) as T };
  } catch {
    const trimmed = text.trim();
    // Gateway-auth signature: short printable plain text (the NVR itself
    // always answers JSON — a plain body on an OK status is the proxy
    // speaking). Binary/control-character junk is just a bad payload.
    const printable =
      trimmed.length > 0 && trimmed.length <= 256 && ![...trimmed].some((ch) => ch < ' ' || ch === '\x7f');
    if (printable && !trimmed.startsWith('{') && !trimmed.startsWith('[')) {
      return { ok: false, gatewayBody: trimmed };
    }
    return { ok: false };
  }
}

export async function readJson<T>(response: Response, refetch?: () => Promise<Response>): Promise<T> {
  let attempt = await attemptParse<T>(response);
  if (!attempt.ok && attempt.gatewayBody !== undefined && refetch) {
    for (const delayMs of GATEWAY_BOUNCE_RETRY_DELAYS_MS) {
      await new Promise((resolve) => setTimeout(resolve, delayMs));
      attempt = await attemptParse<T>(await refetch());
      if (attempt.ok || attempt.gatewayBody === undefined) break;
    }
  }
  if (attempt.ok) return attempt.value;
  if (attempt.gatewayBody !== undefined) {
    dispatchGatewayAuth(attempt.gatewayBody);
    throw new ApiRequestError(t('api.gatewayRejected', { body: attempt.gatewayBody.slice(0, 60) }), 'GATEWAY_AUTH');
  }
  throw new ApiRequestError(t('api.badJson'), 'BAD_JSON');
}

// Get the Authorization header value for API calls: "Bearer <session-token>".
// Returns null when the current page load is fronted by the unified gateway
// (fnOS "/app/mibee-nvr"): the gateway interprets ANY Authorization header as
// ITS OWN session credential and answers the NVR's bearer token with 200 +
// "invalid token" (verified live 2026-09-20: identical endpoint — with the
// header bounces, without it succeeds, because the gateway forwards its own
// verified NAS identity and the NVR authorizes on that). Query-param auth
// (?token=) is unaffected — WS/FLV/WHEP players keep using getTokenForUrl(),
// and under a NON-admin gateway identity API calls use it too (gatewayAuthUrl,
// #1148): there is no SSO identity to authorize the request.
//
// The discriminator is the /api/health `gateway` flag (set per request by the
// backend from its verified gateway-identity context), NOT the base path: a
// base-path deployment serves direct access from the same listener with the
// same injected document, and direct access REQUIRES the Bearer header —
// gating on APP_BASE left direct logins bouncing back to the login page (#938).
export function getAuthHeader(): string | null {
  if (gatewayFronted) return null;
  const token = getToken();
  if (!token) return null;
  return `Bearer ${token}`;
}

// Get just the session token, for use as a ?token= query parameter where
// headers cannot be set (WebSocket upgrades, sendBeacon telemetry). The backend
// auth middleware accepts ?token=mbs_... on the same path as the Bearer header.
export function getTokenForUrl(): string | null {
  return getToken();
}

// Append the session token as a ?token= query param for fetchers that cannot
// set headers (EventSource, <video src>, <a download>, hls.js). The auth
// middleware accepts ?token=mbs_... on the same paths as the Bearer header.
export function appendAuthToken(url: string): string {
  const token = getTokenForUrl();
  if (!token) return url;
  return url + (url.includes('?') ? '&' : '?') + 'token=' + encodeURIComponent(token);
}

// API base URL: runtime base path (reverse-proxy / unified-gateway prefix,
// e.g. fnOS "/app/mibee-nvr") + "/api". Empty prefix keeps "/api" unchanged.
export const API_BASE = `${APP_BASE}/api`;

// Generic API request function
export async function apiRequest<T>(endpoint: string, options: RequestInit = {}): Promise<T> {
  const url = gatewayAuthUrl(`${API_BASE}${endpoint}`);

  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  };
  if (options.headers) {
    // HeadersInit may be a Headers object, an array of [name, value] tuples, or
    // a plain record — normalize each form into the mutable record so the
    // Authorization header can be added below.
    if (options.headers instanceof Headers) {
      options.headers.forEach((v, k) => {
        headers[k] = v;
      });
    } else if (Array.isArray(options.headers)) {
      for (const [k, v] of options.headers) {
        headers[k] = v;
      }
    } else {
      Object.assign(headers, options.headers);
    }
  }

  const authHeader = getAuthHeader();
  if (authHeader) {
    headers['Authorization'] = authHeader;
  }

  // Default 30s timeout so a hung backend (e.g. ONVIF SOAP call blocked by a
  // slow/minimal device) cannot leave every loading spinner spinning forever.
  // A caller-supplied signal (e.g. abort on unmount) always takes precedence.
  const doFetch = (): Promise<Response> =>
    fetch(url, {
      ...options,
      headers,
      signal: options.signal ?? AbortSignal.timeout(30000),
    });
  let response: Response;
  try {
    response = await doFetch();
  } catch (e) {
    if (e instanceof DOMException && (e.name === 'TimeoutError' || e.name === 'AbortError')) {
      throw new ApiRequestError('Request timed out', 'TIMEOUT');
    }
    throw e;
  }

  // Detect Service Worker offline response (SW returns 503 when network fails)
  if (response.status === 503) {
    window.dispatchEvent(new CustomEvent('nvr-api-offline'));
  }

  // Sliding renewal: a token nearing expiry causes the middleware to mint a
  // fresh one and return it here. Swap it into localStorage transparently.
  maybeApplyRenewedToken(response);

  if (!response.ok) {
    // 401 → session expired or invalid credentials → force re-login
    if (response.status === 401) {
      clearToken();
      window.location.hash = '#/login';
      throw new ApiRequestError('Session expired', 'AUTH_EXPIRED');
    }
    const errorData = await response.json().catch(() => ({ error: 'Unknown error' }));
    const apiErr = errorData as ApiError;
    if (response.status === 429) {
      const retry = (errorData as { retry_after_seconds?: number }).retry_after_seconds;
      throw new ApiRequestError(
        apiErr.error || `HTTP ${response.status}`,
        apiErr.code || 'RATE_LIMITED',
        typeof retry === 'number' ? retry : undefined,
      );
    }
    throw new ApiRequestError(apiErr.error || `HTTP ${response.status}`, apiErr.code);
  }

  return readJson<T>(response, doFetch);
}

// Generic API request for blob responses (e.g. file downloads)
export async function apiRequestBlob(endpoint: string, options: RequestInit = {}): Promise<Blob> {
  const url = gatewayAuthUrl(`${API_BASE}${endpoint}`);

  const headers: HeadersInit = {};
  const authHeader = getAuthHeader();
  if (authHeader) {
    headers['Authorization'] = authHeader;
  }

  let response: Response;
  try {
    response = await fetch(url, { ...options, headers, signal: options.signal ?? AbortSignal.timeout(30000) });
  } catch (e) {
    if (e instanceof DOMException && (e.name === 'TimeoutError' || e.name === 'AbortError')) {
      throw new Error('Request timed out');
    }
    throw e;
  }
  // Sliding renewal applies to blob responses too (e.g. snapshot downloads).
  maybeApplyRenewedToken(response);
  if (!response.ok) {
    if (response.status === 401) {
      clearToken();
      window.location.hash = '#/login';
      throw new Error('Session expired');
    }
    throw new Error(`HTTP ${response.status}`);
  }
  return response.blob();
}

// HEAD request that returns a single response header value (or null when the
// header is absent or the request fails). Used for cheap codec probing before
// committing to a playback path — e.g. reading X-Timelapse-Codec to decide
// between <video> (H.264/H.265) and the JPEG frame cycler (MJPEG/mjpa).
//
// Non-OK responses (including 404) resolve to null rather than throwing, so
// callers can treat "unknown codec" and "no merged file" identically.
export async function apiHeadHeader(
  endpoint: string,
  headerName: string,
  options: RequestInit = {},
): Promise<string | null> {
  const url = gatewayAuthUrl(`${API_BASE}${endpoint}`);
  const headers: HeadersInit = {};
  const authHeader = getAuthHeader();
  if (authHeader) {
    headers['Authorization'] = authHeader;
  }
  try {
    const response = await fetch(url, {
      ...options,
      method: 'HEAD',
      headers,
      signal: options.signal ?? AbortSignal.timeout(10000),
    });
    if (!response.ok) return null;
    return response.headers.get(headerName);
  } catch {
    return null;
  }
}

// Login endpoint.
//
// The server validates user:pass via bcrypt and returns a stateless signed
// session token which we persist — the browser then NEVER holds the password
// again. This is the core security improvement over the old
// base64(user:pass)-in-sessionStorage scheme.
//
// Credentials travel as the classic Basic header on direct access, but as a
// JSON body behind a unified gateway (fnOS "/app/mibee-nvr"): the gateway
// claims ANY Authorization header as its own session credential and answers
// it with 200 + "invalid token" (#865), which would dead-end the login form
// after an explicit logout. The server accepts both forms.
export async function login(username: string, password: string, signal?: AbortSignal): Promise<LoginResponse> {
  const doFetch = (): Promise<Response> =>
    fetch(`${API_BASE}/auth/login`, {
      method: 'POST',
      ...(APP_BASE
        ? {
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password }),
          }
        : {
            headers: { Authorization: `Basic ${btoa(`${username}:${password}`)}` },
          }),
      signal,
    });
  const response = await doFetch();

  if (!response.ok) {
    const errorData = await response.json().catch(() => ({ error: 'Invalid credentials' }));
    // Check for setup required (no password configured)
    if ((errorData as ApiError).code === 'SETUP_REQUIRED') {
      throw new Error('setup_required');
    }
    // Auth lockout (429): the server rejects even correct credentials until
    // the window lifts. Carry retry_after_seconds so the login page can say
    // "wait N minutes" instead of a generic failure — an empty-bodied 429 was
    // exactly what looked like "auth keeps failing" after an upgrade.
    if (response.status === 429) {
      const retry = (errorData as { retry_after_seconds?: number }).retry_after_seconds;
      throw new ApiRequestError(
        (errorData as ApiError).error || 'Too many failed attempts',
        'RATE_LIMITED',
        typeof retry === 'number' ? retry : undefined,
      );
    }
    throw new Error((errorData as ApiError).error || 'Invalid credentials');
  }

  const data = await readJson<LoginResponse>(response, doFetch);

  // Store the signed session token (NOT the password). expires_at drives local
  // expiry so isAuthenticated() can short-circuit without a round-trip.
  if (data.token) {
    storeToken(data.token, data.expires_at);
  }

  return data;
}

// Logout
export function logout(): void {
  sessionStorage.setItem(LOGOUT_FLAG, '1');
  clearToken();
  window.location.hash = '#/login';
}

// Unified-gateway session bootstrap (fnOS SSO, #394).
//
// On boot, when no session token is stored, the SPA asks the NVR to mint one
// via the gateway: inside the fnOS desktop the request arrives through the
// fnOS unified gateway with a verified NAS-admin identity and returns a normal
// signed session token — the user never sees the login page. Accessed
// directly on the NVR port there is no gateway identity, the endpoint 401s,
// and the app falls back to the regular login form. Must run BEFORE mount so
// the synchronous isAuthenticated() route gate sees the stored token.
export async function tryGatewaySession(): Promise<boolean> {
  if (getToken()) return true;
  // Explicit logout wins over gateway SSO: never bounce the user straight
  // back into a session they chose to end. The flag is cleared by the next
  // successful storeToken (manual login) and by a fresh window (sessionStorage).
  if (sessionStorage.getItem(LOGOUT_FLAG)) return false;
  try {
    const doFetch = (): Promise<Response> =>
      fetch(`${API_BASE}/auth/gateway-session`, {
        signal: AbortSignal.timeout(5000),
      });
    const response = await doFetch();
    if (!response.ok) return false;
    const data = await readJson<LoginResponse>(response, doFetch);
    if (!data.token) return false;
    storeToken(data.token, data.expires_at);
    return true;
  } catch {
    return false;
  }
}

// Health check (no auth required)
export async function healthCheck(signal?: AbortSignal): Promise<HealthResponse> {
  const response = await fetch(`${API_BASE}/health`, { signal });
  return readJson(response, () => fetch(`${API_BASE}/health`, { signal }));
}

// System stats endpoint
export async function getSystemStats(signal?: AbortSignal): Promise<SystemStats> {
  return apiRequest<SystemStats>('/stats/system', { signal });
}

// Resource budget snapshot (#1221/#1230): the tier this host resolved to, why,
// and the numbers storage/merge/HLS received at startup.
export interface ResourceBudget {
  tier: string;
  gomemlimit: number;
  sqlite_cache_mb: number;
  read_pool: number;
  merge_buffer_bytes: number;
  gop_buffer_bytes: number;
  hls_max_streams: number;
  io_budget_bytes_per_sec: number;
}

export interface ResourceProbe {
  mem_total: number;
  mem_available: number;
  swap_total: number;
  cgroup_limit: number;
  cpus: number;
}

export interface ResourceReport {
  tier: string;
  source: string;
  budget: ResourceBudget;
  probe: ResourceProbe;
}

// System health panel (#1233): tier/budget, process, disk, camera states and
// the anonymous RUM counters.
export interface SystemHealthPanel {
  tier: string;
  source: string;
  budget: ResourceBudget;
  mem_total: number;
  mem_available: number;
  rss_bytes: number;
  goroutines: number;
  disk_free_bytes: number;
  disk_total_bytes: number;
  storage_root: string;
  cameras_total: number;
  cameras_by_status: Record<string, number>;
  rum_total: number;
  rum_by_type: Record<string, number>;
}

export async function getSystemHealthPanel(signal?: AbortSignal): Promise<SystemHealthPanel> {
  return apiRequest<SystemHealthPanel>('/system/health-panel', { signal });
}

export async function getSystemResources(signal?: AbortSignal): Promise<ResourceReport> {
  return apiRequest<ResourceReport>('/system/resources', { signal });
}

// Camera batch operations (#1225): one asynchronous job per action, with
// per-item results the UI polls until the job completes.
export type CameraBatchStatus = 'pending' | 'running' | 'ok' | 'failed' | 'skipped';

export interface CameraBatchItem {
  id: string;
  status: CameraBatchStatus;
  error?: string;
}

export interface CameraBatchJob {
  job_id: string;
  action: string;
  total: number;
  done: number;
  complete: boolean;
  items: CameraBatchItem[];
}

export interface CameraBatchSubmit {
  job_id: string;
  accepted: string[];
  rejected: { id: string; reason: string }[];
}

export async function batchCameras(
  action: string,
  ids: string[],
  params: Record<string, unknown> = {},
): Promise<CameraBatchSubmit> {
  return apiRequest<CameraBatchSubmit>('/cameras/batch', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action, ids, params }),
  });
}

// First-run wizard (#1231): host tier, fleet size, storage headroom and the
// recommended defaults, plus a completion flag that survives logins.
export interface SetupGuide {
  completed: boolean;
  environment: { tier: string; source: string; mem_total: number; heap_limit: number; cpus: number };
  cameras: { count: number; sample_encoding: string };
  storage: { root: string; free_bytes: number; total_bytes: number };
  security: { https_enabled: boolean };
  recommendation: { protocol: string; recording: boolean; reason: string };
}

export async function getSetupGuide(): Promise<SetupGuide> {
  return apiRequest<SetupGuide>('/setup/guide');
}

export async function completeSetup(): Promise<{ completed: boolean }> {
  return apiRequest('/setup/complete', { method: 'POST' });
}

// Share clips (#1218): cut a segment (pure-Go remux) and mint an expiring link.
export interface ClipInfo {
  id: string;
  recording_id: string;
  status: 'pending' | 'running' | 'done' | 'failed';
  start_ms: number;
  end_ms: number;
  actual_start_ms: number;
  duration_ms: number;
  size_bytes: number;
  error?: string;
}

export async function createClip(
  recordingId: string,
  startMs: number,
  endMs: number,
): Promise<{ clip_id: string; status: string }> {
  return apiRequest('/clips', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ recording_id: recordingId, start_ms: startMs, end_ms: endMs }),
  });
}

export async function createClipRange(
  cameraId: string,
  startAt: string,
  endAt: string,
): Promise<{ clip_id: string; status: string }> {
  return apiRequest('/clips', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ camera_id: cameraId, start_at: startAt, end_at: endAt }),
  });
}

export async function getClip(clipId: string): Promise<ClipInfo> {
  return apiRequest<ClipInfo>(`/clips/${encodeURIComponent(clipId)}`);
}

export async function shareClip(
  clipId: string,
  ttlSeconds: number,
  maxDownloads: number,
): Promise<{ token: string; url: string; expires_at: string }> {
  return apiRequest(`/clips/${encodeURIComponent(clipId)}/share`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ttl_seconds: ttlSeconds, max_downloads: maxDownloads }),
  });
}

export async function getCameraBatchJob(jobId: string): Promise<CameraBatchJob> {
  return apiRequest<CameraBatchJob>(`/cameras/batch/${encodeURIComponent(jobId)}`);
}

// Self-signed TLS (#1215): HTTPS is what unlocks WebCodecs / Service Workers
// on LAN-only deployments, so the settings page can mint and install a cert.
export interface TLSCertInfo {
  cert_path: string;
  key_path: string;
  common_name: string;
  sans: string[];
  not_before: string;
  not_after: string;
  sha256_fingerprint: string;
}

export interface TLSStatus {
  enabled: boolean;
  listen: string;
  cert_file: string;
  key_file: string;
  cert?: TLSCertInfo;
}

export async function getTLSStatus(): Promise<TLSStatus> {
  return apiRequest<TLSStatus>('/settings/tls');
}

export async function generateSelfSignedTLS(opts: {
  extra_hosts?: string[];
  overwrite?: boolean;
}): Promise<{ restart_required: boolean; listen: string; cert: TLSCertInfo }> {
  return apiRequest('/settings/tls/selfsigned', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(opts),
  });
}

export async function downloadTLSCert(): Promise<Blob> {
  return apiRequestBlob('/settings/tls/cert');
}

// Setup response
export interface SetupResponse {
  status: string;
  token: string;
  expires_at?: string;
}

// First-time setup endpoint (no auth required)
export async function setupApi(
  username: string,
  password: string,
  language?: string,
  storagePath?: string,
  setupCode?: string,
): Promise<SetupResponse> {
  const body: Record<string, string> = { username, password };
  if (language) body.language = language;
  if (storagePath) body.storage_path = storagePath;
  if (setupCode) body.setup_code = setupCode;

  const doFetch = (): Promise<Response> =>
    fetch(`${API_BASE}/setup`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  const response = await doFetch();

  if (!response.ok) {
    const errorData = await response.json().catch(() => ({ error: 'Setup failed' }));
    throw new Error((errorData as ApiError).error || `HTTP ${response.status}`);
  }

  return readJson(response, doFetch);
}
