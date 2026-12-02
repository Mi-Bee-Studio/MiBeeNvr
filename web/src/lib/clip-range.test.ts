import { describe, expect, it } from 'vitest';
import { clampEdge, enforceMinLength, percentOf, rangeFromDrag, timeAtRatio } from './clip-range';

describe('clip range helpers', () => {
  it('clamps edges into the recording', () => {
    expect(clampEdge(-5, 60)).toBe(0);
    expect(clampEdge(90, 60)).toBe(60);
    expect(clampEdge(12.345, 60)).toBe(12.35);
  });

  it('normalizes a backwards drag', () => {
    expect(rangeFromDrag(40, 10, 60)).toEqual({ start: 10, end: 40 });
    expect(rangeFromDrag(10, 40, 60)).toEqual({ start: 10, end: 40 });
  });

  it('enforces the minimum length by moving the free edge', () => {
    expect(enforceMinLength({ start: 10, end: 10.2 }, 60, 1)).toEqual({ start: 10, end: 11 });
    // Near the end: grow leftwards instead.
    expect(enforceMinLength({ start: 59.5, end: 60 }, 60, 1)).toEqual({ start: 59, end: 60 });
  });

  it('degenerate durations collapse to zero', () => {
    expect(clampEdge(10, 0)).toBe(0);
    expect(enforceMinLength({ start: 1, end: 2 }, 0)).toEqual({ start: 0, end: 0 });
    expect(percentOf(5, 0)).toBe(0);
    expect(timeAtRatio(0.5, 0)).toBe(0);
  });

  it('maps ratio to seconds and back', () => {
    expect(timeAtRatio(0.25, 80)).toBe(20);
    expect(percentOf(20, 80)).toBe(25);
    expect(timeAtRatio(2, 80)).toBe(80);
  });
});
