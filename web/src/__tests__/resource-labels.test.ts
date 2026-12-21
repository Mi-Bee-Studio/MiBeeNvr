import { describe, it, expect } from 'vitest';
import { cameraStatusKey, cameraStatusTone, resourceSourceKey, resourceTierKey } from '../lib/resource-labels';

describe('resourceTierKey', () => {
  it.each([
    ['tiny', 'resources.tier.tiny'],
    ['small', 'resources.tier.small'],
    ['normal', 'resources.tier.normal'],
    ['large', 'resources.tier.large'],
    ['NORMAL', 'resources.tier.normal'],
  ])('maps %s', (raw, key) => {
    expect(resourceTierKey(raw)).toBe(key);
  });

  it('returns null for unknown tiers', () => {
    expect(resourceTierKey('huge')).toBeNull();
    expect(resourceTierKey('')).toBeNull();
  });
});

describe('resourceSourceKey', () => {
  it.each([
    ['env', 'resources.source.env'],
    ['config', 'resources.source.config'],
    ['auto', 'resources.source.auto'],
    ['AUTO', 'resources.source.auto'],
  ])('maps %s', (raw, key) => {
    expect(resourceSourceKey(raw)).toBe(key);
  });

  it('returns null for unknown sources', () => {
    expect(resourceSourceKey('magic')).toBeNull();
  });
});

describe('cameraStatusKey / cameraStatusTone', () => {
  it.each([
    ['recording', 'cameras.statusRecording', 'success'],
    ['active', 'health.statusHealthy', 'success'],
    ['healthy', 'health.statusHealthy', 'success'],
    ['reconnecting', 'cameras.statusReconnecting', 'warning'],
    ['stopped', 'cameras.statusStopped', 'neutral'],
    ['error', 'cameras.statusError', 'error'],
    ['unknown', 'health.statusUnknown', 'neutral'],
    ['pending_activation', 'cameras.pendingActivation', 'warning'],
    ['Recording', 'cameras.statusRecording', 'success'],
  ])('maps %s', (raw, key, tone) => {
    expect(cameraStatusKey(raw)).toBe(key);
    expect(cameraStatusTone(raw)).toBe(tone);
  });

  it('falls back to neutral for an unknown status', () => {
    expect(cameraStatusKey('weird')).toBeNull();
    expect(cameraStatusTone('weird')).toBe('neutral');
  });
});
