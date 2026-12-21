// timeline-events.ts — shared event-lane logic for DayTimeline and TimelineBar.
//
// Both timelines draw AI events as a thin lane along the bottom of the
// recording track (the recording band itself stays a neutral coverage bar).
// Events are merged by on-screen distance, not by a fixed number of seconds:
// spans closer than a few pixels at the current zoom collapse into one block,
// and zooming in splits them apart again. Units are up to the caller (day
// seconds in DayTimeline, epoch ms in TimelineBar).

export interface EventSpan<T> {
  start: number;
  /** end ≥ start; point events use end = start */
  end: number;
  item: T;
}

export interface EventCluster<T> {
  start: number;
  end: number;
  /** number of events merged into this block */
  count: number;
  /** union length of the merged spans (gaps between them excluded) */
  covered: number;
  /** earliest event — click target */
  first: T;
  /** highest-ranked event — drives the block color */
  top: T;
}

/**
 * Merge spans whose gap is ≤ mergeGap (same unit as start/end). Overlapping
 * spans always merge. `rank` picks the event that colors the block.
 */
export function clusterSpans<T>(
  spans: readonly EventSpan<T>[],
  mergeGap: number,
  rank: (item: T) => number = () => 0,
): EventCluster<T>[] {
  const sorted = spans
    .filter((s) => Number.isFinite(s.start) && Number.isFinite(s.end))
    .map((s) => (s.end < s.start ? { ...s, end: s.start } : s))
    .sort((a, b) => a.start - b.start || a.end - b.end);
  const out: EventCluster<T>[] = [];
  let cur: EventCluster<T> | null = null;
  for (const s of sorted) {
    if (cur && s.start - cur.end <= mergeGap) {
      // Only the part beyond the current end adds coverage.
      if (s.end > cur.end) {
        cur.covered += s.end - Math.max(s.start, cur.end);
        cur.end = s.end;
      }
      cur.count++;
      if (rank(s.item) > rank(cur.top)) cur.top = s.item;
    } else {
      if (cur) out.push(cur);
      cur = { start: s.start, end: s.end, count: 1, covered: s.end - s.start, first: s.item, top: s.item };
    }
  }
  if (cur) out.push(cur);
  return out;
}

/** Merge distance in axis units for a gap of `gapPx` pixels at the current zoom. */
export function pxToSpan(gapPx: number, viewSpan: number, trackPx: number): number {
  if (!(trackPx > 0) || !(viewSpan > 0)) return 0;
  return (gapPx * viewSpan) / trackPx;
}

interface ColorableEvent {
  severity?: string;
  class_name?: string;
  event_type?: string;
  /** ai_events.source; 'browser' = in-browser ONNX detector (not Vision). */
  source?: string;
}

const VEHICLES = ['car', 'vehicle', 'truck', 'bus', 'motorcycle', 'bicycle'];
const ANIMALS = ['cat', 'dog', 'animal', 'bird', 'horse'];

/**
 * Event color, shared by both timelines. Severity first, then object class.
 * The recording band underneath is neutral slate, so these stay readable and
 * none of them collide with a recording-format color.
 */
export function eventColor(evt: ColorableEvent): string {
  if (evt.severity === 'critical') return '#dc2626'; // red-600
  if (evt.severity === 'warning') return '#eab308'; // yellow-500
  // Browser-side AI gets its own hue so a local ONNX detection never reads as
  // a MiBeeVision event on the timeline (same reserved source the API uses).
  if (evt.source === 'browser') return '#0891b2'; // cyan-600
  const cn = (evt.class_name || '').toLowerCase();
  if (cn === 'person') return '#ea580c'; // orange-600
  if (VEHICLES.includes(cn)) return '#2563eb'; // blue-600
  if (ANIMALS.includes(cn)) return '#9333ea'; // purple-600
  return '#f59e0b'; // amber-500 — plain motion / anything else
}

/** Which event of a merged block decides its color (higher wins). */
export function eventRank(evt: ColorableEvent): number {
  if (evt.severity === 'critical') return 5;
  if (evt.severity === 'warning') return 4;
  const cn = (evt.class_name || '').toLowerCase();
  if (cn === 'person') return 3;
  if (VEHICLES.includes(cn) || ANIMALS.includes(cn)) return 2;
  return 1;
}

/** Pixels below which neighbouring events merge into one block. */
export const EVENT_MERGE_PX = 4;
