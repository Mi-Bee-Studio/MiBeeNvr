import { describe, it, expect, vi, afterEach } from 'vitest';
import {
  getOnboardingStatus,
  startOnboardingScan,
  startOnboardingAdopt,
  getOnboardingJob,
} from '$lib/api/onboarding';

describe('zero-touch onboarding API', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('probes status, starts scan/adopt jobs and reads job detail', async () => {
    const calls: string[] = [];
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      const body = url.includes('/status')
        ? { enabled: true, subnet: '192.0.2.0/24', alias_active: true, last_scan_found: 1 }
        : url.includes('/jobs/')
          ? { id: 'job-1', kind: 'scan', state: 'done', candidates: [{ ip: '192.0.2.10', state: 'unactivated' }] }
          : { job_id: 'job-1' };
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    }));

    const status = await getOnboardingStatus();
    expect(status.enabled).toBe(true);
    expect(status.subnet).toBe('192.0.2.0/24');
    expect((await startOnboardingScan()).job_id).toBe('job-1');
    expect((await startOnboardingAdopt({ ip: '192.0.2.10', username: 'admin', password: 'pw' })).job_id).toBe('job-1');
    const job = await getOnboardingJob('job-1');
    expect(job.candidates?.[0].ip).toBe('192.0.2.10');
    expect(calls.some((c) => c.includes('/onboarding/adopt') && c.startsWith('POST'))).toBe(true);
  });
});