/**
 * Canonical form of an ONVIF device-service URL — the one the backend stores
 * and dedupes on (storage.NormalizeOnvifEndpoint): lowercase scheme and host,
 * default port elided, trailing slashes cut. Devices spell their XAddr either
 * way ("http://x:80/onvif/device_service" or "http://x/onvif/device_service"),
 * so comparing raw strings takes an enrolled device for a new one.
 */
export function normalizeOnvifEndpoint(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  let u: URL;
  try {
    u = new URL(trimmed);
  } catch {
    // Not an absolute URL: fall back to cutting trailing slashes, as the backend does.
    return trimmed.replace(/\/+$/, '');
  }
  return `${u.protocol}//${u.host}${u.pathname.replace(/\/+$/, '')}`;
}
