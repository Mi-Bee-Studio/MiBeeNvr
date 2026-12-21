import { describe, it, expect } from 'vitest';
import { matchesCameraSearch } from '../lib/camera-search';
import type { Camera } from '../lib/api';

const camera = {
  id: 'cam-1',
  name: '工作室-东',
  protocol: 'rtsp',
  encoding: 'h264',
  url: 'rtsp://192.168.63.30:554/stream',
  group: '工作室',
  location: '7楼',
  brand: 'Hikvision',
  model: 'DS-2CD',
} as Camera;

describe('matchesCameraSearch', () => {
  it('matches everything for an empty or whitespace query', () => {
    expect(matchesCameraSearch(camera, '')).toBe(true);
    expect(matchesCameraSearch(camera, '   ')).toBe(true);
  });

  it('matches the name case-insensitively', () => {
    expect(matchesCameraSearch(camera, '工作室-东')).toBe(true);
    expect(matchesCameraSearch({ ...camera, name: 'Studio-East' }, 'studio')).toBe(true);
  });

  it.each([
    ['group', '工作室'],
    ['location', '7楼'],
    ['brand', 'hikvision'],
    ['model', 'ds-2cd'],
    ['url', '192.168.63.30'],
    ['protocol', 'rtsp'],
    ['encoding', 'h264'],
  ])('matches the %s field', (_field, query) => {
    expect(matchesCameraSearch(camera, query)).toBe(true);
  });

  it('requires every whitespace-separated term', () => {
    expect(matchesCameraSearch(camera, '工作室 rtsp')).toBe(true);
    expect(matchesCameraSearch(camera, '工作室 h265')).toBe(false);
  });

  it('returns false when nothing matches', () => {
    expect(matchesCameraSearch(camera, '不存在的设备')).toBe(false);
  });

  it('tolerates missing optional fields', () => {
    const minimal = { id: 'cam-2', name: 'Front', protocol: 'onvif', url: 'http://192.0.2.1/onvif' } as Camera;
    expect(matchesCameraSearch(minimal, 'front')).toBe(true);
    expect(matchesCameraSearch(minimal, '192.0.2.1')).toBe(true);
    expect(matchesCameraSearch(minimal, '工作室')).toBe(false);
  });
});
