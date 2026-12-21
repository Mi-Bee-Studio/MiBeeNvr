import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { apiRequest } from '$lib/api/client';

const TOKEN_KEY = 'mibee_nvr_token';

function seedOldSession(expiresAt: number) {
  localStorage.setItem(TOKEN_KEY, JSON.stringify({ token: 'old-token', expiresAt }));
}

describe('sliding session renewal', () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => vi.unstubAllGlobals());

  it('adopts the renewed expiry instead of keeping the old one', async () => {
    seedOldSession(Date.now() + 60_000);
    const newExpiry = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        new Response('{}', {
          status: 200,
          headers: { 'X-Renewed-Token': 'new-token', 'X-Renewed-Token-Expires-At': newExpiry },
        }),
      ),
    );

    await apiRequest('/version');

    const stored = JSON.parse(localStorage.getItem(TOKEN_KEY)!);
    expect(stored.token).toBe('new-token');
    expect(stored.expiresAt).toBe(Date.parse(newExpiry));
  });

  it('falls back to a full TTL when the server sends only the token', async () => {
    seedOldSession(Date.now() + 60_000);
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response('{}', { status: 200, headers: { 'X-Renewed-Token': 'new-token' } })),
    );
    const before = Date.now();

    await apiRequest('/version');

    const stored = JSON.parse(localStorage.getItem(TOKEN_KEY)!);
    expect(stored.expiresAt).toBeGreaterThanOrEqual(before + 2 * 60 * 60 * 1000 - 1000);
  });
});
