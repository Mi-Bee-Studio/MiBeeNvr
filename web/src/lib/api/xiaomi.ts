/**
 * Xiaomi API — cloud auth, device listing, sync
 */
import { apiRequest, appendAuthToken, API_BASE } from './client';

// --- Types ---

export interface XiaomiDevice {
  did: string;
  name: string;
  model: string;
  localip: string;
  isOnline: boolean;
}

export interface XiaomiDevicesResponse {
  devices: XiaomiDevice[];
  message?: string;
}

export interface XiaomiAuthResponse {
  user_id?: string;
  status?: string;
  captcha?: string; // base64-encoded image
  verify_phone?: string; // masked phone number
  verify_email?: string; // masked email
  session_id?: string; // for captcha/verify continuation
}

// --- Functions ---

export async function xiaomiAuth(
  username: string,
  password: string,
  region?: string,
  signal?: AbortSignal,
): Promise<XiaomiAuthResponse> {
  return apiRequest('/xiaomi/auth', {
    method: 'POST',
    body: JSON.stringify({ username, password, region: region || 'cn' }),
    signal,
  });
}

export async function xiaomiDevices(signal?: AbortSignal): Promise<XiaomiDevicesResponse> {
  return apiRequest<XiaomiDevicesResponse>('/xiaomi/devices', { signal });
}

export async function xiaomiCaptcha(
  sessionId: string,
  captchaCode: string,
  signal?: AbortSignal,
): Promise<XiaomiAuthResponse> {
  return apiRequest('/xiaomi/captcha', {
    method: 'POST',
    body: JSON.stringify({ session_id: sessionId, captcha_code: captchaCode }),
    signal,
  });
}

export async function xiaomiVerify(
  sessionId: string,
  ticket: string,
  signal?: AbortSignal,
): Promise<XiaomiAuthResponse> {
  return apiRequest('/xiaomi/verify', {
    method: 'POST',
    body: JSON.stringify({ session_id: sessionId, ticket }),
    signal,
  });
}

export async function xiaomiSync(signal?: AbortSignal): Promise<{ synced: number; total: number }> {
  return apiRequest('/xiaomi/sync', { method: 'POST', signal });
}

// --- QR-code login — scan with the Mi Home app; the polling target
// lives server-side, the frontend only sees the QR image URL + session id ---

export interface XiaomiQRStartResponse {
  session_id: string;
  qr: string;
  expires_in: number;
}

export interface XiaomiQRPollResponse {
  status: 'waiting' | 'scanned' | 'expired' | 'success';
  user_id?: string;
}

export async function xiaomiQRStart(region?: string, signal?: AbortSignal): Promise<XiaomiQRStartResponse> {
  return apiRequest('/xiaomi/qr/start', {
    method: 'POST',
    body: JSON.stringify({ region: region || 'cn' }),
    signal,
  });
}

// Reads the session status; answers at once — the server keeps the hold on
// Xiaomi, so callers poll on a short interval. 'waiting' / 'scanned' → poll
// again.
export async function xiaomiQRPoll(sessionId: string, signal?: AbortSignal): Promise<XiaomiQRPollResponse> {
  return apiRequest(`/xiaomi/qr/poll?session_id=${encodeURIComponent(sessionId)}`, { signal });
}

// Same-origin URL for the session's QR code image. Xiaomi serves it from
// account.xiaomi.com, which the CSP (img-src 'self') blocks in the browser —
// the backend proxies the bytes, and <img> carries the session token as
// ?token= because it cannot set headers.
export function xiaomiQRImageUrl(sessionId: string): string {
  return appendAuthToken(`${API_BASE}/xiaomi/qr/image?session_id=${encodeURIComponent(sessionId)}`);
}
