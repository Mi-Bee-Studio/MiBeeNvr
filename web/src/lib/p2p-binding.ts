/**
 * #178 NVR QR-binding UI helpers (pure logic, unit-tested).
 */

/** Whole seconds until the QR expiry timestamp; 0 when expired/missing/invalid. */
export function bindingQrSecondsLeft(expiresAt: string | null | undefined, nowMs: number): number {
  if (!expiresAt) return 0;
  const exp = Date.parse(expiresAt);
  if (Number.isNaN(exp)) return 0;
  return Math.max(0, Math.floor((exp - nowMs) / 1000));
}

/** mm:ss countdown formatting (clamped at 0). */
export function formatBindingCountdown(totalSeconds: number): string {
  const safe = Number.isFinite(totalSeconds) ? Math.max(0, Math.floor(totalSeconds)) : 0;
  const minutes = Math.floor(safe / 60);
  const seconds = safe % 60;
  return `${minutes}:${String(seconds).padStart(2, '0')}`;
}
