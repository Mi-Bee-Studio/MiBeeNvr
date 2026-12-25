// Surveillance-wall layout persistence (#1207).
//
// The wall's camera selection/order, capacity, photo-wall settings and saved
// combinations ("组合方案") normally live in this browser's localStorage —
// per-device, invisible to other browsers. This module owns the optional
// NVR-side source: one global document shared by every browser, stored in the
// NVR's SQLite ui_state table (GET/PUT /api/ui/layout).
//
// The browser copy is ALWAYS written as a mirror, so switching the source back
// to "local" keeps whatever was last applied. Concurrency is deliberately
// last-write-wins (user-ruled 2026-11-29): there is no revision/409 machinery,
// and a debounced saver collapses rapid wall edits into one PUT.
//
// Pure module (no Svelte state) so the composition/normalization rules are
// unit-testable.

import {
  CLASSIC_LAYOUT_DEFAULT,
  CLASSIC_LAYOUTS,
  MAX_GRID_CAMERAS_DEFAULT,
  MAX_GRID_CAMERAS_OPTIONS,
  WALL_ROTATION_DEFAULT,
  WALL_ROTATION_OPTIONS,
  WALL_TEMPLATE_DEFAULT,
  getClassicLayout,
  getMaxGridCameras,
  getWallRotationSecs,
  getWallTemplateId,
  isPhotoWallEnabled,
  isStrictSlotsEnabled,
  setClassicLayout,
  setMaxGridCameras,
  setPhotoWallEnabled,
  setStrictSlotsEnabled,
  setWallRotationSecs,
  setWallTemplateId,
  type ClassicLayout,
} from './preferences';
import {
  MAX_WALL_PRESETS,
  WALL_PRESET_STORAGE_KEY,
  listWallPresets,
  parseWallPreset,
  type WallPreset,
} from './wall-presets';
import { WALL_TEMPLATE_IDS } from './wall-layouts';

/** Camera selection/order — the key the wall has always used. */
export const CAMERA_SELECTION_STORAGE_KEY = 'dashboard-selected-cameras';
/** Which layout source is active: this browser's cache or the NVR document. */
export const LAYOUT_SOURCE_STORAGE_KEY = 'mibee_nvr_prefs_layout_source';
/** Default debounce for server writes: rapid chip clicks collapse into one PUT. */
export const LAYOUT_SAVE_DELAY_MS = 500;

export type LayoutSource = 'local' | 'nvr';

/** The complete wall document, shared by both sources. */
export interface SurveillanceLayout {
  cameraIds: string[];
  maxGridCameras: number;
  photoWall: boolean;
  rotationSecs: number;
  wallTemplateId: string;
  presets: WallPreset[];
  /** Classic-grid form (#1455): 'classic' | 'uniform' | 'stack'. */
  classicLayout: ClassicLayout;
  /** Strict slots (#1455): keep tier geometry with placeholder tiles. */
  strictSlots: boolean;
}

function isTemplateId(v: unknown): boolean {
  return typeof v === 'string' && (WALL_TEMPLATE_IDS as readonly string[]).includes(v);
}

function coerceGridCameras(v: unknown): number {
  return typeof v === 'number' && (MAX_GRID_CAMERAS_OPTIONS as readonly number[]).includes(v)
    ? v
    : MAX_GRID_CAMERAS_DEFAULT;
}

function coerceRotationSecs(v: unknown): number {
  return typeof v === 'number' && (WALL_ROTATION_OPTIONS as readonly number[]).includes(v) ? v : WALL_ROTATION_DEFAULT;
}

function coerceClassicLayout(v: unknown): ClassicLayout {
  return (CLASSIC_LAYOUTS as readonly string[]).includes(v as string) ? (v as ClassicLayout) : CLASSIC_LAYOUT_DEFAULT;
}

function normalizeCameraIds(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const entry of raw) {
    if (typeof entry !== 'string') continue;
    const id = entry.trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

/** Active layout source. Unknown/corrupt stored values fall back to `local`. */
export function getLayoutSource(): LayoutSource {
  try {
    return localStorage.getItem(LAYOUT_SOURCE_STORAGE_KEY) === 'nvr' ? 'nvr' : 'local';
  } catch {
    return 'local';
  }
}

export function setLayoutSource(source: LayoutSource): void {
  try {
    localStorage.setItem(LAYOUT_SOURCE_STORAGE_KEY, source);
  } catch (e) {
    console.warn('Failed to persist layout source:', e);
  }
}

/** Camera selection/order from the browser mirror. Corrupt data → empty. */
export function loadLocalCameraIds(): string[] {
  try {
    const raw = localStorage.getItem(CAMERA_SELECTION_STORAGE_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    return normalizeCameraIds(parsed);
  } catch {
    return [];
  }
}

export function saveLocalCameraIds(ids: string[]): void {
  try {
    localStorage.setItem(CAMERA_SELECTION_STORAGE_KEY, JSON.stringify(ids));
  } catch (e) {
    console.warn('Failed to persist camera selection:', e);
  }
}

/** Compose the current layout from the existing browser-local keys. */
export function readLocalLayout(): SurveillanceLayout {
  return {
    cameraIds: loadLocalCameraIds(),
    maxGridCameras: getMaxGridCameras(),
    photoWall: isPhotoWallEnabled(),
    rotationSecs: getWallRotationSecs(),
    wallTemplateId: getWallTemplateId(),
    presets: listWallPresets(),
    classicLayout: getClassicLayout(),
    strictSlots: isStrictSlotsEnabled(),
  };
}

/** Write a whole layout into the browser mirror (used after loading the NVR
 *  document, and on every local edit). */
export function writeLocalLayout(layout: SurveillanceLayout): void {
  saveLocalCameraIds(layout.cameraIds);
  setMaxGridCameras(layout.maxGridCameras);
  setPhotoWallEnabled(layout.photoWall);
  setWallRotationSecs(layout.rotationSecs);
  setWallTemplateId(layout.wallTemplateId);
  setClassicLayout(layout.classicLayout);
  setStrictSlotsEnabled(layout.strictSlots);
  try {
    localStorage.setItem(WALL_PRESET_STORAGE_KEY, JSON.stringify(layout.presets.slice(0, MAX_WALL_PRESETS)));
  } catch (e) {
    console.warn('Failed to persist wall presets:', e);
  }
}

/**
 * Validate a document received from the NVR. Returns null for non-objects;
 * otherwise every field is normalized with the same rules the picker enforces
 * (unsupported grid/rotation/template values fall back to their defaults,
 * malformed presets are dropped, presets capped at three). This makes a
 * hand-edited server row or a stale client payload harmless.
 */
export function normalizeServerLayout(raw: unknown): SurveillanceLayout | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const doc = raw as Record<string, unknown>;

  const presets: WallPreset[] = [];
  if (Array.isArray(doc.presets)) {
    for (const entry of doc.presets) {
      if (presets.length >= MAX_WALL_PRESETS) break;
      const preset = parseWallPreset(entry, presets.length);
      if (!preset) continue;
      presets.push({
        ...preset,
        maxGridCameras: coerceGridCameras(preset.maxGridCameras),
        rotationSecs: coerceRotationSecs(preset.rotationSecs),
      });
    }
  }

  return {
    cameraIds: normalizeCameraIds(doc.cameraIds),
    maxGridCameras: coerceGridCameras(doc.maxGridCameras),
    photoWall: doc.photoWall === true,
    rotationSecs: coerceRotationSecs(doc.rotationSecs),
    wallTemplateId: isTemplateId(doc.wallTemplateId) ? (doc.wallTemplateId as string) : WALL_TEMPLATE_DEFAULT,
    presets,
    classicLayout: coerceClassicLayout(doc.classicLayout),
    strictSlots: doc.strictSlots === true,
  };
}

export interface LayoutSaverOptions {
  /** Persist one document (the API client's PUT). */
  save: (layout: SurveillanceLayout) => Promise<unknown>;
  /** Debounce window; defaults to LAYOUT_SAVE_DELAY_MS. */
  delayMs?: number;
  /** Called on a failed save; the saver stays usable for later edits. */
  onError?: (error: unknown) => void;
}

export interface LayoutSaver {
  /** Queue a document; only the latest is written after the debounce. */
  queue: (layout: SurveillanceLayout) => void;
  /** Write any pending document now and await it. */
  flush: () => Promise<void>;
  /** Drop a pending document (e.g. the user switched back to local). */
  cancel: () => void;
}

/**
 * Debounced last-write-wins saver. Failures never throw into the caller —
 * the wall keeps working from the browser mirror and the next edit retries.
 */
export function createLayoutSaver(opts: LayoutSaverOptions): LayoutSaver {
  const delayMs = opts.delayMs ?? LAYOUT_SAVE_DELAY_MS;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let pending: SurveillanceLayout | null = null;
  let chain: Promise<void> = Promise.resolve();

  function clearTimer(): void {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
  }

  async function run(): Promise<void> {
    if (pending === null) return;
    const doc = pending;
    pending = null;
    try {
      await opts.save(doc);
    } catch (error) {
      opts.onError?.(error);
    }
  }

  return {
    queue(layout: SurveillanceLayout): void {
      pending = layout;
      clearTimer();
      timer = setTimeout(() => {
        timer = null;
        chain = chain.then(run);
      }, delayMs);
    },
    async flush(): Promise<void> {
      clearTimer();
      chain = chain.then(run);
      await chain;
    },
    cancel(): void {
      clearTimer();
      pending = null;
    },
  };
}
