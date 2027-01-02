import { afterEach, describe, it, expect } from 'vitest';
import { findSegmentAt, parseDayStart, formatLength, epochMsToDaySec } from '$lib/timeline-utils';
import { setLang, state } from '$lib/i18n/index.svelte';

afterEach(() => setLang('en'));

describe('findSegmentAt', () => {
  const segments = [
    { id: 'a', startSec: 0, endSec: 300 }, // 00:00–00:05
    { id: 'b', startSec: 600, endSec: 1200 }, // 00:10–00:20
    { id: 'c', startSec: 3600, endSec: 5400 }, // 01:00–01:30
  ];

  it('hits a segment exactly', () => {
    const r = findSegmentAt(segments, 100);
    expect(r.seg?.id).toBe('a');
    expect(r.offset).toBe(100);
    expect(r.snapped).toBe(false);
  });

  it('hits segment boundaries (start)', () => {
    const r = findSegmentAt(segments, 600);
    expect(r.seg?.id).toBe('b');
    expect(r.offset).toBe(0);
    expect(r.snapped).toBe(false);
  });

  it('hits segment boundaries (end)', () => {
    const r = findSegmentAt(segments, 5400);
    expect(r.seg?.id).toBe('c');
    expect(r.offset).toBe(1800);
    expect(r.snapped).toBe(false);
  });

  it('snaps forward to next segment when target is in a gap', () => {
    // 400s is between a (ends 300) and b (starts 600) → snap to b start
    const r = findSegmentAt(segments, 400);
    expect(r.seg?.id).toBe('b');
    expect(r.offset).toBe(0);
    expect(r.snapped).toBe(true);
  });

  it('snaps forward to next segment near prior segment end', () => {
    // 350s is just after a ends → snap to b start
    const r = findSegmentAt(segments, 350);
    expect(r.seg?.id).toBe('b');
    expect(r.snapped).toBe(true);
  });

  it('snaps backward to prior segment when target is after all segments', () => {
    // 99999s is after everything → snap to end of last segment c
    const r = findSegmentAt(segments, 99999);
    expect(r.seg?.id).toBe('c');
    expect(r.offset).toBe(1800);
    expect(r.snapped).toBe(true);
  });

  it('snaps forward when target is before first segment', () => {
    const segs = [{ id: 'x', startSec: 100, endSec: 200 }];
    const r = findSegmentAt(segs, 50);
    expect(r.seg?.id).toBe('x');
    expect(r.offset).toBe(0);
    expect(r.snapped).toBe(true);
  });

  it('returns null for empty segments', () => {
    const r = findSegmentAt([], 100);
    expect(r.seg).toBeNull();
    expect(r.offset).toBe(0);
    expect(r.snapped).toBe(false);
  });

  it('handles unsorted input by sorting internally', () => {
    const unsorted = [
      { id: 'c', startSec: 3600, endSec: 5400 },
      { id: 'a', startSec: 0, endSec: 300 },
      { id: 'b', startSec: 600, endSec: 1200 },
    ];
    const r = findSegmentAt(unsorted, 400);
    expect(r.seg?.id).toBe('b');
    expect(r.snapped).toBe(true);
  });
});

describe('parseDayStart', () => {
  // parseDayStart returns LOCAL midnight (the user's calendar day), so the
  // timezone-safe assertion is equality with new Date(y,m-1,d).getTime() —
  // which itself uses local time. Asserting a specific UTC instant would
  // depend on the test runner's timezone and break in CI.
  it('parses YYYY-MM-DD to local midnight', () => {
    expect(parseDayStart('2026-06-16')).toBe(new Date(2026, 5, 16).getTime());
  });

  it('handles month/year correctly', () => {
    expect(parseDayStart('2026-01-01')).toBe(new Date(2026, 0, 1).getTime());
  });
});

describe('epochMsToDaySec', () => {
  it('converts epoch ms to seconds from local midnight', () => {
    const dayStart = parseDayStart('2026-06-16');
    // Local 06:00 = 21600 seconds from local midnight
    const sixAM = new Date(2026, 5, 16, 6, 0, 0).getTime();
    expect(epochMsToDaySec(sixAM, dayStart)).toBe(21600);
  });

  it('returns negative for times before day start', () => {
    const dayStart = parseDayStart('2026-06-16');
    // Local 23:00 the previous day is 1h before local midnight
    const prev = new Date(2026, 5, 15, 23, 0, 0).getTime();
    expect(epochMsToDaySec(prev, dayStart)).toBe(-3600);
  });
});

describe('formatLength', () => {
  it('formats seconds only', () => {
    expect(formatLength(45)).toBe('45s');
  });

  it('formats minutes + seconds', () => {
    expect(formatLength(200)).toBe('3m20s');
  });

  it('formats hours + minutes', () => {
    expect(formatLength(3900)).toBe('1h05m');
  });

  it('formats zero', () => {
    expect(formatLength(0)).toBe('0s');
  });

  it('localizes compact units for zh, ru and ja (ja ready for PR #1388)', () => {
    setLang('zh');
    expect(formatLength(45)).toBe('45秒');
    expect(formatLength(200)).toBe('3分20秒');
    expect(formatLength(3900)).toBe('1时05分');

    setLang('ru');
    expect(formatLength(45)).toBe('45 с');
    expect(formatLength(200)).toBe('3 мин 20 с');
    expect(formatLength(3900)).toBe('1 ч 05 мин');

    // ja.json is not in main yet (PR #1388); exercise the unit table directly.
    state.currentLang = 'ja';
    expect(formatLength(45)).toBe('45秒');
    expect(formatLength(200)).toBe('3分20秒');
    expect(formatLength(3900)).toBe('1時間05分');

    setLang('sv');
    expect(formatLength(45)).toBe('45 s');
    expect(formatLength(200)).toBe('3 min 20 s');
    expect(formatLength(3900)).toBe('1 tim 05 min');
  });
});
