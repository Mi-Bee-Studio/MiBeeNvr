// Timeline range selection for the clip dialog (#1278). Pure helpers so the
// drag state machine is testable without DOM events.

export interface ClipRange {
  start: number; // seconds
  end: number;
}

/** Clamp one edge to [0, duration] and keep two decimals. */
export function clampEdge(value: number, duration: number): number {
  if (!Number.isFinite(value) || duration <= 0) return 0;
  const v = Math.max(0, Math.min(value, duration));
  return Math.round(v * 100) / 100;
}

/** Ordered range from two dragged edges (dragging right-to-left is allowed). */
export function rangeFromDrag(anchor: number, cursor: number, duration: number): ClipRange {
  const a = clampEdge(anchor, duration);
  const c = clampEdge(cursor, duration);
  return a <= c ? { start: a, end: c } : { start: c, end: a };
}

/** Enforce a minimum length by moving the edge that was not pinned. */
export function enforceMinLength(range: ClipRange, duration: number, min = 1): ClipRange {
  const max = clampEdge(duration, duration);
  let start = clampEdge(range.start, max);
  let end = clampEdge(range.end, max);
  if (max <= 0) return { start: 0, end: 0 };
  if (end - start >= min) return { start, end };
  if (start + min <= max) end = start + min;
  else {
    end = max;
    start = Math.max(0, max - min);
  }
  return { start, end };
}

/** Convert a pointer position on the bar into seconds. */
export function timeAtRatio(ratio: number, duration: number): number {
  if (duration <= 0) return 0;
  return clampEdge(Math.max(0, Math.min(1, ratio)) * duration, duration);
}

export function percentOf(seconds: number, duration: number): number {
  if (duration <= 0) return 0;
  return Math.max(0, Math.min(100, (seconds / duration) * 100));
}
