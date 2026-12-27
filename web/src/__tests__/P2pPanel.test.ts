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
    expect(container.textContent).toContain('2 / 5');
    expect(container.textContent).toContain('settings.p2p.online');
    expect(settingsForm.isDirty('p2p')).toBe(false);
  });

  it('安装 license 文档仍可用', async () => {
    const { container } = await renderPanel();
    mockInstallLicense.mockResolvedValue({ ...sampleLicense, state: 'expiring' });
    const doc = container.querySelector('#license-document') as HTMLTextAreaElement;
    await fireEvent.input(doc, { target: { value: 'doc.sig' } });
    const btn = [...container.querySelectorAll('button')].find((b) => b.textContent?.includes('licenseInstall')) as HTMLButtonElement;
    await fireEvent.click(btn);
    await waitFor(() => expect(mockInstallLicense).toHaveBeenCalledWith(expect.objectContaining({ document: 'doc.sig' })));
  });
});