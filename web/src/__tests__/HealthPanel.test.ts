import { render, cleanup } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import HealthPanel from '$lib/components/HealthPanel.svelte';

vi.mock('$lib/api', () => ({
  getSystemHealthPanel: vi.fn(async () => ({
    tier: 'normal',
    source: 'auto',
    budget: {},
    mem_total: 4 << 30,
    mem_available: 3 << 30,
    rss_bytes: 80 << 20,
    goroutines: 120,
    disk_free_bytes: 100 << 30,
    disk_total_bytes: 200 << 30,
    storage_root: '/data',
    cameras_total: 21,
    cameras_by_status: { recording: 10, stopped: 5, reconnecting: 6 },
    rum_total: 7,
    rum_by_type: { first_frame: 5, long_task: 2 },
  })),
}));
vi.mock('$lib/rum', () => ({ rumEnabled: () => true, setRumEnabled: vi.fn() }));
vi.mock('$lib/i18n', () => ({ t: (k: string) => k }));
vi.mock('lucide-svelte', () => ({ Activity: () => null }));

describe('HealthPanel', () => {
  afterEach(() => cleanup());

  it('renders the tier, process and RUM summary', async () => {
    const { findByText, container } = render(HealthPanel);
    await findByText('health.panel.title');
    const text = container.textContent ?? '';
    expect(text).toContain('normal');
    expect(text).toContain('120');
    expect(text).toContain('21');
    expect(text).toContain('7');
  });
});
