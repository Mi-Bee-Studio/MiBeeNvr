import { afterEach, describe, it, expect } from 'vitest';
import { formatMergeWindowLabel, formatFileSize, formatDuration } from './format';
import { setLang, state } from './i18n/index.svelte';

afterEach(() => setLang('en'));

describe('formatMergeWindowLabel', () => {
  // window_start values come back from the API as UTC RFC3339 ("...Z").
  // Expected labels are computed from the same Date so the test is
  // timezone-independent (CI runs UTC, dev machines run CST).
  const ws = '2026-09-08T16:00:00Z';
  const d = new Date(ws);
  const pad = (n: number) => String(n).padStart(2, '0');
  const datePart = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

  it('renders date-only for natural-day windows (midnight-aligned, time part is noise)', () => {
    const label = formatMergeWindowLabel(ws, 'natural-day');
    expect(label).toBe(datePart);
    expect(label).toMatch(/^\d{4}-\d{2}-\d{2}$/);
  });

  it('renders date-only for the other day-aligned windows (24h / 7d / 30d)', () => {
    for (const dl of ['24h', '7d', '30d']) {
      expect(formatMergeWindowLabel(ws, dl)).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    }
  });

  it('includes HH:mm for sub-day windows (1h / 8h / 12h) that repeat within a day', () => {
    for (const dl of ['1h', '8h', '12h']) {
      const label = formatMergeWindowLabel(ws, dl);
      expect(label).toBe(`${datePart} ${pad(d.getHours())}:${pad(d.getMinutes())}`);
      expect(label).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
    }
  });

  it('falls back to the raw string when the timestamp is unparseable', () => {
    expect(formatMergeWindowLabel('not-a-date', 'natural-day')).toBe('not-a-date');
  });
});

describe('formatDuration (locale-aware units)', () => {
  it('keeps the existing English and Chinese output', () => {
    setLang('en');
    expect(formatDuration(5432)).toBe('1h 30m 32s');
    expect(formatDuration(32)).toBe('32s');
    setLang('zh');
    expect(formatDuration(5432)).toBe('1时 30分 32秒');
    expect(formatDuration(32)).toBe('32秒');
  });

  it('localizes Russian units instead of falling back to English', () => {
    setLang('ru');
    expect(formatDuration(5432)).toBe('1 ч 30 мин 32 с');
    expect(formatDuration(192)).toBe('3 мин 12 с');
    expect(formatDuration(12)).toBe('12 с');
  });

  it('already knows Japanese units for the upcoming ja dictionary', () => {
    // ja.json is not in main yet (PR #1388); exercise the unit table directly.
    state.currentLang = 'ja';
    expect(formatDuration(5432)).toBe('1時間 30分 32秒');
    expect(formatDuration(32)).toBe('32秒');
  });

  it('localizes Swedish units', () => {
    setLang('sv');
    expect(formatDuration(5432)).toBe('1 tim 30 min 32 s');
    expect(formatDuration(192)).toBe('3 min 12 s');
    expect(formatDuration(12)).toBe('12 s');
  });

  it('falls back to English for an unknown language', () => {
    state.currentLang = 'xx';
    expect(formatDuration(5432)).toBe('1h 30m 32s');
  });
});

describe('formatFileSize (existing helper, used by the merge history list)', () => {
  it('formats MB values', () => {
    expect(formatFileSize(1994946)).toBe('1.90 MB');
  });
});
