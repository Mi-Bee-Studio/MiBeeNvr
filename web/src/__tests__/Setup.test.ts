import { render, cleanup, waitFor, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

const { setupMock } = vi.hoisted(() => ({
  setupMock: vi.fn(),
}));

vi.mock('$lib/api', () => ({
  setupApi: setupMock,
  storeToken: vi.fn(),
}));

import Setup from '../routes/Setup.svelte';

// Setup wizard completion state (#86 phase 1): after a successful setup the
// wizard now shows the phone-QR completion card instead of auto-redirecting,
// so the user can open the console on their phone right away.

beforeEach(() => {
  window.location.hash = '';
  // jsdom has no matchMedia; ThemeToggle queries prefers-color-scheme.
  vi.stubGlobal(
    'matchMedia',
    vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  );
  // The wizard probes /api/health on mount for the gateway-admin exemption.
  vi.stubGlobal(
    'fetch',
    vi.fn(() =>
      Promise.resolve({
        ok: true,
        json: () => Promise.resolve({ gateway_admin: false }),
      } as unknown as Response),
    ),
  );
  setupMock.mockReset();
});

afterEach(() => {
  vi.unstubAllGlobals();
  cleanup();
});

async function fillForm(container: HTMLElement) {
  const user = container.querySelector('#setup-username') as HTMLInputElement;
  const pass = container.querySelector('#setup-password') as HTMLInputElement;
  const confirm = container.querySelector('#setup-confirm') as HTMLInputElement;
  // Svelte bind:value only updates on input events — set values via fireEvent.
  await fireEvent.input(user, { target: { value: 'admin' } });
  await fireEvent.input(pass, { target: { value: 'longenough123' } });
  await fireEvent.input(confirm, { target: { value: 'longenough123' } });
  return container.querySelector('form')!;
}

describe('Setup completion QR', () => {
  it('shows the phone QR completion state instead of auto-redirecting', async () => {
    setupMock.mockResolvedValue({ token: 'test-token', expires_at: 4102444800000 });
    const { container } = render(Setup);

    await fireEvent.submit(await fillForm(container));

    await waitFor(() => {
      expect(container.querySelector('.qr-card')).not.toBeNull();
    });
    // No auto-redirect: the console entry is now an explicit button (#86).
    expect(window.location.hash).toBe('');
    expect(setupMock).toHaveBeenCalledTimes(1);
    // The QR encodes origin + base path of the current browser session
    // (the mono URL text beside the code is the same consoleUrl payload).
    const urlText = Array.from(container.querySelectorAll('div.font-mono'))
      .map((e) => e.textContent)
      .join('');
    expect(urlText).toMatch(/^http:\/\/localhost(:\d+)?\//);
  });

  it('navigates to the console when the entry button is clicked', async () => {
    setupMock.mockResolvedValue({ token: 'test-token', expires_at: 4102444800000 });
    const { container } = render(Setup);

    await fireEvent.submit(await fillForm(container));
    await waitFor(() => {
      expect(container.querySelector('.qr-card')).not.toBeNull();
    });

    const buttons = Array.from(container.querySelectorAll('button'));
    const enter = buttons.find((b) => b.textContent!.includes('Open the console'));
    expect(enter).toBeTruthy();
    await fireEvent.click(enter!);
    expect(window.location.hash).toBe('#/recordings');
  });

  it('stays on the form when setup fails', async () => {
    setupMock.mockRejectedValue(new Error('setup code mismatch'));
    const { container } = render(Setup);

    await fireEvent.submit(await fillForm(container));
    await new Promise((r) => setTimeout(r, 30));

    expect(container.querySelector('.qr-card')).toBeNull();
    expect(window.location.hash).toBe('');
    expect(container.querySelector('#setup-username')).not.toBeNull();
  });
});
