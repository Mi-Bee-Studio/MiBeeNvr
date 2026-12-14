import { describe, expect, it } from 'vitest';
import { clusterSpans, eventColor, eventRank, pxToSpan } from './timeline-events';

const span = (start: number, end: number, item = `${start}`) => ({ start, end, item });

describe('clusterSpans', () => {
  it('returns nothing for no events', () => {
    expect(clusterSpans([], 10)).toEqual([]);
  });

  it('merges spans whose gap is within mergeGap and keeps the rest apart', () => {
    const out = clusterSpans([span(0, 10), span(15, 20), span(100, 110)], 5);
    expect(out.map((c) => [c.start, c.end, c.count])).toEqual([
      [0, 20, 2],
      [100, 110, 1],
    ]);
  });

  it('splits the same events again when the gap shrinks (zoom in)', () => {
    const spans = [span(0, 10), span(15, 20)];
    expect(clusterSpans(spans, 5)).toHaveLength(1);
    expect(clusterSpans(spans, 4)).toHaveLength(2);
  });

  it('counts covered time as the union, not the block length', () => {
    const [c] = clusterSpans([span(0, 10), span(5, 12), span(14, 16)], 5);
    expect(c.start).toBe(0);
    expect(c.end).toBe(16);
    expect(c.count).toBe(3);
    expect(c.covered).toBe(14); // 0–12 plus 14–16
  });

  it('keeps a long span when a shorter one sits inside it', () => {
    const [c] = clusterSpans([span(0, 100), span(10, 20)], 0);
    expect(c.end).toBe(100);
    expect(c.covered).toBe(100);
    expect(c.count).toBe(2);
  });

  it('accepts unsorted input and point events', () => {
    const out = clusterSpans([span(50, 50, 'b'), span(0, 0, 'a'), span(1, 1, 'c')], 2);
    expect(out.map((c) => [c.start, c.end, c.count, c.first])).toEqual([
      [0, 1, 2, 'a'],
      [50, 50, 1, 'b'],
    ]);
  });

  it('colors a block by its highest-ranked event', () => {
    const motion = { event_type: 'motion', class_name: '' };
    const person = { event_type: 'person', class_name: 'person' };
    const [c] = clusterSpans(
      [
        { start: 0, end: 5, item: motion },
        { start: 6, end: 8, item: person },
        { start: 9, end: 12, item: motion },
      ],
      2,
      eventRank,
    );
    expect(c.first).toBe(motion);
    expect(c.top).toBe(person);
  });
});

describe('pxToSpan', () => {
  it('converts a pixel gap to axis units', () => {
    expect(pxToSpan(4, 86400, 1200)).toBe(288); // 24h over 1200px: 4px ≈ 4.8min
    expect(pxToSpan(4, 300, 1200)).toBe(1); // 5min view: 4px = 1s
  });
  it('returns 0 before the track has a width', () => {
    expect(pxToSpan(4, 86400, 0)).toBe(0);
  });
});

describe('eventColor / eventRank', () => {
  it('puts severity above class and person above plain motion', () => {
    expect(eventRank({ severity: 'critical', class_name: 'person' })).toBeGreaterThan(
      eventRank({ class_name: 'person' }),
    );
    expect(eventRank({ class_name: 'person' })).toBeGreaterThan(eventRank({ event_type: 'motion' }));
    expect(eventColor({ class_name: 'person' })).not.toBe(eventColor({ event_type: 'motion' }));
  });
});
