import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPoll } from './poll';

function setVisibility(v: 'visible' | 'hidden') {
  Object.defineProperty(document, 'visibilityState', { value: v, configurable: true });
  document.dispatchEvent(new Event('visibilitychange'));
}

describe('createPoll (#1219)', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    Object.defineProperty(navigator, 'onLine', { value: true, configurable: true });
    setVisibility('visible');
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('runs immediately and then on the base interval', async () => {
    const fn = vi.fn();
    const p = createPoll(fn, { interval: 10_000, jitter: 0 });
    p.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(fn).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(fn).toHaveBeenCalledTimes(2);
    p.stop();
  });

  it('stops polling while the tab is hidden and refreshes on return', async () => {
    const fn = vi.fn();
    const p = createPoll(fn, { interval: 10_000, jitter: 0 });
    p.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(fn).toHaveBeenCalledTimes(1);

    setVisibility('hidden');
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fn).toHaveBeenCalledTimes(1);

    setVisibility('visible');
    await vi.advanceTimersByTimeAsync(0);
    expect(fn).toHaveBeenCalledTimes(2);
    p.stop();
  });

  it('pauses while offline and resumes on reconnect', async () => {
    const fn = vi.fn();
    const p = createPoll(fn, { interval: 10_000, jitter: 0 });
    p.start();
    await vi.advanceTimersByTimeAsync(0);

    Object.defineProperty(navigator, 'onLine', { value: false, configurable: true });
    window.dispatchEvent(new Event('offline'));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fn).toHaveBeenCalledTimes(1);

    Object.defineProperty(navigator, 'onLine', { value: true, configurable: true });
    window.dispatchEvent(new Event('online'));
    await vi.advanceTimersByTimeAsync(0);
    expect(fn).toHaveBeenCalledTimes(2);
    p.stop();
  });

  it('backs off on failures and resets after a success', async () => {
    const fn = vi
      .fn()
      .mockRejectedValueOnce(new Error('down'))
      .mockRejectedValueOnce(new Error('down'))
      .mockResolvedValue(undefined);
    const onError = vi.fn();
    const p = createPoll(fn, { interval: 1_000, jitter: 0, backoffFactor: 2, maxInterval: 60_000, onError });
    p.start();
    await vi.advanceTimersByTimeAsync(0); // fail #1 → wait 2s
    await vi.advanceTimersByTimeAsync(1_999);
    expect(fn).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(fn).toHaveBeenCalledTimes(2); // fail #2 → wait 4s
    await vi.advanceTimersByTimeAsync(4_000);
    expect(fn).toHaveBeenCalledTimes(3); // success → back to 1s
    await vi.advanceTimersByTimeAsync(1_000);
    expect(fn).toHaveBeenCalledTimes(4);
    expect(onError).toHaveBeenCalledTimes(2);
    p.stop();
  });

  it('does not run again after stop', async () => {
    const fn = vi.fn();
    const p = createPoll(fn, { interval: 5_000, jitter: 0 });
    p.start();
    await vi.advanceTimersByTimeAsync(0);
    p.stop();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fn).toHaveBeenCalledTimes(1);
  });

  it('refresh runs immediately and clears the backoff', async () => {
    const fn = vi.fn().mockRejectedValueOnce(new Error('down')).mockResolvedValue(undefined);
    const p = createPoll(fn, { interval: 10_000, jitter: 0 });
    p.start();
    await vi.advanceTimersByTimeAsync(0);
    p.refresh();
    await vi.advanceTimersByTimeAsync(0);
    expect(fn).toHaveBeenCalledTimes(2);
    expect(p.nextDelay()).toBe(10_000);
    p.stop();
  });

  it('stretches the interval on slow or save-data connections', () => {
    Object.defineProperty(navigator, 'connection', {
      value: { effectiveType: '2g', saveData: false },
      configurable: true,
    });
    const p = createPoll(() => {}, { interval: 10_000, jitter: 0 });
    expect(p.nextDelay()).toBe(20_000);
    p.stop();
  });
});
