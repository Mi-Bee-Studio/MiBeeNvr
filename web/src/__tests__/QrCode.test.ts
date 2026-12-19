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
});
