// Cameras page display mode (user request 2026-11-30): cards for rich status
// tiles, list for dense scanning of a large fleet. Per-device preference kept
// in localStorage, defaulting to the existing card layout.

export const CAMERAS_VIEW_STORAGE_KEY = 'mibee_nvr_prefs_cameras_view';

export type CamerasViewMode = 'card' | 'list';

export function getCamerasViewMode(): CamerasViewMode {
  try {
    return localStorage.getItem(CAMERAS_VIEW_STORAGE_KEY) === 'list' ? 'list' : 'card';
  } catch {
    return 'card';
  }
}

export function setCamerasViewMode(mode: CamerasViewMode): void {
  try {
    localStorage.setItem(CAMERAS_VIEW_STORAGE_KEY, mode);
  } catch (e) {
    console.warn('Failed to persist cameras view mode:', e);
  }
}
