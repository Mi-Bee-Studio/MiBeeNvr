import { describe, it, expect, vi, afterEach } from 'vitest';
import { restoreBackup } from '$lib/api/backup';

// The restore call must only ask for an immediate restart when the caller
// opted in; the backend answers restart_scheduled=false on platforms that
// cannot restart themselves.
describe('restoreBackup', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('requests an immediate restart only when asked', async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ restart_required: true, restart_scheduled: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
    );
    vi.stubGlobal('fetch', fetchMock);

    const file = new File(['bundle'], 'b.tar.gz');
    const res = await restoreBackup(file, true);
    expect(res.restart_scheduled).toBe(true);
    expect(String(fetchMock.mock.calls[0][0])).toContain('/backup/restore?restart=1');

    await restoreBackup(file);
    expect(String(fetchMock.mock.calls[1][0])).not.toContain('restart');
  });
});
