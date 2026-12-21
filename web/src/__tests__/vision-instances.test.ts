import { describe, it, expect } from 'vitest';
import { cleanVisionInstances, invalidVisionInstanceIndexes, MAX_VISION_INSTANCES, maxVisionInstances, prunableVisionKeyNames } from '../lib/vision-instances';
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

describe('vision instance key/health-aware cleanup', () => {
  const ins2 = (name: string, url: string, extra: Partial<VisionInstanceConfig> = {}): VisionInstanceConfig => ({ name, url, ...extra });
  const active = new Set(['k1', 'k2']);
  const neverUsed = new Set(['k2']);

  it('exposes the 16-instance cap', () => {
    expect(MAX_VISION_INSTANCES).toBe(16);
  });

  it('flags instances pointing at a revoked or unknown key', () => {
    const list = [
      ins2('a', 'http://a', { apiKeyName: 'k1' }),
      ins2('b', 'http://b', { apiKeyName: 'revoked' }),
      ins2('c', 'http://c', { apiKeyName: 'missing' }),
    ];
    expect(invalidVisionInstanceIndexes(list, { activeKeyNames: active })).toEqual([1, 2]);
  });

  it('flags every instance whose key was never used', () => {
    const list = [
      ins2('a', 'http://a', { apiKeyName: 'k2' }),
      ins2('b', 'http://b', { apiKeyName: 'k2' }),
      ins2('c', 'http://c', { apiKeyName: 'k1' }),
    ];
    expect(invalidVisionInstanceIndexes(list, { activeKeyNames: active, neverUsedKeyNames: neverUsed })).toEqual([0, 1]);
  });

  it('scales the UI cap with online cameras, bounded by 1 and the absolute cap', () => {
    expect(maxVisionInstances(0)).toBe(1);
    expect(maxVisionInstances(3)).toBe(3);
    expect(maxVisionInstances(MAX_VISION_INSTANCES)).toBe(MAX_VISION_INSTANCES);
    expect(maxVisionInstances(25)).toBe(MAX_VISION_INSTANCES);
  });
});

describe('vision key cleanup helper', () => {
  it('flags revoked keys and unused unreferenced keys', () => {
    const keys = [
      { name: 'used', revoked: false, last_used: '2026-12-21T14:40:12Z' },
      { name: 'unused', revoked: false },
      { name: 'referenced', revoked: false },
      { name: 'revoked', revoked: true },
      { name: 'referenced-revoked', revoked: true },
    ];
    expect(prunableVisionKeyNames(keys, ['referenced', 'referenced-revoked'])).toEqual([
      'unused',
      'revoked',
      'referenced-revoked',
    ]);
  });

  it('keeps everything that has been used or is referenced', () => {
    const keys = [
      { name: 'used', revoked: false, last_used: '2026-12-21T14:40:12Z' },
      { name: 'referenced', revoked: false },
    ];
    expect(prunableVisionKeyNames(keys, new Set(['referenced']))).toEqual([]);
  });
});
