import { render, cleanup } from '@testing-library/svelte';
import { describe, it, expect, afterEach } from 'vitest';
import QrCode from '$lib/components/QrCode.svelte';

describe('QrCode', () => {
  afterEach(cleanup);

  it('renders a QR svg with the given size and label', () => {
    const { container, getByRole } = render(QrCode, {
      props: { value: 'http://nvr.local:9090', size: 160, label: 'scan me' },
    });
    const svg = container.querySelector('svg')!;
    expect(svg).not.toBeNull();
    expect(svg.getAttribute('width')).toBe('160');
    expect(getByRole('img').getAttribute('aria-label')).toBe('scan me');
    // White quiet zone + dark modules — scanners need the contrast.
    expect(container.querySelector('rect[fill="#ffffff"]')).not.toBeNull();
    expect(container.querySelector('path[fill="#111111"]')).not.toBeNull();
  });

  it('produces different module paths for different values', () => {
    const a = render(QrCode, { props: { value: 'http://a.example' } });
    const pathA = a.container.querySelector('path')!.getAttribute('d');
    a.unmount();
    const b = render(QrCode, { props: { value: 'http://b.example' } });
    const pathB = b.container.querySelector('path')!.getAttribute('d');
    expect(pathA).not.toEqual(pathB);
  });

  it('falls back to the value as the accessible label', () => {
    const { getByRole } = render(QrCode, { props: { value: 'http://nvr.local' } });
    expect(getByRole('img').getAttribute('aria-label')).toBe('http://nvr.local');
  });

  // The phone-QR entries (Settings → About, setup completion) encode
  // origin + gateway base path — custom port and base path must both
  // survive encoding as a distinct, scannable payload (#86).
  it('encodes custom port and base path URLs as distinct payloads', () => {
    const plain = render(QrCode, { props: { value: 'http://192.168.1.30/' } });
    const plainPath = plain.container.querySelector('path')!.getAttribute('d');
    plain.unmount();

    const withPortAndBase = render(QrCode, {
      props: { value: 'http://192.168.1.30:9091/mibee/' },
    });
    const encodedPath = withPortAndBase.container.querySelector('path')!.getAttribute('d');
    expect(withPortAndBase.getByRole('img').getAttribute('aria-label')).toBe('http://192.168.1.30:9091/mibee/');
    withPortAndBase.unmount();

    expect(plainPath).toBeTruthy();
    expect(encodedPath).toBeTruthy();
    expect(plainPath).not.toEqual(encodedPath);
  });
});
