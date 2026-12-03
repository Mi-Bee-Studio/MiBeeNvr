import { afterEach, describe, expect, it, vi } from 'vitest';
import { FirstFrameTracker, recordFirstFrameOnce, recordRum, rumEnabled, rumQueueLength, setRumEnabled } from './rum';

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

describe('first-frame tracker', () => {
  it('measures once per attempt and resets on protocol switch', () => {
    let now = 1000;
    const tracker = new FirstFrameTracker(() => now);
    tracker.begin('cam-a');
    now += 250;
    expect(tracker.observe('cam-a')).toBe(250);
    expect(tracker.observe('cam-a')).toBeNull(); // repeated playing ignored
    tracker.begin('cam-a'); // protocol switch starts a new attempt
    now += 90;
    expect(tracker.observe('cam-a')).toBe(90);
  });

  it('observes without begin from the first call', () => {
    let now = 5000;
    const tracker = new FirstFrameTracker(() => now);
    now += 40;
    expect(tracker.observe('cam-b')).toBe(0); // start lazily at the first observe
    tracker.reset('cam-b');
    now += 30;
    expect(tracker.observe('cam-b')).toBe(0);
  });
});
