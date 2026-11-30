import { describe, it, expect } from 'vitest';
import { countDeviceTypes, matchesDeviceTypeFilter, type DeviceTypeFilter } from '$lib/device-type-filter';
import type { Camera } from '$lib/api';

const cam = (over: Partial<Camera>): Camera => ({ id: 'x', name: 'x', status: 'stopped', ...over }) as Camera;

const video = cam({ id: 'v', encoding: 'h265' });
const thermal = cam({ id: 't', encoding: 'h264', imaging_type: 'thermal' });
const audio = cam({ id: 'a', encoding: 'audio' });

describe('device type filter', () => {
  it('classifies audio-only devices separately from cameras', () => {
    expect(matchesDeviceTypeFilter(audio, 'audio')).toBe(true);
    expect(matchesDeviceTypeFilter(audio, 'camera')).toBe(false);
    expect(matchesDeviceTypeFilter(video, 'audio')).toBe(false);
    expect(matchesDeviceTypeFilter(video, 'camera')).toBe(true);
  });

  it('treats thermal channels as cameras but exposes their own filter', () => {
    expect(matchesDeviceTypeFilter(thermal, 'thermal')).toBe(true);
    expect(matchesDeviceTypeFilter(thermal, 'camera')).toBe(true);
    expect(matchesDeviceTypeFilter(video, 'thermal')).toBe(false);
  });

  it('all matches every device', () => {
    const all: DeviceTypeFilter[] = ['all'];
    for (const f of all) {
      expect(matchesDeviceTypeFilter(video, f)).toBe(true);
      expect(matchesDeviceTypeFilter(thermal, f)).toBe(true);
      expect(matchesDeviceTypeFilter(audio, f)).toBe(true);
    }
  });

  it('counts each bucket with thermal inside cameras', () => {
    const counts = countDeviceTypes([video, thermal, audio]);
    expect(counts).toEqual({ all: 3, camera: 2, thermal: 1, audio: 1 });
  });

  it('counts an empty list as zero', () => {
    expect(countDeviceTypes([])).toEqual({ all: 0, camera: 0, thermal: 0, audio: 0 });
  });
});
