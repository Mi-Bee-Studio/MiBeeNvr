// Wall/kiosk mode decisions (pure).
//
// A dedicated screen (TV, touch panel, signage) wants the wall without the
// app chrome. Fullscreen alone is enough to auto-hide it; kiosk mode (a
// launcher-opened wall) additionally hides the wall toolbar. The chrome comes
// back on hover/tap/keyboard and hides again after a quiet period. Keeping the
// decisions here makes them unit-testable without a browser.

export interface ChromeVisibilityInput {
  fullscreen: boolean;
  kiosk: boolean;
  /** User explicitly brought the chrome back. */
  pinned: boolean;
  /** Active route, e.g. "/surveillance". */
  route: string;
}

/** True for the wall route (and its sub-paths). */
export function isWallRoute(route: string): boolean {
  return route === '/surveillance' || route.startsWith('/surveillance/');
}

/**
 * Whether the app header should auto-hide. Only the wall hides it: on any
 * other page the header is the only way back, so it stays.
 */
export function shouldHideAppChrome(input: ChromeVisibilityInput): boolean {
  if (input.pinned) return false;
  if (!input.fullscreen && !input.kiosk) return false;
  return isWallRoute(input.route);
}

/** Whether the wall's own toolbar should auto-hide in kiosk/fullscreen. */
export function shouldHideWallToolbar(input: { wallMode: boolean; pinned: boolean }): boolean {
  return input.wallMode && !input.pinned;
}

export interface KioskHash {
  /** null when the hash carries no kiosk flag. */
  kiosk: boolean | null;
  /** Hash with the kiosk flag removed (other params preserved). */
  hash: string;
}

/**
 * Read a `kiosk=1` flag from the hash query and return the cleaned hash.
 * The flag lives in the fragment so it never reaches server logs; callers
 * replace the URL immediately after reading it.
 */
export function parseKioskHash(hash: string): KioskHash {
  const q = hash.indexOf('?');
  if (q < 0) return { kiosk: null, hash };
  const path = hash.slice(0, q);
  const params = new URLSearchParams(hash.slice(q + 1));
  if (!params.has('kiosk')) return { kiosk: null, hash };
  const raw = params.get('kiosk');
  const kiosk = raw === '1' || raw === 'true';
  params.delete('kiosk');
  const rest = params.toString();
  return { kiosk, hash: rest ? path + '?' + rest : path };
}
