import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import GeneralPanel from '$lib/../routes/settings/GeneralPanel.svelte';
import { settingsForm } from '$lib/settings/settings-form.svelte';

// --- Mock i18n ---
vi.mock('$lib/i18n', () => ({
  t: (key: string) => key,
}));

// --- Mock lucide-svelte icons ---
vi.mock('lucide-svelte', () => {
  const icons = ['AlertCircle'];
  const mock: Record<string, () => HTMLElement> = {};
  for (const name of icons) {
    mock[name] = () => document.createElement('span');
  }
  return mock;
});

// --- Mock toast ---
vi.mock('$lib/toast.svelte', () => ({
  showToast: vi.fn(),
}));

// --- Mock API ---
const mockGetSettings = vi.hoisted(() => vi.fn());
const mockUpdateSettings = vi.hoisted(() => vi.fn());
const mockGetVersion = vi.hoisted(() => vi.fn());

vi.mock('$lib/api', async () => {
  const actual = await vi.importActual('$lib/api');
  return {
    ...actual,
    getSettings: mockGetSettings,
    updateSettings: mockUpdateSettings,
    getVersion: mockGetVersion,
  };
});

describe('GeneralPanel listen port save flow (#1355)', () => {
  beforeEach(() => {
    settingsForm.clear();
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

  it('marks the form dirty after the user edits the listen port', async () => {
    const { container } = render(GeneralPanel);
    await vi.waitFor(() => {
      expect(container.querySelector('#listenPort')).toBeTruthy();
    });
    const input = container.querySelector('#listenPort') as HTMLInputElement;
    await fireEvent.input(input, { target: { value: '8080' } });
    // The unified save bar in Settings.svelte reads isAnyDirty — if this
    // throws or stays false, the save button never appears (issue #1355).
    expect(settingsForm.isDirty('general')).toBe(true);
    expect(settingsForm.isAnyDirty).toBe(true);
  });

  it('saves server.listen through the unified pipeline', async () => {
    const { container } = render(GeneralPanel);
    await vi.waitFor(() => {
      expect(container.querySelector('#listenPort')).toBeTruthy();
    });
    const input = container.querySelector('#listenPort') as HTMLInputElement;
    await fireEvent.input(input, { target: { value: '8080' } });
    const handle = settingsForm.panels.get('general');
    expect(handle).toBeTruthy();
    await handle!.save();
    expect(mockUpdateSettings).toHaveBeenCalledWith(expect.objectContaining({ server: { listen: ':8080' } }));
  });

  it('shows the timezone restart hint after the timezone actually changes', async () => {
    const { container } = render(GeneralPanel);
    const select = await vi.waitFor(() => {
      const el = container.querySelector('#timezone') as HTMLSelectElement | null;
      expect(el).toBeTruthy();
      return el!;
    });
    // No hint on a pristine form.
    expect(container.textContent).not.toContain('settings.timezoneRestartHint');

    await fireEvent.change(select, { target: { value: 'Asia/Shanghai' } });
    const handle = settingsForm.panels.get('general');
    expect(handle).toBeTruthy();
    await handle!.save();
    expect(mockUpdateSettings).toHaveBeenCalledWith(expect.objectContaining({ timezone: 'Asia/Shanghai' }));
    // Deployment mock is docker → the docker-flavored hint (with the UTC note).
    expect(container.textContent).toContain('settings.timezoneRestartHintDocker');
  });

  it('does not show the timezone restart hint when the value is unchanged', async () => {
    const { container } = render(GeneralPanel);
    const select = await vi.waitFor(() => {
      const el = container.querySelector('#timezone') as HTMLSelectElement | null;
      expect(el).toBeTruthy();
      return el!;
    });
    // Change and revert — no effective change, no hint after save.
    await fireEvent.change(select, { target: { value: 'Asia/Shanghai' } });
    await fireEvent.change(select, { target: { value: 'Local' } });
    const handle = settingsForm.panels.get('general');
    await handle!.save();
    expect(container.textContent).not.toContain('settings.timezoneRestartHint');
  });
});
