import { describe, it, expect, beforeEach } from 'vitest';
import { CAMERAS_VIEW_STORAGE_KEY, getCamerasViewMode, setCamerasViewMode } from '$lib/cameras-view';

describe('cameras view mode', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('defaults to the card layout', () => {
    expect(getCamerasViewMode()).toBe('card');
  });

  it('round-trips the list layout', () => {
    setCamerasViewMode('list');
    expect(localStorage.getItem(CAMERAS_VIEW_STORAGE_KEY)).toBe('list');
    expect(getCamerasViewMode()).toBe('list');
    setCamerasViewMode('card');
    expect(getCamerasViewMode()).toBe('card');
  });

  it('falls back to cards for unknown stored values', () => {
    localStorage.setItem(CAMERAS_VIEW_STORAGE_KEY, 'table');
    expect(getCamerasViewMode()).toBe('card');
  });
});
