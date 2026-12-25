import { render, cleanup } from '@testing-library/svelte';
import { describe, it, expect, vi, afterEach } from 'vitest';
import OnboardingPanel from '$lib/components/OnboardingPanel.svelte';

const getSettingsMock = vi.hoisted(() => vi.fn());
const getOnboardingStatusMock = vi.hoisted(() => vi.fn());

vi.mock('$lib/api', async (importOriginal) => {
  const orig = await importOriginal<typeof import('$lib/api')>();
  return {
    ...orig,
    getSettings: getSettingsMock,
    getOnboardingStatus: getOnboardingStatusMock,
  };
});
vi.mock('$lib/i18n', () => ({ t: (key: string) => key }));
vi.mock('$lib/toast.svelte', () => ({ showToast: vi.fn() }));
vi.mock('lucide-svelte', () => ({
  Wifi: () => document.createElement('span'),
  Search: () => document.createElement('span'),
  CheckCircle2: () => document.createElement('span'),
}));

describe('OnboardingPanel capability probe', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it('does not call the 409 status endpoint when the feature is disabled', async () => {
    getSettingsMock.mockResolvedValue({ camera_onboarding: { enabled: false } });
    render(OnboardingPanel);
    await vi.waitFor(() => expect(getSettingsMock).toHaveBeenCalled());
    expect(getOnboardingStatusMock).not.toHaveBeenCalled();
  });

  it('loads status only after the 200 capability says enabled', async () => {
    getSettingsMock.mockResolvedValue({ camera_onboarding: { enabled: true } });
    getOnboardingStatusMock.mockResolvedValue({ enabled: true, subnet: '192.0.2.0/24', alias_active: false, last_scan_found: 0 });
    render(OnboardingPanel);
    await vi.waitFor(() => expect(getOnboardingStatusMock).toHaveBeenCalled());
  });
});