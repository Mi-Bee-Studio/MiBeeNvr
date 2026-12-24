import { describe, it, expect } from 'vitest';
import { parseKioskHash, shouldHideAppChrome, shouldHideWallToolbar, isWallRoute } from '$lib/wall-mode';

describe('wall mode', () => {
  it('recognizes the wall route', () => {
    expect(isWallRoute('/surveillance')).toBe(true);
    expect(isWallRoute('/surveillance/foo')).toBe(true);
    expect(isWallRoute('/cameras')).toBe(false);
    expect(isWallRoute('')).toBe(false);
  });

  it('parses kiosk=1 out of the hash and cleans it', () => {
    expect(parseKioskHash('#/surveillance?kiosk=1')).toEqual({ kiosk: true, hash: '#/surveillance' });
    expect(parseKioskHash('#/surveillance?kiosk=0')).toEqual({ kiosk: false, hash: '#/surveillance' });
  });

  it('keeps unrelated hash parameters', () => {
    expect(parseKioskHash('#/recordings?date=2026-01-02&kiosk=1')).toEqual({
      kiosk: true,
      hash: '#/recordings?date=2026-01-02',
    });
  });

  it('reports no kiosk intent when the flag is absent', () => {
    expect(parseKioskHash('#/surveillance')).toEqual({ kiosk: null, hash: '#/surveillance' });
  });

  it('hides the app chrome only on the wall, in wall mode, when not pinned', () => {
    expect(shouldHideAppChrome({ fullscreen: true, kiosk: false, pinned: false, route: '/surveillance' })).toBe(true);
    expect(shouldHideAppChrome({ fullscreen: false, kiosk: true, pinned: false, route: '/surveillance' })).toBe(true);
    expect(shouldHideAppChrome({ fullscreen: true, kiosk: true, pinned: true, route: '/surveillance' })).toBe(false);
    expect(shouldHideAppChrome({ fullscreen: true, kiosk: false, pinned: false, route: '/cameras' })).toBe(false);
    expect(shouldHideAppChrome({ fullscreen: false, kiosk: false, pinned: false, route: '/surveillance' })).toBe(false);
  });

  it('hides the wall toolbar only in wall mode when the chrome is not pinned', () => {
    expect(shouldHideWallToolbar({ wallMode: true, pinned: false })).toBe(true);
    expect(shouldHideWallToolbar({ wallMode: true, pinned: true })).toBe(false);
    expect(shouldHideWallToolbar({ wallMode: false, pinned: false })).toBe(false);
  });
});
