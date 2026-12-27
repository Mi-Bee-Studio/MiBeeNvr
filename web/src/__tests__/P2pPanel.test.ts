import { render, cleanup, fireEvent, waitFor } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import P2pPanel from '$lib/../routes/settings/P2pPanel.svelte';
import { settingsForm } from '$lib/settings/settings-form.svelte';

vi.mock('$lib/i18n', () => ({ t: (key: string) => key }));
vi.mock('lucide-svelte', () => ({
  ChevronDown: () => document.createElement('span'),
}));
vi.mock('$lib/toast.svelte', () => ({ showToast: vi.fn() }));

const mockGetP2pSettings = vi.hoisted(() => vi.fn());
const mockUpdateP2pSettings = vi.hoisted(() => vi.fn());
const mockGetP2pStatus = vi.hoisted(() => vi.fn());
const mockGetLicense = vi.hoisted(() => vi.fn());
const mockInstallLicense = vi.hoisted(() => vi.fn());
const mockGetP2pBinding = vi.hoisted(() => vi.fn());
const mockGetP2pBindingStatus = vi.hoisted(() => vi.fn());
const mockRefreshP2pBindingQr = vi.hoisted(() => vi.fn());
const mockUnbindP2pBinding = vi.hoisted(() => vi.fn());
const mockGetP2pBindings = vi.hoisted(() => vi.fn());
const mockFetch = vi.hoisted(() => vi.fn());

vi.mock('$lib/api', async () => {
  const actual = await vi.importActual('$lib/api');
  return {
    ...actual,
    getP2pSettings: mockGetP2pSettings,
    updateP2pSettings: mockUpdateP2pSettings,
    getP2pStatus: mockGetP2pStatus,
    getLicense: mockGetLicense,
    installLicense: mockInstallLicense,
    getP2pBinding: mockGetP2pBinding,
    getP2pBindingStatus: mockGetP2pBindingStatus,
    refreshP2pBindingQr: mockRefreshP2pBindingQr,
    unbindP2pBinding: mockUnbindP2pBinding,
  getP2pBindings: mockGetP2pBindings,
  };
});

const sampleSettings = {
  enabled: true,
  server_url: 'wss://signal.example.com/signal',
  product_id: 'mibeenvr',
  peer_id: 'nvr-fixture-0001',
  service_name: 'nvr-api',
  username: 'nvr-svc',
  password_configured: true,
  max_clients: 0,
};

const sampleStatus = {
  enabled: true,
  online: true,
  peer_id: 'nvr-fixture-0001',
  product_id: 'mibeenvr',
  service: 'nvr-api',
  server_url: 'wss://signal.example.com/signal',
  active_clients: 2,
  max_clients: 5,
  cap_source: 'license',
  rejected_total: 1,
  license: { allowed: true, state: 'valid' },
  last_rejection: { code: 1008, reason: 'license_required', source: 'hello', at: '2026-10-03T00:00:00Z' },
};

const sampleLicense = {
  state: 'valid' as const,
  required: true,
  allowed: true,
  time_left_sec: 36000,
  document: { plan: 'p2p-remote', max_clients: 5 },
};

async function renderPanel() {
  mockGetP2pSettings.mockResolvedValue(sampleSettings);
  mockGetP2pStatus.mockResolvedValue(sampleStatus);
  mockGetLicense.mockResolvedValue(sampleLicense);
  const result = render(P2pPanel);
  await waitFor(() => expect(result.container.textContent).toContain('settings.p2p.statusTitle'));
  return result;
}

describe('P2pPanel (只显示绑定/连接状态，不暴露服务器与凭据)', () => {
  beforeEach(() => {
    settingsForm.clear();
    vi.stubGlobal('fetch', mockFetch);
    mockFetch.mockResolvedValue({ ok: true, headers: new Headers(), blob: async () => new Blob(['zip']) });
    mockGetP2pBindings.mockResolvedValue({
      bindings: [
        { nvr_local_account: 'admin', app_account_id: 'alpha', authorized_by: 'qr', created_at: '' },
        { nvr_local_account: 'operator', app_account_id: 'beta', authorized_by: 'qr', created_at: '' },
      ],
      bound_count: 2, quota: 4, remaining: 2, quota_source: 'entitlement',
      quota_revision: 3, bindings_digest: 'abc', platform_ok: true,
    });
    vi.clearAllMocks();
    mockGetP2pBinding.mockResolvedValue({
      product_id: 'mibeenvr', device_id: 'nvr-fixture-0001', nvr_account: 'admin',
      qr_payload: 'mibee://bind?v=1', qr_expires_at: new Date(Date.now() + 300_000).toISOString(),
      enrolled: true, platform_ok: true, bindings: [], bound_count: 0, quota: 3, remaining: 3,
    });
    mockGetP2pBindingStatus.mockResolvedValue({
      product_id: 'mibeenvr', device_id: 'nvr-fixture-0001', nvr_account: 'admin',
      qr_payload: '', qr_expires_at: '', enrolled: true, platform_ok: true,
      bindings: [], bound_count: 0, quota: 3, remaining: 3,
    });
  });
  afterEach(() => cleanup());

  it('不渲染信令地址、平台账号/密码、本机 peer id 输入框', async () => {
    const { container } = await renderPanel();
    for (const id of ['#p2p-server-url', '#p2p-peer-id', '#p2p-username', '#p2p-password', '#p2p-max-clients']) {
      expect(container.querySelector(id)).toBeNull();
    }
    expect(container.textContent).not.toContain('wss://signal.example.com/signal');
    expect(container.textContent).not.toContain('nvr-svc');
    expect(container.textContent).toContain('settings.p2p.online');
    expect(settingsForm.isDirty('p2p')).toBe(false);
  });

  it('按本地账号展示权威绑定状态与名额，并提供一键诊断包导出', async () => {
    const { container } = await renderPanel();
    await waitFor(() => expect(container.textContent).toContain('settings.p2p.bindingSummary'));
    expect(container.querySelectorAll('[data-p2p-binding-row]').length).toBe(2);
    expect(container.textContent).toContain('settings.p2p.bound');
    const btn = container.querySelector('[data-p2p-diag-export]') as HTMLButtonElement | null;
    expect(btn).not.toBeNull();
    await fireEvent.click(btn!);
    expect(mockFetch).toHaveBeenCalledWith(
      expect.stringContaining('/api/diagnostics/bundle'),
      expect.objectContaining({ credentials: 'same-origin' }),
    );
  });

  it('不显示客户端配额/上限来源/授权状态/License 文档与关联确认', async () => {
    const { container } = await renderPanel();
    expect(container.textContent).not.toContain('2 / 5');
    expect(container.textContent).not.toContain('settings.p2p.capSource.license');
    expect(container.textContent).not.toContain('settings.p2p.licenseStateValue.valid');
    expect(container.querySelector('#license-document')).toBeNull();
    expect(container.textContent).not.toContain('settings.p2p.assocTitle');
    expect(container.textContent).toContain('settings.p2p.online');
  });
});
