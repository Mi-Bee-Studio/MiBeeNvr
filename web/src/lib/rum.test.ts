import { afterEach, describe, expect, it, vi } from 'vitest';
import { recordFirstFrameOnce, recordRum, rumEnabled, rumQueueLength, setRumEnabled } from './rum';

describe('rum telemetry', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
    // Drain the module queue through sampling-off records is not possible;
    // instead assert relative growth below.
  });

  it('is enabled by default and can be turned off', () => {
    expect(rumEnabled()).toBe(true);
    setRumEnabled(false);
    expect(rumEnabled()).toBe(false);
    setRumEnabled(true);
    expect(rumEnabled()).toBe(true);
  });

  it('samples at 10% (random gate)', () => {
    const before = rumQueueLength();
    vi.spyOn(Math, 'random').mockReturnValue(0.5);
    recordRum('long_task', { value_ms: 120 });
    expect(rumQueueLength()).toBe(before);

    vi.spyOn(Math, 'random').mockReturnValue(0.01);
    recordRum('long_task', { value_ms: 120 });
    expect(rumQueueLength()).toBe(before + 1);
  });

  it('reports the first frame only once per camera', () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.01);
    const before = rumQueueLength();
    recordFirstFrameOnce('cam-a', 'webrtc');
    recordFirstFrameOnce('cam-a', 'webrtc');
    recordFirstFrameOnce('cam-b', 'flv');
    expect(rumQueueLength()).toBe(before + 2);
  });

  it('records nothing when disabled', () => {
    setRumEnabled(false);
    const before = rumQueueLength();
    vi.spyOn(Math, 'random').mockReturnValue(0.01);
    recordRum('stall');
    expect(rumQueueLength()).toBe(before);
  });
});
