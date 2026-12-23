// Reactive wall/kiosk state shared by the Header, the wall route and the
// fullscreen button. Pure decisions live in wall-mode.ts.
import { getPreference, setPreference } from './preferences';
import { shouldHideAppChrome, shouldHideWallToolbar } from './wall-mode';

const KIOSK_PREF = 'wall_kiosk';

let kiosk = $state(getPreference<boolean>(KIOSK_PREF, false));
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

export function isWallChromePinned(): boolean {
  return pinned;
}

export function setWallKiosk(on: boolean): void {
  kiosk = on;
  setPreference(KIOSK_PREF, on);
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
