import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, afterEach } from 'vitest';
import Settings from '$lib/../routes/Settings.svelte';

vi.mock('$lib/i18n', () => ({
  t: (key: string) => key,
}));

vi.mock('lucide-svelte', () => {
  const icons = [
    'Settings', 'HardDrive', 'Camera', 'Radio', 'RadioTower', 'BellRing', 'Bell', 'Tv', 'Server',
    'BrainCircuit', 'Film', 'Info', 'Save', 'RotateCcw', 'Globe', 'Users', 'ScrollText',
    'DatabaseBackup', 'ChevronDown',
  ];
  const mock: Record<string, () => HTMLElement> = {};
  for (const name of icons) mock[name] = () => document.createElement('span');
  return mock;
});

vi.mock('$lib/toast.svelte', () => ({ showToast: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => {
  const orig = await importOriginal<typeof import('$lib/api')>();
  return { ...orig, getMe: vi.fn().mockResolvedValue({ role: 'member' }) };
});

vi.mock('$lib/../routes/settings/GeneralPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/StoragePanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/CameraAccessPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/StreamingPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/ServicesPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/GB28181Panel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/DoorbellPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/DlnaPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/AIPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/ProcessingPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/P2pPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/UpdatePanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/TLSPanel.svelte', () => stubPanel());
vi.mock('$lib/../routes/settings/NotificationsPanel.svelte', () => stubPanel());

async function stubPanel() {
  const mod = await import('./__fixtures__/BlankPanel.svelte');
  return { default: mod.default };
}

const DESKTOP_ORDER = [
  'general', 'about',
  'storage', 'processing',
  'cameras', 'gb28181', 'doorbell',
  'streaming', 'services', 'p2p', 'dlna',
  'ai', 'notifications',
];
const GROUP_ORDER = [
  'settings.groups.general',
  'settings.groups.storageRecording',
  'settings.groups.devices',
  'settings.groups.network',
  'settings.groups.intelligence',
];

function desktopIds(container: HTMLElement): (string | null)[] {
  return [...container.querySelectorAll('nav [data-settings-id]')].map((a) => a.getAttribute('data-settings-id'));
}
function mountedPanels(container: HTMLElement): (string | null)[] {
  return [...container.querySelectorAll('[data-settings-panel]')].map((e) => e.getAttribute('data-settings-panel'));
}

describe('Settings grouped navigation (#1348)', () => {
  afterEach(() => {
    cleanup();
    localStorage.clear();
    window.location.hash = '';
  });

  it('renders the six task groups (security empty for a non-admin) with every section', () => {
    const { container } = render(Settings);
    expect(desktopIds(container)).toEqual(DESKTOP_ORDER);
    expect([...container.querySelectorAll('nav [data-settings-group]')].map((e) => e.getAttribute('data-settings-group'))).toEqual(GROUP_ORDER);
  });

  it('mounts a panel on first visit and keeps it mounted afterwards', async () => {
    const { container } = render(Settings);
    expect(mountedPanels(container)).toEqual(['general']);
    await fireEvent.click(container.querySelector('nav [data-settings-id="storage"]')!);
    expect(mountedPanels(container).sort()).toEqual(['general', 'storage']);
    // the previous panel stays mounted (hidden) so its edits survive
    expect(container.querySelector('[data-settings-panel="general"]')?.className).toContain('hidden');
    expect(container.querySelector('[data-settings-panel="storage"]')?.className).not.toContain('hidden');
  });

  it('honours a deep link and remembers the last section', async () => {
    window.location.hash = '#/settings/storage';
    const { container } = render(Settings);
    expect(container.querySelector('[data-settings-id="storage"]')?.getAttribute('aria-current')).toBe('page');
    expect(await vi.waitFor(() => localStorage.getItem('mibee_nvr_settings_last_section'))).toBe('storage');
  });

  it('falls back to the remembered section when the URL has none', () => {
    localStorage.setItem('mibee_nvr_settings_last_section', 'ai');
    const { container } = render(Settings);
    expect(container.querySelector('[data-settings-id="ai"]')?.getAttribute('aria-current')).toBe('page');
    expect(mountedPanels(container)).toEqual(['ai']);
  });

  it('opens and closes the mobile grouped menu', async () => {
    const { container } = render(Settings);
    const trigger = [...container.querySelectorAll('button')].find((b) => b.getAttribute('aria-controls') === 'settings-mobile-nav')!;
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    await fireEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect([...container.querySelectorAll('#settings-mobile-nav [data-settings-id]')].length).toBe(DESKTOP_ORDER.length);
    await fireEvent.click(container.querySelector('#settings-mobile-nav [data-settings-id="ai"]')!);
    expect(container.querySelector('#settings-mobile-nav')).toBeNull();
  });
});
