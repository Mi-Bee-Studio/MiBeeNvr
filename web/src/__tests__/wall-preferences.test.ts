import { describe, it, expect, beforeEach } from 'vitest';
import {
  isWallKioskEnabled,
  setWallKioskEnabled,
  isWallLowPowerEnabled,
  setWallLowPowerEnabled,
} from '$lib/preferences';

describe('wall preferences', () => {
  beforeEach(() => localStorage.clear());

  it('defaults both wall switches to off', () => {
    expect(isWallKioskEnabled()).toBe(false);
    expect(isWallLowPowerEnabled()).toBe(false);
  });

  it('round-trips both switches', () => {
    setWallKioskEnabled(true);
    setWallLowPowerEnabled(true);
    expect(isWallKioskEnabled()).toBe(true);
    expect(isWallLowPowerEnabled()).toBe(true);
    setWallKioskEnabled(false);
    setWallLowPowerEnabled(false);
    expect(isWallKioskEnabled()).toBe(false);
    expect(isWallLowPowerEnabled()).toBe(false);
  });

  it('treats corrupt stored values as off', () => {
    localStorage.setItem('mibee_nvr_prefs_wall_kiosk', 'yes');
    localStorage.setItem('mibee_nvr_prefs_wall_low_power', '{bad');
    expect(isWallKioskEnabled()).toBe(false);
    expect(isWallLowPowerEnabled()).toBe(false);
  });
});
