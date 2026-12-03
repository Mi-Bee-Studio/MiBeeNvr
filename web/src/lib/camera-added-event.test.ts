import { describe, it, expect } from 'vitest';
import { cameraAddedNotice } from './camera-added-event';

describe('cameraAddedNotice', () => {
  it("stays quiet for a user's own add — the adding UI already reported it", () => {
    expect(cameraAddedNotice({ source: 'manual', name: 'Front' })).toEqual({ tone: 'none' });
    // Also when the camera waits for activation.
    expect(cameraAddedNotice({ source: 'manual', activation_state: 'pending_activation' })).toEqual({ tone: 'none' });
  });

  it('messages an IP change of an existing camera as an update, not an add', () => {
    expect(cameraAddedNotice({ source: 'auto-rediscover', name: 'Front' })).toEqual({
      tone: 'info',
      key: 'cameras.autoRediscovered',
    });
  });

  it('announces a camera an engine enrolled on its own', () => {
    expect(cameraAddedNotice({ source: 'auto', name: 'Doorbell' })).toEqual({
      tone: 'success',
      key: 'cameras.autoDiscovered',
    });
  });

  it('warns that an engine-enrolled camera still needs credentials', () => {
    expect(cameraAddedNotice({ source: 'auto', activation_state: 'pending_activation' })).toEqual({
      tone: 'warning',
      key: 'cameras.autoDiscoveredPending',
    });
  });

  it('keeps the original notice for a missing or unknown source', () => {
    expect(cameraAddedNotice({ name: 'Front' })).toEqual({
      tone: 'success',
      key: 'cameras.autoDiscovered',
    });
    expect(cameraAddedNotice({ source: 'something-new', activation_state: 'pending_activation' })).toEqual({
      tone: 'warning',
      key: 'cameras.autoDiscoveredPending',
    });
  });

  it('resolves every toast key in all three catalogs', async () => {
    const { default: zh } = await import('./i18n/zh.json');
    const { default: en } = await import('./i18n/en.json');
    const { default: ru } = await import('./i18n/ru.json');
    for (const key of ['cameras.autoDiscovered', 'cameras.autoDiscoveredPending', 'cameras.autoRediscovered']) {
      for (const catalog of [zh, en, ru]) {
        expect(catalog[key], `${key}`).toContain('{name}');
      }
    }
  });
});
