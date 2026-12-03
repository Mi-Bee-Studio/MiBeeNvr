// Route-chunk load failure handling (2026-11-30).
//
// Lazy route chunks are content-hashed. A tab opened before a deploy keeps the
// old App chunk, which references chunk URLs the new binary no longer serves:
// navigating to a not-yet-loaded route (e.g. Recordings) then rejects the
// dynamic import. Svelte's `{#await}` without `{:catch}` rethrows and leaves
// the pending skeleton on screen forever — the "stuck skeleton until manual
// refresh" report.
//
// These helpers keep that policy testable: one automatic reload per cooldown
// window (picking up the new index/chunks), plus a timeout so a stalled chunk
// request cannot hang the page indefinitely.

export const CHUNK_RELOAD_KEY = 'mibee_nvr_chunk_reload_at';
export const CHUNK_RELOAD_COOLDOWN_MS = 30_000;
export const ROUTE_LOAD_TIMEOUT_MS = 15_000;

/** True when the last automatic reload is old enough (or absent). */
export function shouldReloadForChunkError(
  lastReloadAt: number,
  now: number,
  cooldownMs = CHUNK_RELOAD_COOLDOWN_MS,
): boolean {
  return !Number.isFinite(lastReloadAt) || now - lastReloadAt > cooldownMs;
}

/** Reject instead of waiting forever when a dynamic import stalls. */
export function loadWithTimeout<T>(promise: Promise<T>, timeoutMs = ROUTE_LOAD_TIMEOUT_MS): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('route chunk load timed out')), timeoutMs);
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      (error) => {
        clearTimeout(timer);
        reject(error);
      },
    );
  });
}
