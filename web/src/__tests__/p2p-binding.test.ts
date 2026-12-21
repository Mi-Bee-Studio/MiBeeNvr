import { describe, expect, it } from 'vitest';
import { bindingQrSecondsLeft, formatBindingCountdown } from '$lib/p2p-binding';

describe('p2p binding helpers (#178)', () => {
  it('counts down whole seconds from the QR expiry timestamp', () => {
    const now = Date.parse('2026-12-21T08:00:00.000Z');
    expect(bindingQrSecondsLeft('2026-12-21T08:05:00.000Z', now)).toBe(300);
    expect(bindingQrSecondsLeft('2026-12-21T08:00:01.900Z', now)).toBe(1);
  });

  it('clamps expired, missing and invalid timestamps to zero', () => {
    const now = Date.parse('2026-12-21T08:00:00.000Z');
    expect(bindingQrSecondsLeft('2026-12-21T07:59:59.000Z', now)).toBe(0);
    expect(bindingQrSecondsLeft('', now)).toBe(0);
    expect(bindingQrSecondsLeft(undefined, now)).toBe(0);
    expect(bindingQrSecondsLeft('not-a-date', now)).toBe(0);
  });

  it('formats mm:ss countdowns', () => {
    expect(formatBindingCountdown(300)).toBe('5:00');
    expect(formatBindingCountdown(59)).toBe('0:59');
    expect(formatBindingCountdown(0)).toBe('0:00');
    expect(formatBindingCountdown(-4)).toBe('0:00');
    expect(formatBindingCountdown(Number.NaN)).toBe('0:00');
  });
});
