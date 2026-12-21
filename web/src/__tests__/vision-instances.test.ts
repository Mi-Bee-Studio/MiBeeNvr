import { describe, it, expect } from 'vitest';
import { cleanVisionInstances, invalidVisionInstanceIndexes } from '../lib/vision-instances';
import type { VisionInstanceConfig } from '../lib/api/settings';

const ins = (name: string, url: string, extra: Partial<VisionInstanceConfig> = {}): VisionInstanceConfig => ({ name, url, ...extra });

describe('vision instance cleanup', () => {
  it('keeps valid distinct instances, including disabled ones', () => {
    const list = [ins('a', 'http://a:9091'), ins('b', 'http://b:9091', { enabled: false })];
    expect(invalidVisionInstanceIndexes(list)).toEqual([]);
    expect(cleanVisionInstances(list)).toEqual(list);
  });

  it('flags blank names, blank urls and non-http urls', () => {
    const list = [ins('', 'http://a'), ins('b', ''), ins('c', 'ftp://x'), ins('d', 'http://d')];
    expect(invalidVisionInstanceIndexes(list)).toEqual([0, 1, 2]);
  });

  it('flags duplicate names and urls, keeping the first occurrence', () => {
    const list = [ins('a', 'http://a'), ins('a', 'http://b'), ins('c', 'http://a')];
    expect(invalidVisionInstanceIndexes(list)).toEqual([1, 2]);
    expect(cleanVisionInstances(list)).toEqual([ins('a', 'http://a')]);
  });

  it('handles an empty list', () => {
    expect(invalidVisionInstanceIndexes([])).toEqual([]);
    expect(cleanVisionInstances([])).toEqual([]);
  });
});
