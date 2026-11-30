import { describe, it, expect, vi, afterEach } from 'vitest';
import {
  CHUNK_RELOAD_COOLDOWN_MS,
  loadWithTimeout,
  shouldReloadForChunkError,
} from '$lib/route-load-error';

afterEach(() => {
  vi.useRealTimers();
});

describe('route chunk load failure handling', () => {
  it('allows one reload when no reload was recorded', () => {
    expect(shouldReloadForChunkError(0, 1_000_000)).toBe(true);
  });

  it('suppresses reloads inside the cooldown window', () => {
    const now = 1_000_000;
    expect(shouldReloadForChunkError(now - 1_000, now)).toBe(false);
    expect(shouldReloadForChunkError(now - CHUNK_RELOAD_COOLDOWN_MS + 1, now)).toBe(false);
  });

  it('allows a retry after the cooldown', () => {
    const now = 1_000_000;
    expect(shouldReloadForChunkError(now - CHUNK_RELOAD_COOLDOWN_MS - 1, now)).toBe(true);
  });

  it('resolves a fast import unchanged', async () => {
    await expect(loadWithTimeout(Promise.resolve(42), 50)).resolves.toBe(42);
  });

  it('rejects an import that never settles', async () => {
    vi.useFakeTimers();
    const pending = loadWithTimeout(new Promise<never>(() => {}), 50);
    const assertion = expect(pending).rejects.toThrow(/timed out/);
    await vi.advanceTimersByTimeAsync(60);
    await assertion;
  });

  it('passes through the original import error', async () => {
    await expect(loadWithTimeout(Promise.reject(new Error('404')), 50)).rejects.toThrow('404');
  });
});
