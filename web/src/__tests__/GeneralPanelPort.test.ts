import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import GeneralPanel from '$lib/../routes/settings/GeneralPanel.svelte';
import { settingsForm } from '$lib/settings/settings-form.svelte';
import { showToast } from '$lib/toast.svelte';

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

  it('surfaces the hot port-switch hint when the backend applies live', async () => {
    mockUpdateSettings.mockResolvedValue({ status: 'applying', restart_required: false });
    const { container } = render(GeneralPanel);
    await vi.waitFor(() => {
      expect(container.querySelector('#listenPort')).toBeTruthy();
    });
    const input = container.querySelector('#listenPort') as HTMLInputElement;
    await fireEvent.input(input, { target: { value: '8080' } });
    const handle = settingsForm.panels.get('general');
    await handle!.save();
    expect(mockUpdateSettings).toHaveBeenCalledWith(expect.objectContaining({ server: { listen: ':8080' } }));
    expect(showToast).toHaveBeenCalledWith('settings.portHotApplyHint', 'success');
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
});
