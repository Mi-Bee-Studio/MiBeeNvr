import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import ServicesPanel from '$lib/../routes/settings/ServicesPanel.svelte';
import { settingsForm } from '$lib/settings/settings-form.svelte';
import { showToast } from '$lib/toast.svelte';
import type { ServicesSettings } from '$lib/api';

vi.mock('$lib/i18n', () => ({ t: (key: string) => key }));

// SettingsCard renders a ChevronDown.
vi.mock('lucide-svelte', () => ({ ChevronDown: () => document.createElement('span') }));

vi.mock('$lib/toast.svelte', () => ({ showToast: vi.fn() }));

const mockGetServices = vi.hoisted(() => vi.fn());
const mockUpdateServices = vi.hoisted(() => vi.fn());
vi.mock('$lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('$lib/api')>();
  return { ...actual, getServicesSettings: mockGetServices, updateServicesSettings: mockUpdateServices };
});

const sample: ServicesSettings = {
  ftp: { enabled: false, port: 2121, passive_port_range: '2122-2140', username: '', password_configured: false },
  sntp: { enabled: false, listen: ':123' },
  discovery: { udp_enabled: true, mdns_enabled: true },
  webrtc: { enabled: true },
  flv: { enabled: true },
  pprof: { enabled: false },
  credential_probe: { enabled: false },
};

async function renderPanel(): Promise<HTMLElement> {
  mockGetServices.mockResolvedValue(sample);
  mockUpdateServices.mockResolvedValue({ status: 'updated', restart_required: false });
  const { container } = render(ServicesPanel);
  await vi.waitFor(() => expect(container.querySelector('button[aria-label="settings.services.ftp"]')).toBeTruthy());
  return container;
}

function toggle(container: HTMLElement, label: string): HTMLButtonElement {
  return container.querySelector(`button[aria-label="${label}"]`) as HTMLButtonElement;
}

describe('ServicesPanel', () => {
  beforeEach(() => {
    settingsForm.clear();
    mockGetServices.mockReset();
    mockUpdateServices.mockReset();
    vi.mocked(showToast).mockClear();
  });
  afterEach(() => cleanup());

  it('renders the loaded service states without marking the form dirty', async () => {
    const container = await renderPanel();
    expect(toggle(container, 'settings.services.ftp').getAttribute('aria-checked')).toBe('false');
    expect(toggle(container, 'settings.services.discoveryUdp').getAttribute('aria-checked')).toBe('true');
    expect(toggle(container, 'settings.services.discoveryMdns').getAttribute('aria-checked')).toBe('true');
    expect(toggle(container, 'settings.services.webrtc').getAttribute('aria-checked')).toBe('true');
    expect(toggle(container, 'settings.services.flv').getAttribute('aria-checked')).toBe('true');
    expect(toggle(container, 'settings.services.pprof').getAttribute('aria-checked')).toBe('false');
    expect(toggle(container, 'settings.services.credentialProbe').getAttribute('aria-checked')).toBe('false');
    expect(settingsForm.isDirty('services')).toBe(false);
  });

  it('enabling FTP reveals its fields and save sends the whole services block', async () => {
    const container = await renderPanel();
    await fireEvent.click(toggle(container, 'settings.services.ftp'));
    await vi.waitFor(() => expect(container.querySelector('#ftp-port')).toBeTruthy());
    expect(settingsForm.isDirty('services')).toBe(true);

    const panel = settingsForm.panels.get('services')!;
    await panel.save();

    expect(mockUpdateServices).toHaveBeenCalledTimes(1);
    const sent = mockUpdateServices.mock.calls[0][0];
    expect(sent.ftp).toMatchObject({ enabled: true, port: 2121, passive_port_range: '2122-2140' });
    expect(sent.discovery).toEqual({ udp_enabled: true, mdns_enabled: true });
    expect(sent.webrtc).toEqual({ enabled: true });
    expect(sent.flv).toEqual({ enabled: true });
    expect(settingsForm.isDirty('services')).toBe(false);
  });

  it('rejects an invalid FTP port before calling the API', async () => {
    const container = await renderPanel();
    await fireEvent.click(toggle(container, 'settings.services.ftp'));
    await vi.waitFor(() => expect(container.querySelector('#ftp-port')).toBeTruthy());
    await fireEvent.input(container.querySelector('#ftp-port')!, { target: { value: '0' } });

    const panel = settingsForm.panels.get('services')!;
    await expect(panel.save()).rejects.toThrow();
    expect(mockUpdateServices).not.toHaveBeenCalled();
    expect(showToast).toHaveBeenCalledWith('settings.services.validationPort', 'error');
  });
});