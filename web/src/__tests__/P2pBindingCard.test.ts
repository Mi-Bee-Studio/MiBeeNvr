import { render, cleanup, fireEvent, waitFor } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import P2pBindingCard from '$lib/../routes/settings/P2pBindingCard.svelte';

vi.mock('$lib/i18n', () => ({
  t: (key: string, params?: Record<string, unknown>) =>
    params ? `${key}:${JSON.stringify(params)}` : key,
}));

vi.mock('$lib/toast.svelte', () => ({
  showToast: vi.fn(),
}));

vi.mock('lucide-svelte', () => {
  const icon = () => document.createElement('span');
  return {
    AlertTriangle: icon,
    ChevronDown: icon,
  };
});

const mockGetP2pBinding = vi.hoisted(() => vi.fn());
const mockGetP2pBindingStatus = vi.hoisted(() => vi.fn());
const mockRefreshP2pBindingQr = vi.hoisted(() => vi.fn());
const mockUnbindP2pBinding = vi.hoisted(() => vi.fn());

vi.mock('$lib/api', async () => {
  const actual = await vi.importActual<Record<string, unknown>>('$lib/api');
  return {
    ...actual,
    getP2pBinding: mockGetP2pBinding,
    getP2pBindingStatus: mockGetP2pBindingStatus,
    refreshP2pBindingQr: mockRefreshP2pBindingQr,
    unbindP2pBinding: mockUnbindP2pBinding,
  };
});

function bindingState(overrides: Record<string, unknown> = {}) {
  return {
    product_id: 'mibeenvr',
    device_id: 'nvr-fixture-0001',
    nvr_account: 'admin',
    qr_payload: 'mibee://bind?v=1&d=nvr-fixture-0001&u=admin',
    qr_expires_at: new Date(Date.now() + 300_000).toISOString(),
    enrolled: true,
    platform_ok: true,
    bindings: [
      {
        nvr_local_account: 'admin',
        app_account_id: 'alice',
        authorized_by: 'nvr:admin',
        created_at: '2026-12-21T00:00:00Z',
      },
    ],
    bound_count: 1,
    quota: 3,
    remaining: 2,
    ...overrides,
  };
}

describe('P2pBindingCard (#178)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('renders the signed QR, local admin badge, quota summary and bound accounts', async () => {
    mockGetP2pBinding.mockResolvedValue(bindingState());
    const { container } = render(P2pBindingCard);

    await waitFor(() => {
      expect(container.querySelector('.bind-layout')).toBeTruthy();
    });
    expect(container.querySelector('.qr-card svg')).toBeTruthy();
    expect(container.textContent).toContain('settings.p2p.bindAdminBadge');
    expect(container.textContent).toContain('settings.p2p.bindQuota');
    expect(container.textContent).toContain('"used":1');
    expect(container.textContent).toContain('"quota":3');
    expect(container.querySelectorAll('.bind-row')).toHaveLength(1);
    expect(container.textContent).toContain('admin');
    expect(container.textContent).toContain('alice');
  });

  it('unbinds through the confirm dialog and refreshes the binding list', async () => {
    const state = bindingState();
    mockGetP2pBinding.mockResolvedValue(state);
    mockGetP2pBindingStatus.mockResolvedValue(
      bindingState({ bindings: [], bound_count: 0, remaining: 3 }),
    );
    mockUnbindP2pBinding.mockResolvedValue({
      unbound: true,
      nvr_account: 'admin',
      remaining: 0,
      device_removed: true,
    });

    const { container } = render(P2pBindingCard);
    await waitFor(() => {
      expect(container.querySelector('.bind-unbind-btn')).toBeTruthy();
    });
    await fireEvent.click(container.querySelector('.bind-unbind-btn') as HTMLButtonElement);
    await waitFor(() => {
      expect(container.querySelector('[role="dialog"]')).toBeTruthy();
    });
    const dialogButtons = container.querySelectorAll('[role="dialog"] button');
    expect(dialogButtons.length).toBeGreaterThanOrEqual(2);
    await fireEvent.click(dialogButtons[dialogButtons.length - 1] as HTMLButtonElement);

    await waitFor(() => {
      expect(mockUnbindP2pBinding).toHaveBeenCalledWith('admin');
    });
    await waitFor(() => {
      expect(mockGetP2pBindingStatus).toHaveBeenCalled();
    });
    await waitFor(() => {
      expect(container.querySelector('.bind-empty')).toBeTruthy();
    });
  });

  it('shows the expired overlay and refreshes the QR on demand', async () => {
    mockGetP2pBinding.mockResolvedValue(
      bindingState({ qr_expires_at: new Date(Date.now() - 1000).toISOString() }),
    );
    mockRefreshP2pBindingQr.mockResolvedValue(bindingState());

    const { container } = render(P2pBindingCard);
    await waitFor(() => {
      expect(container.querySelector('.bind-qr-expired')).toBeTruthy();
    });
    const refreshBtn = container.querySelector('.bind-qr-expired button') as HTMLButtonElement;
    expect(refreshBtn).toBeTruthy();
    await fireEvent.click(refreshBtn);
    await waitFor(() => {
      expect(mockRefreshP2pBindingQr).toHaveBeenCalledTimes(1);
    });
  });

  it('keeps the QR usable with an offline hint when the platform is unreachable', async () => {
    mockGetP2pBinding.mockResolvedValue(
      bindingState({
        platform_ok: false,
        platform_error: 'platform token: device_not_found',
        bindings: [],
        bound_count: 0,
        remaining: 0,
      }),
    );
    const { container } = render(P2pBindingCard);
    await waitFor(() => {
      expect(container.querySelector('.bind-layout')).toBeTruthy();
    });
    expect(container.querySelector('.qr-card svg')).toBeTruthy();
    expect(container.textContent).toContain('settings.p2p.bindPlatformOffline');
    expect(container.querySelector('.bind-empty')).toBeTruthy();
  });
});
