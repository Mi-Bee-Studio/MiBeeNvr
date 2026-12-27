import { render, cleanup, waitFor } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import P2pHealthCharts from '$lib/components/P2pHealthCharts.svelte';

vi.mock('$lib/i18n', () => ({ t: (key: string, args?: Record<string, unknown>) => args ? key + ':' + JSON.stringify(args) : key }));
const mockGetP2pMetrics = vi.hoisted(() => vi.fn());
vi.mock('$lib/api', () => ({ getP2pMetrics: mockGetP2pMetrics }));

describe('P2pHealthCharts (心跳折线 + 每本地账号质量)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockGetP2pMetrics.mockResolvedValue({
      heartbeat: [
        { at: Date.now() - 30000, heartbeat_ok: true, rtt_ms: 82, online: true, bound_count: 2, quota: 4 },
        { at: Date.now(), heartbeat_ok: false, rtt_ms: 0, online: false, bound_count: 2, quota: 4, reason: 'timeout' },
      ],
      accounts: [{
        nvr_account: 'admin', app_account: 'alpha', connect_requests: 3,
        connect_success: 2, connect_rejected: 1, last_mode: 'relay', last_rtt_ms: 90,
      }],
      bound: 2, quota: 4,
    });
  });
  afterEach(() => cleanup());

  it('有绑定时渲染心跳折线与分账号连接统计', async () => {
    const { container } = await render(P2pHealthCharts);
    await waitFor(() => expect(container.querySelector('[data-p2p-heartbeat-chart]')).not.toBeNull());
    expect(container.querySelectorAll('[data-p2p-heartbeat-chart] polyline').length).toBe(1);
    expect(container.textContent).toContain('dashboard.p2pConnectStats:');
    expect(container.querySelectorAll('[data-p2p-account-row]').length).toBe(1);
  });

  it('无绑定时不渲染图表（长连未启用）', async () => {
    mockGetP2pMetrics.mockResolvedValue({ heartbeat: [], accounts: [], bound: 0, quota: 1 });
    const { container } = await render(P2pHealthCharts);
    await waitFor(() => expect(container.textContent).toContain('settings.p2p.noBinding'));
    expect(container.querySelector('[data-p2p-heartbeat-chart]')).toBeNull();
  });
});
