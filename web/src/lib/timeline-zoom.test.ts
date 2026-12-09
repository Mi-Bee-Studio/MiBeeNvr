import { describe, expect, it } from 'vitest';
import {
  clampView,
  isZoomed,
  panView,
  pickTickStep,
  tickValues,
  viewWithSpan,
  wheelZoomFactor,
  zoomView,
} from './timeline-zoom';

const DAY = { start: 0, end: 86400 };

describe('timeline-zoom', () => {
  it('zooms around the anchor keeping its relative position', () => {
    const v = zoomView(DAY, 43200, 0.5, DAY, 60);
    expect(v).toEqual({ start: 21600, end: 64800 });
    const w = zoomView({ start: 0, end: 3600 }, 900, 0.5, DAY, 60);
    expect(w.start).toBeCloseTo(450);
    expect(w.end).toBeCloseTo(2250);
  });

  it('respects the minimum span and the bounds', () => {
    const v = zoomView({ start: 100, end: 200 }, 150, 0.01, DAY, 60);
    expect(v.end - v.start).toBe(60);
    expect(zoomView({ start: 0, end: 3600 }, 0, 1000, DAY, 60)).toEqual(DAY);
  });

  it('clamps pans and out-of-range views to the bounds', () => {
    expect(panView({ start: 0, end: 3600 }, -500, DAY)).toEqual({ start: 0, end: 3600 });
    expect(panView({ start: 82800, end: 86400 }, 500, DAY)).toEqual({ start: 82800, end: 86400 });
    expect(panView({ start: 1000, end: 2000 }, 500, DAY)).toEqual({ start: 1500, end: 2500 });
    expect(clampView({ start: -10, end: 100000 }, DAY)).toEqual(DAY);
  });

  it('centres a preset span and reports zoom state', () => {
    expect(viewWithSpan(100, 3600, DAY, 60)).toEqual({ start: 0, end: 3600 });
    expect(viewWithSpan(43200, 600, DAY, 60)).toEqual({ start: 42900, end: 43500 });
    expect(isZoomed(DAY, DAY)).toBe(false);
    expect(isZoomed({ start: 0, end: 3600 }, DAY)).toBe(true);
  });

  it('maps wheel deltas to zoom factors', () => {
    expect(wheelZoomFactor({ deltaY: -100, deltaMode: 0 })).toBeLessThan(1);
    expect(wheelZoomFactor({ deltaY: 100, deltaMode: 0 })).toBeGreaterThan(1);
    expect(wheelZoomFactor({ deltaY: 3, deltaMode: 1 })).toBeCloseTo(wheelZoomFactor({ deltaY: 48, deltaMode: 0 }));
  });

  it('picks nice tick steps and aligns ticks to the origin', () => {
    expect(pickTickStep(86400, 8)).toBe(10800);
    expect(pickTickStep(3600, 8)).toBe(600);
    expect(pickTickStep(60, 8)).toBe(10);
    expect(tickValues({ start: 3500, end: 5500 }, 600, 1, 0)).toEqual([3600, 4200, 4800, 5400]);
    const origin = Date.UTC(2026, 0, 1);
    expect(tickValues({ start: origin + 61_000, end: origin + 200_000 }, 60, 1000, origin)).toEqual([
      origin + 120_000,
      origin + 180_000,
    ]);
  });
});
