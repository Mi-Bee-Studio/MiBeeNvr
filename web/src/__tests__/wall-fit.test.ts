import { describe, it, expect } from 'vitest';
import { computeWallFit } from '$lib/wall-fit';

const vp = { width: 1360, height: 768 };

describe('computeWallFit', () => {
  it('returns an empty plan for no cameras', () => {
    expect(computeWallFit({ count: 0, viewport: vp })).toMatchObject({ cols: 0, rows: 0, width: 0, height: 0 });
  });

  it('fits one tile inside the viewport, centered, at 16:9', () => {
    const fit = computeWallFit({ count: 1, viewport: vp, insetTop: 68, insetBottom: 12, insetX: 12, gap: 12 });
    expect(fit.cols).toBe(1);
    expect(fit.rows).toBe(1);
    expect(fit.width).toBeLessThanOrEqual(vp.width - 24 + 0.01);
    expect(fit.height).toBeLessThanOrEqual(vp.height - 80 + 0.01);
    expect(fit.cellWidth / fit.cellHeight).toBeCloseTo(16 / 9, 2);
    expect(fit.left).toBeGreaterThanOrEqual(12);
    expect(fit.top).toBeGreaterThanOrEqual(68);
  });

  it('picks a balanced grid for nine tiles on 16:9', () => {
    const fit = computeWallFit({ count: 9, viewport: vp, insetTop: 68, insetBottom: 12, insetX: 12, gap: 12 });
    expect(fit.cols).toBe(3);
    expect(fit.rows).toBe(3);
    expect(fit.width).toBeLessThanOrEqual(vp.width - 24 + 0.01);
    expect(fit.height).toBeLessThanOrEqual(vp.height - 80 + 0.01);
  });

  it('never distorts: every cell keeps 16:9 and the wall stays inside the viewport', () => {
    for (const count of [1, 2, 3, 4, 6, 9, 12, 16]) {
      for (const viewport of [
        vp,
        { width: 1080, height: 1920 },
        { width: 2560, height: 1080 },
        { width: 800, height: 480 },
      ]) {
        const fit = computeWallFit({ count, viewport, gap: 8, insetTop: 0, insetX: 8, insetBottom: 8 });
        expect(fit.cellWidth / fit.cellHeight).toBeCloseTo(16 / 9, 2);
        expect(fit.width).toBeLessThanOrEqual(viewport.width - 16 + 0.01);
        expect(fit.height).toBeLessThanOrEqual(viewport.height - 8 + 0.01);
        expect(fit.cols * fit.rows).toBeGreaterThanOrEqual(count);
        expect(fit.left).toBeGreaterThanOrEqual(8 - 0.01);
      }
    }
  });

  it('respects the expanded single-tile view', () => {
    const fit = computeWallFit({ count: 9, viewport: vp, expanded: true, insetTop: 0, gap: 12 });
    expect(fit.cols).toBe(1);
    expect(fit.rows).toBe(1);
  });

  it('uses the photo-wall geometry when provided', () => {
    const fit = computeWallFit({
      count: 9,
      viewport: vp,
      photoWall: { cols: 4, rows: 3 },
      gap: 12,
      insetTop: 0,
      insetX: 12,
      insetBottom: 12,
    });
    expect(fit.cols).toBe(4);
    expect(fit.rows).toBe(3);
    expect(fit.cellWidth / fit.cellHeight).toBeCloseTo(16 / 9, 2);
  });

  it('prefers a single column on a portrait screen', () => {
    const fit = computeWallFit({
      count: 4,
      viewport: { width: 1080, height: 1920 },
      gap: 12,
      insetTop: 0,
      insetX: 8,
      insetBottom: 8,
    });
    expect(fit.cols).toBe(1);
  });
});
