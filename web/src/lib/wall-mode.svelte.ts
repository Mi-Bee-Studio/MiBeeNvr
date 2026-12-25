// Reactive wall/kiosk state shared by the Header, the wall route and the
// fullscreen button. Pure decisions live in wall-mode.ts.
import {
  isWallKioskEnabled,
  setWallKioskEnabled,
  isWallLowPowerEnabled,
  setWallLowPowerEnabled,
} from './preferences';
import { shouldHideAppChrome, shouldHideWallToolbar } from './wall-mode';

let kiosk = $state(isWallKioskEnabled());
let lowPower = $state(isWallLowPowerEnabled());
let fullscreen = $state(false);
let pinned = $state(false);
let hideTimer: ReturnType<typeof setTimeout> | null = null;

function clearHideTimer(): void {
  if (hideTimer !== null) {
    clearTimeout(hideTimer);
    hideTimer = null;
  }
}

export function isWallKiosk(): boolean {
  return kiosk;
}

export function isWallFullscreen(): boolean {
  return fullscreen;
}

export function isWallMode(): boolean {
  return kiosk || fullscreen;
}

/** Low-power wall optimizations (default off; see preferences). */
export function isWallLowPower(): boolean {
  return lowPower;
}

export function setWallLowPower(on: boolean): void {
  lowPower = on;
  setWallLowPowerEnabled(on);
}

export function isWallChromePinned(): boolean {
  return pinned;
}

export function setWallKiosk(on: boolean): void {
  kiosk = on;
  setWallKioskEnabled(on);
  if (!on) {
    pinned = false;
    clearHideTimer();
  }
}

export function setWallFullscreen(on: boolean): void {
  fullscreen = on;
  if (!on) {
    pinned = false;
    clearHideTimer();
  }
}

/** Bring the chrome back; autoHideMs > 0 re-hides it after that delay. */
export function revealWallChrome(autoHideMs = 0): void {
  pinned = true;
  clearHideTimer();
  if (autoHideMs > 0) {
    hideTimer = setTimeout(() => {
      pinned = false;
      hideTimer = null;
    }, autoHideMs);
  }
}

/** Hide the chrome after the pointer leaves (only in wall mode). */
export function scheduleHideWallChrome(delayMs = 4000): void {
  clearHideTimer();
  if (!(kiosk || fullscreen)) return;
  hideTimer = setTimeout(() => {
    pinned = false;
    hideTimer = null;
  }, delayMs);
}

export function hideWallChromeNow(): void {
  pinned = false;
  clearHideTimer();
}

export function isAppChromeHidden(route: string): boolean {
  return shouldHideAppChrome({ fullscreen, kiosk, pinned, route });
}

export function isWallToolbarHidden(): boolean {
  return shouldHideWallToolbar({ wallMode: kiosk || fullscreen, pinned });
}
