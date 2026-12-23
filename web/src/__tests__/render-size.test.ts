import { describe, it, expect } from 'vitest';
import { fitRenderSize } from '$lib/render-size';

const src = (width: number, height: number) => ({ width, height });

describe('fitRenderSize', () => {
  it('keeps the source size when the box is unknown', () => {
    expect(fitRenderSize(src(1920, 1080), { width: 0, height: 0 })).toEqual({ width: 1920, height: 1080 });
  });

  it('renders at the displayed size instead of the 2K source size', () => {
    const out = fitRenderSize(src(2560, 1440), { width: 450, height: 250 }, { dpr: 1, maxDpr: 1 });
    expect(out.width).toBeLessThanOrEqual(450);
    expect(out.height).toBeLessThanOrEqual(250);
    expect(out.width / out.height).toBeCloseTo(2560 / 1440, 1);
    expect(out.width).toBeGreaterThan(400);
  });

  it('honours the device pixel ratio up to the cap', () => {
    const one = fitRenderSize(src(1920, 1080), { width: 400, height: 300 }, { dpr: 1, maxDpr: 2 });
    const two = fitRenderSize(src(1920, 1080), { width: 400, height: 300 }, { dpr: 2, maxDpr: 2 });
    expect(two.width).toBeGreaterThan(one.width);
    const capped = fitRenderSize(src(1920, 1080), { width: 400, height: 300 }, { dpr: 3, maxDpr: 2 });
    expect(capped).toEqual(two);
  });

  it('never upscales beyond the source resolution', () => {
    expect(fitRenderSize(src(320, 240), { width: 1000, height: 800 }, { dpr: 2, maxDpr: 2 })).toEqual({
      width: 320,
      height: 240,
    });
  });

  it('keeps one tile aspect even in a very wide box', () => {
    const out = fitRenderSize(src(1920, 1080), { width: 1000, height: 100 }, { dpr: 1, maxDpr: 1 });
    expect(out.width / out.height).toBeCloseTo(1920 / 1080, 1);
    expect(out.height).toBeLessThanOrEqual(100);
  });

  it('clamps to at least one pixel', () => {
    const out = fitRenderSize(src(1920, 1080), { width: 1, height: 1 }, { dpr: 1, maxDpr: 1 });
    expect(out.width).toBeGreaterThanOrEqual(1);
    expect(out.height).toBeGreaterThanOrEqual(1);
  });
});
