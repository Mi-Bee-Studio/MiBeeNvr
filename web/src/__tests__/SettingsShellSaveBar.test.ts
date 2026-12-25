import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import Settings from '$lib/../routes/Settings.svelte';
import { settingsForm } from '$lib/settings/settings-form.svelte';

// The unified save chain (#153) — panel dirty state → shell sticky save bar →
// panel save → API payload — must be exercised with a REAL panel. The shell
// test below used to stub every panel, which is exactly how #1355 slipped
// through: the GeneralPanel listen-port edits threw inside a $derived and the
// save bar silently never rendered. GeneralPanel is real here; the other
// panels keep their own tests and stay stubbed to keep API mocks hermetic.
vi.mock('$lib/i18n', () => ({
  t: (key: string) => key,
}));

vi.mock('lucide-svelte', () => {
  const icons = [
    'Settings',
    'HardDrive',
    'Camera',
    'Radio',
    'RadioTower',
    'BellRing',
    'Bell',
    'Tv',
    'BrainCircuit',
    'Film',
    'Info',
    'Save',
    'RotateCcw',
    'Globe',
    'Users',
    'ScrollText',
    'DatabaseBackup',
    'AlertTriangle',
    'ChevronDown',
    'Monitor', 'Wifi',
  ];
  const mock: Record<string, () => HTMLElement> = {};
  for (const name of icons) {
    mock[name] = () => document.createElement('span');
  }
  return mock;
});

vi.mock('$lib/toast.svelte', () => ({
  showToast: vi.fn(),
}));

const mockGetMe = vi.hoisted(() => vi.fn());
const mockGetSettings = vi.hoisted(() => vi.fn());
const mockUpdateSettings = vi.hoisted(() => vi.fn());
const mockGetVersion = vi.hoisted(() => vi.fn());

vi.mock('$lib/api', async () => {
  const actual = await vi.importActual('$lib/api');
  return {
    ...actual,
    getMe: mockGetMe,
    getSettings: mockGetSettings,
    updateSettings: mockUpdateSettings,
    getVersion: mockGetVersion,
  };
});

// Stub every panel except GeneralPanel (kept real — see file header).
async function stubPanel(path: string) {
  const mod = await import('./__fixtures__/BlankPanel.svelte');
  return { default: mod.default };
}
vi.mock('$lib/../routes/settings/TLSPanel.svelte', () => stubPanel('TLSPanel'));
vi.mock('$lib/../routes/settings/StoragePanel.svelte', () => stubPanel('StoragePanel'));
vi.mock('$lib/../routes/settings/CameraAccessPanel.svelte', () => stubPanel('CameraAccessPanel'));
vi.mock('$lib/../routes/settings/StreamingPanel.svelte', () => stubPanel('StreamingPanel'));
vi.mock('$lib/../routes/settings/GB28181Panel.svelte', () => stubPanel('GB28181Panel'));
vi.mock('$lib/../routes/settings/DoorbellPanel.svelte', () => stubPanel('DoorbellPanel'));
vi.mock('$lib/../routes/settings/DlnaPanel.svelte', () => stubPanel('DlnaPanel'));
vi.mock('$lib/../routes/settings/NotificationsPanel.svelte', () => stubPanel('NotificationsPanel'));
vi.mock('$lib/../routes/settings/AIPanel.svelte', () => stubPanel('AIPanel'));
vi.mock('$lib/../routes/settings/ProcessingPanel.svelte', () => stubPanel('ProcessingPanel'));
vi.mock('$lib/../routes/settings/UpdatePanel.svelte', () => stubPanel('UpdatePanel'));
vi.mock('$lib/../routes/settings/P2pPanel.svelte', () => stubPanel('P2pPanel'));
vi.mock('$lib/../routes/settings/UsersPanel.svelte', () => stubPanel('UsersPanel'));
vi.mock('$lib/../routes/settings/AuditPanel.svelte', () => stubPanel('AuditPanel'));
vi.mock('$lib/../routes/settings/BackupPanel.svelte', () => stubPanel('BackupPanel'));

describe('Settings shell unified save bar with a real GeneralPanel (#1355)', () => {
  beforeEach(() => {
    settingsForm.clear();
    mockGetMe.mockResolvedValue({ role: 'admin' });
    mockGetSettings.mockResolvedValue({
      timezone: 'Local',
      server: { listen: ':9090' },
    });
    mockUpdateSettings.mockResolvedValue({ status: 'updated' });
    mockGetVersion.mockResolvedValue({ deployment: 'docker' });
  });

  afterEach(() => {
    cleanup();
    settingsForm.clear();
    vi.clearAllMocks();
  });

  it('shows the sticky save bar when the listen port changes and saves the payload', async () => {
    const { container } = render(Settings);
    const input = await vi.waitFor(() => {
      const el = container.querySelector('#listenPort') as HTMLInputElement | null;
      expect(el).toBeTruthy();
      return el!;
    });

    // No unsaved-changes bar on a pristine form.
    expect(container.textContent).not.toContain('settings.unsavedCount');

    // Edit the port — the save bar must appear (this regressed in #1355: the
    // number input coerced the bound value and the dirty derived threw).
    await fireEvent.input(input, { target: { value: '8080' } });
    expect(container.textContent).toContain('settings.unsavedCount');
    expect(settingsForm.isAnyDirty).toBe(true);

    // Save → payload carries the new listen port → bar disappears.
    const saveBtn = [...container.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'settings.save');
    expect(saveBtn).toBeTruthy();
    await fireEvent.click(saveBtn!);
    await vi.waitFor(() => {
      expect(mockUpdateSettings).toHaveBeenCalledWith(expect.objectContaining({ server: { listen: ':8080' } }));
    });
    expect(container.textContent).not.toContain('settings.unsavedCount');
  });

  it('keeps the bar hidden when the user edits and reverts the port', async () => {
    const { container } = render(Settings);
    const input = await vi.waitFor(() => {
      const el = container.querySelector('#listenPort') as HTMLInputElement | null;
      expect(el).toBeTruthy();
      return el!;
    });

    await fireEvent.input(input, { target: { value: '8080' } });
    expect(container.textContent).toContain('settings.unsavedCount');

    await fireEvent.input(input, { target: { value: '9090' } });
    expect(container.textContent).not.toContain('settings.unsavedCount');
    expect(settingsForm.isAnyDirty).toBe(false);
  });
  it('confirms before discarding all edits', async () => {
    const { container } = render(Settings);
    const input = await vi.waitFor(() => {
      const el = container.querySelector('#listenPort') as HTMLInputElement | null;
      expect(el).toBeTruthy();
      return el!;
    });
    await fireEvent.input(input, { target: { value: '8080' } });
    const resetBtn = [...container.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'settings.reset');
    await fireEvent.click(resetBtn!);
    await vi.waitFor(() => expect(document.body.textContent).toContain('settings.resetTitle'));
    const cancel = [...document.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'common.cancel');
    if (cancel) await fireEvent.click(cancel);
  });

  it('intercepts in-app navigation while dirty instead of relying on hashchange', async () => {
    const { container } = render(Settings);
    const input = await vi.waitFor(() => {
      const el = container.querySelector('#listenPort') as HTMLInputElement | null;
      expect(el).toBeTruthy();
      return el!;
    });
    await fireEvent.input(input, { target: { value: '8080' } });
    const link = document.createElement('a');
    link.setAttribute('href', '#/surveillance');
    link.textContent = 'go';
    document.body.appendChild(link);
    await fireEvent.click(link);
    await vi.waitFor(() => expect(document.body.textContent).toContain('settings.unsavedTitle'));
    link.remove();
  });

  it('arms beforeunload while there are unsaved edits', async () => {
    const { container } = render(Settings);
    const input = await vi.waitFor(() => {
      const el = container.querySelector('#listenPort') as HTMLInputElement | null;
      expect(el).toBeTruthy();
      return el!;
    });
    await fireEvent.input(input, { target: { value: '8080' } });
    const ev = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
  });

});
