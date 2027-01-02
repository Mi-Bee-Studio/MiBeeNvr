/**
 * Timeline utility functions — pure logic extracted from TimelineBar.svelte
 * for unit testing. No DOM dependencies; reads the active i18n language for
 * compact duration labels.
 */
import { state } from './i18n/index.svelte';

export interface TimelineSegment {
  id: string;
  /** Seconds from day start (00:00) */
  startSec: number;
  /** Seconds from day start (00:00) */
  endSec: number;
}

export interface SeekResult {
  /** The segment containing or nearest to the target */
  seg: TimelineSegment | null;
  /** Offset in seconds within the segment */
  offset: number;
  /** True if target fell in a gap and was snapped */
  snapped: boolean;
}

/**
 * Find the segment containing targetSec, or snap to the nearest segment edge.
 *
 * @param segments  Time-ordered list of recording segments (any order accepted)
 * @param targetSec Target wall-clock position in seconds-from-midnight
 * @returns The hit/snapped segment + intra-segment offset + snapped flag
 */
export function findSegmentAt(segments: TimelineSegment[], targetSec: number): SeekResult {
  if (segments.length === 0) return { seg: null, offset: 0, snapped: false };

  // Exact hit?
  for (const seg of segments) {
    if (targetSec >= seg.startSec && targetSec <= seg.endSec) {
      return { seg, offset: targetSec - seg.startSec, snapped: false };
    }
  }

  // Gap — snap to nearest segment
  const sorted = [...segments].sort((a, b) => a.startSec - b.startSec);

  // Prefer snapping forward (to start of next segment after the gap)
  const nextSeg = sorted.find((s) => s.startSec > targetSec);
  if (nextSeg) {
    return { seg: nextSeg, offset: 0, snapped: true };
  }

  // Otherwise snap to end of last segment before the gap
  for (let i = sorted.length - 1; i >= 0; i--) {
    if (sorted[i].endSec <= targetSec) {
      return { seg: sorted[i], offset: sorted[i].endSec - sorted[i].startSec, snapped: true };
    }
  }

  return { seg: null, offset: 0, snapped: false };
}

/**
 * Convert a wall-clock epoch-ms to seconds-from-midnight for a given day start.
 */
export function epochMsToDaySec(epochMs: number, dayStartMs: number): number {
  return (epochMs - dayStartMs) / 1000;
}

/**
 * Parse a YYYY-MM-DD date string to LOCAL midnight epoch-ms.
 *
 * The day boundary is the user's local calendar day, not the UTC day — this
 * matches how recordings are displayed (the 24h timeline axis labels are local
 * hours) and how Recordings.svelte queries a selected day (local midnight →
 * ISO range). Using UTC midnight here would shift the entire axis by the
 * timezone offset (e.g. a recording at local 16:00 / UTC 08:00 would render at
 * the "08:00" tick instead of "16:00").
 */
export function parseDayStart(dateStr: string): number {
  const [y, m, d] = dateStr.split('-').map(Number);
  return new Date(y, m - 1, d).getTime();
}

/**
 * Format a length in seconds as a human-readable string (e.g. "1h05m", "3m20s", "45s").
 */
type CompactUnits = { hour: string; minute: string; second: string; gap: string };

const COMPACT_UNITS: Record<string, CompactUnits> = {
  en: { hour: 'h', minute: 'm', second: 's', gap: '' },
  zh: { hour: '时', minute: '分', second: '秒', gap: '' },
  ru: { hour: 'ч', minute: 'мин', second: 'с', gap: ' ' },
  ja: { hour: '時間', minute: '分', second: '秒', gap: '' },
  sv: { hour: 'tim', minute: 'min', second: 's', gap: ' ' },
};

export function formatLength(sec: number): string {
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = Math.floor(sec % 60);
  const units = COMPACT_UNITS[state.currentLang] ?? COMPACT_UNITS.en;
  const part = (value: number, unit: string) => `${value}${units.gap}${unit}`;
  const padded = (value: number) => String(value).padStart(2, '0');

  const pair = (a: number, unitA: string, b: number, unitB: string) =>
    units.gap ? `${a}${units.gap}${unitA} ${padded(b)}${units.gap}${unitB}` : `${a}${unitA}${padded(b)}${unitB}`;

  if (h > 0) return pair(h, units.hour, m, units.minute);
  if (m > 0) return pair(m, units.minute, s, units.second);
  return part(s, units.second);
}
