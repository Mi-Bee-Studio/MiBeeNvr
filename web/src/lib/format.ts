import { state, currentLocale } from './i18n/index.svelte';

/**
 * Parse a server timestamp into a Date, treating zoneless timestamps as UTC.
 *
 * Several API surfaces (e.g. AI events) return SQLite timestamps like
 * "2026-08-25 06:19:51" — a UTC value with NO offset. `Date.parse`/`new Date`
 * read such strings as LOCAL time, shifting every display and deep link by the
 * browser's UTC offset (8h on a CST deployment). Strings that already carry an
 * offset (Z / +hh:mm) parse unchanged.
 */
export function parseServerDate(dateStr: string): Date {
  if (
    typeof dateStr === 'string' &&
    /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}/.test(dateStr) &&
    !/(?:Z|[+-]\d{2}:?\d{2})\s*$/.test(dateStr)
  ) {
    return new Date(dateStr.trim().replace(' ', 'T') + 'Z');
  }
  return new Date(dateStr);
}

/**
 * Format a date string in a locale-aware manner.
 */
export function formatDate(dateStr: string): string {
  const date = parseServerDate(dateStr);
  if (isNaN(date.getTime())) return dateStr;
  const lang = currentLocale();
  return date.toLocaleString(lang, {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

type DurationUnits = {
  hour: string;
  minute: string;
  second: string;
  /** Space between the number and its unit (Russian units are standalone words). */
  gap: string;
};

const DURATION_UNITS: Record<string, DurationUnits> = {
  en: { hour: 'h', minute: 'm', second: 's', gap: '' },
  zh: { hour: '时', minute: '分', second: '秒', gap: '' },
  ru: { hour: 'ч', minute: 'мин', second: 'с', gap: ' ' },
  ja: { hour: '時間', minute: '分', second: '秒', gap: '' },
  sv: { hour: 'tim', minute: 'min', second: 's', gap: ' ' },
};

/**
 * Format a duration in seconds to a human-readable string in the active UI
 * language. New locales must add their units to DURATION_UNITS; the fallback
 * is English so an unknown locale never prints an empty unit.
 * en: "1h 30m 15s" | zh: "1时 30分 15秒" | ru: "1 ч 30 мин 15 с"
 */
export function formatDuration(seconds: number): string {
  const hrs = Math.floor(seconds / 3600);
  const mins = Math.floor((seconds % 3600) / 60);
  const secs = Math.floor(seconds % 60);
  const units = DURATION_UNITS[state.currentLang] ?? DURATION_UNITS.en;
  const part = (value: number, unit: string) => `${value}${units.gap}${unit}`;

  if (hrs > 0) {
    return `${part(hrs, units.hour)} ${part(mins, units.minute)} ${part(secs, units.second)}`;
  }
  if (mins > 0) {
    return `${part(mins, units.minute)} ${part(secs, units.second)}`;
  }
  return part(secs, units.second);
}

/**
 * Format a timestamp as a locale-aware relative time ("5 minutes ago" / "5分钟前").
 * Falls back to formatDate for anything older than a week.
 */
export function formatRelativeTime(dateStr: string, now: Date = new Date()): string {
  const date = parseServerDate(dateStr);
  if (isNaN(date.getTime())) return dateStr;
  const lang = currentLocale();
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' });
  const diffMs = date.getTime() - now.getTime();
  const absSec = Math.abs(diffMs) / 1000;
  if (absSec < 60) return rtf.format(Math.round(diffMs / 1000), 'second');
  if (absSec < 3600) return rtf.format(Math.round(diffMs / 60000), 'minute');
  if (absSec < 86400) return rtf.format(Math.round(diffMs / 3600000), 'hour');
  if (absSec < 7 * 86400) return rtf.format(Math.round(diffMs / 86400000), 'day');
  return formatDate(dateStr);
}

/**
 * Format a timelapse-merge window_start as a row label. Day-aligned windows
 * (natural-day / 24h / 7d / 30d) always start at midnight, so the label shows
 * the date only; sub-day windows (1h / 8h / 12h) repeat within a day and need
 * the HH:mm part to tell rows apart.
 */
export function formatMergeWindowLabel(windowStart: string, durationLabel: string): string {
  const date = parseServerDate(windowStart);
  if (isNaN(date.getTime())) return windowStart;
  const pad = (n: number) => String(n).padStart(2, '0');
  const datePart = `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  if (['natural-day', '24h', '7d', '30d'].includes(durationLabel)) return datePart;
  return `${datePart} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/**
 * Short duration-label → i18n key map for timelapse merges (the settings
 * editor uses longer variants like "自然日（按午夜对齐）"). Shared by the
 * merge-history list and the timeline merge-strip tooltips.
 */
export const mergeDurationI18nKeys: Record<string, string> = {
  '1h': 'timelapseMerge.duration1h',
  '8h': 'timelapseMerge.duration8h',
  '12h': 'timelapseMerge.duration12h',
  '24h': 'timelapseMerge.duration24h',
  '7d': 'timelapseMerge.duration7d',
  '30d': 'timelapseMerge.duration30d',
  'natural-day': 'timelapseMerge.durationNaturalDay',
};

/**
 * Format bytes to a human-readable file size string.
 * e.g. "1.50 GB"
 */
export function formatFileSize(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let size = bytes;
  let unitIndex = 0;
  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024;
    unitIndex++;
  }
  return `${size.toFixed(2)} ${units[unitIndex]}`;
}

/**
 * Determine the best unit for a set of byte values (for chart axis).
 * Returns the divisor and unit label so all values use the same scale.
 */
export function getChartUnit(bytesArray: number[]): { divisor: number; unit: string } {
  const maxBytes = Math.max(...bytesArray, 0);
  const units = [
    { threshold: 1, divisor: 1, unit: 'B' },
    { threshold: 1024, divisor: 1024, unit: 'KB' },
    { threshold: 1024 * 1024, divisor: 1024 * 1024, unit: 'MB' },
    { threshold: 1024 * 1024 * 1024, divisor: 1024 * 1024 * 1024, unit: 'GB' },
  ];

  // Default to TB for very large values
  if (maxBytes >= 1024 * 1024 * 1024 * 1024) {
    return { divisor: 1024 * 1024 * 1024 * 1024, unit: 'TB' };
  }

  // Find the largest unit whose threshold is <= maxBytes
  for (let i = units.length - 1; i >= 0; i--) {
    if (maxBytes >= units[i].threshold) {
      return { divisor: units[i].divisor, unit: units[i].unit };
    }
  }
  return { divisor: 1, unit: 'B' };
}
