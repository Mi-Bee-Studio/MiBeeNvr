import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import {
  CAMERA_SELECTION_STORAGE_KEY,
  LAYOUT_SOURCE_STORAGE_KEY,
  createLayoutSaver,
  getLayoutSource,
  loadLocalCameraIds,
  normalizeServerLayout,
  readLocalLayout,
  saveLocalCameraIds,
  setLayoutSource,
  writeLocalLayout,
  type SurveillanceLayout,
} from '$lib/surveillance-layout';
import { WALL_PRESET_STORAGE_KEY, type WallPreset } from '$lib/wall-presets';
import { setPreference } from '$lib/preferences';

const preset = (i: number, over: Partial<WallPreset> = {}): WallPreset => ({
  id: `p${i}`,
  name: `组合${i}`,
  cameraIds: ['cam-2'],
  maxGridCameras: 4,
  photoWall: false,
  rotationSecs: 0,
  wallTemplateId: 'hero',
  savedAt: i,
  ...over,
});

const layout = (over: Partial<SurveillanceLayout> = {}): SurveillanceLayout => ({
  cameraIds: ['cam-1', 'cam-2'],
  maxGridCameras: 6,
  photoWall: true,
  rotationSecs: 30,
  wallTemplateId: 'dual',
  presets: [preset(1)],
  classicLayout: 'classic',
  strictSlots: false,
  ...over,
});

describe('surveillance layout persistence', () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => {
    vi.useRealTimers();
    localStorage.clear();
  });

  it('defaults the layout source to the browser cache', () => {
    expect(getLayoutSource()).toBe('local');
    setLayoutSource('nvr');
    expect(localStorage.getItem(LAYOUT_SOURCE_STORAGE_KEY)).toBe('nvr');
    expect(getLayoutSource()).toBe('nvr');
    setLayoutSource('local');
    expect(getLayoutSource()).toBe('local');
  });

  it('treats unknown stored sources as local', () => {
    localStorage.setItem(LAYOUT_SOURCE_STORAGE_KEY, 'cloud');
    expect(getLayoutSource()).toBe('local');
  });

  it('loads and saves the local camera selection, tolerating corrupt data', () => {
    expect(loadLocalCameraIds()).toEqual([]);
    saveLocalCameraIds(['cam-1', 'cam-2']);
    expect(JSON.parse(localStorage.getItem(CAMERA_SELECTION_STORAGE_KEY)!)).toEqual(['cam-1', 'cam-2']);
    expect(loadLocalCameraIds()).toEqual(['cam-1', 'cam-2']);

    localStorage.setItem(CAMERA_SELECTION_STORAGE_KEY, '{not json');
    expect(loadLocalCameraIds()).toEqual([]);
    localStorage.setItem(CAMERA_SELECTION_STORAGE_KEY, '{"a":1}');
    expect(loadLocalCameraIds()).toEqual([]);
  });

  it('composes the local layout from the existing browser keys', () => {
    saveLocalCameraIds(['cam-9']);
    setPreference('max_grid_cameras', 9);
    setPreference('photo_wall', true);
    setPreference('wall_rotation_secs', 60);
    setPreference('wall_template', 'triple');
    localStorage.setItem(WALL_PRESET_STORAGE_KEY, JSON.stringify([preset(1), preset(2)]));

    expect(readLocalLayout()).toEqual({
      cameraIds: ['cam-9'],
      maxGridCameras: 9,
      photoWall: true,
      rotationSecs: 60,
      wallTemplateId: 'triple',
      presets: [preset(1), preset(2)],
      classicLayout: 'classic',
      strictSlots: false,
    });
  });

  it('writes every part of the layout into the browser mirror', () => {
    writeLocalLayout(layout());

    expect(loadLocalCameraIds()).toEqual(['cam-1', 'cam-2']);
    expect(localStorage.getItem('mibee_nvr_prefs_max_grid_cameras')).toBe('6');
    expect(localStorage.getItem('mibee_nvr_prefs_photo_wall')).toBe('true');
    expect(localStorage.getItem('mibee_nvr_prefs_wall_rotation_secs')).toBe('30');
    expect(localStorage.getItem('mibee_nvr_prefs_wall_template')).toBe('"dual"');
    expect(JSON.parse(localStorage.getItem(WALL_PRESET_STORAGE_KEY)!)).toEqual([preset(1)]);
  });

  it('normalizes a server document and falls back on unsupported values', () => {
    const normalized = normalizeServerLayout({
      cameraIds: [' cam-1 ', 'cam-1', '', 7, 'cam-2'],
      maxGridCameras: 7,
      photoWall: 'yes',
      rotationSecs: 17,
      wallTemplateId: 'not-a-template',
      presets: [preset(1), { name: '' }, preset(2), preset(3), preset(4)],
    });

    expect(normalized).not.toBeNull();
    expect(normalized!.cameraIds).toEqual(['cam-1', 'cam-2']);
    expect(normalized!.maxGridCameras).toBe(4);
    expect(normalized!.photoWall).toBe(false);
    expect(normalized!.rotationSecs).toBe(0);
    expect(normalized!.wallTemplateId).toBe('hero');
    expect(normalized!.presets).toEqual([preset(1), preset(2), preset(3)]);
  });

  it('accepts a valid server document unchanged', () => {
    expect(normalizeServerLayout(layout())).toEqual(layout());
  });

  it('rejects non-object server documents', () => {
    expect(normalizeServerLayout(null)).toBeNull();
    expect(normalizeServerLayout('nope')).toBeNull();
    expect(normalizeServerLayout([])).toBeNull();
  });

  it('debounces saves and only persists the latest layout', async () => {
    vi.useFakeTimers();
    const save = vi.fn().mockResolvedValue(undefined);
    const saver = createLayoutSaver({ save, delayMs: 500 });

    saver.queue(layout({ cameraIds: ['cam-1'] }));
    saver.queue(layout({ cameraIds: ['cam-2'] }));
    expect(save).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(499);
    expect(save).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);

    expect(save).toHaveBeenCalledTimes(1);
    expect(save.mock.calls[0][0].cameraIds).toEqual(['cam-2']);
  });

  it('flushes a pending layout immediately', async () => {
    const save = vi.fn().mockResolvedValue(undefined);
    const saver = createLayoutSaver({ save, delayMs: 500 });

    saver.queue(layout());
    await saver.flush();

    expect(save).toHaveBeenCalledTimes(1);
  });

  it('reports save failures without throwing and keeps working', async () => {
    const error = new Error('network down');
    const save = vi.fn().mockRejectedValueOnce(error).mockResolvedValue(undefined);
    const onError = vi.fn();
    const saver = createLayoutSaver({ save, onError, delayMs: 10 });

    saver.queue(layout());
    await expect(saver.flush()).resolves.toBeUndefined();
    expect(onError).toHaveBeenCalledWith(error);

    saver.queue(layout({ cameraIds: ['cam-3'] }));
    await saver.flush();
    expect(save).toHaveBeenCalledTimes(2);
  });

  it('cancel drops a queued save', async () => {
    vi.useFakeTimers();
    const save = vi.fn().mockResolvedValue(undefined);
    const saver = createLayoutSaver({ save, delayMs: 500 });

    saver.queue(layout());
    saver.cancel();
    await vi.advanceTimersByTimeAsync(500);

    expect(save).not.toHaveBeenCalled();
  });
});

describe('classic layout + strict slots (#1455)', () => {
  it('normalizes classicLayout to known forms and strictSlots to boolean', () => {
    const doc = normalizeServerLayout({
      cameraIds: ['a'],
      maxGridCameras: 4,
      photoWall: false,
      rotationSecs: 0,
      wallTemplateId: 'triple',
      presets: [],
      classicLayout: 'stack',
      strictSlots: true,
    });
    expect(doc?.classicLayout).toBe('stack');
    expect(doc?.strictSlots).toBe(true);
  });

  it('falls back to defaults on unknown values', () => {
    const doc = normalizeServerLayout({
      cameraIds: [],
      classicLayout: 'diagonal',
      strictSlots: 'yes',
    });
    expect(doc?.classicLayout).toBe('classic');
    expect(doc?.strictSlots).toBe(false);
  });

  it('round-trips through the whole document', () => {
    const layout = readLocalLayout();
    layout.classicLayout = 'uniform';
    layout.strictSlots = true;
    writeLocalLayout(layout);
    const again = readLocalLayout();
    expect(again.classicLayout).toBe('uniform');
    expect(again.strictSlots).toBe(true);
  });
});
