/**
 * Zoom / pan math shared by DayTimeline and TimelineBar.
 *
 * A view is a [start, end] window (any linear unit — DayTimeline uses
 * seconds-from-midnight, TimelineBar epoch-ms) inside fixed bounds. All
 * helpers are pure so they can be unit tested without a DOM.
 */

export interface TimeView {
  start: number;
  end: number;
}

/** Clamp a view into bounds, keeping its span (shrunk only if it exceeds bounds). */
export function clampView(v: TimeView, bounds: TimeView): TimeView {
  const full = bounds.end - bounds.start;
  let span = Math.min(v.end - v.start, full);
  if (!(span > 0)) span = full;
  let start = v.start;
  if (start < bounds.start) start = bounds.start;
  if (start + span > bounds.end) start = bounds.end - span;
  return { start, end: start + span };
}

/**
 * Zoom around an anchor point: the anchor keeps its on-screen position.
 * factor < 1 zooms in, > 1 zooms out. Span is limited to [minSpan, bounds].
 */
export function zoomView(v: TimeView, anchor: number, factor: number, bounds: TimeView, minSpan: number): TimeView {
  const span = v.end - v.start;
  const full = bounds.end - bounds.start;
  const next = Math.max(Math.min(minSpan, full), Math.min(full, span * factor));
  const ratio = span > 0 ? (anchor - v.start) / span : 0.5;
  return clampView({ start: anchor - ratio * next, end: anchor - ratio * next + next }, bounds);
}

/** Set an exact span centred on `center`. */
export function viewWithSpan(center: number, span: number, bounds: TimeView, minSpan: number): TimeView {
  const full = bounds.end - bounds.start;
  const s = Math.max(Math.min(minSpan, full), Math.min(full, span));
  return clampView({ start: center - s / 2, end: center + s / 2 }, bounds);
}

/** Shift the view by `delta` units. */
export function panView(v: TimeView, delta: number, bounds: TimeView): TimeView {
  return clampView({ start: v.start + delta, end: v.end + delta }, bounds);
}

export function isZoomed(v: TimeView, bounds: TimeView): boolean {
  return v.end - v.start < (bounds.end - bounds.start) * 0.999;
}

/** Wheel deltaY → zoom factor (deltaMode 1 = lines, 2 = pages). */
export function wheelZoomFactor(e: { deltaY: number; deltaMode: number }): number {
  const px = e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1);
  return Math.exp(Math.max(-300, Math.min(300, px)) * 0.002);
}

// Nice tick steps in seconds: 1s … 6h.
const TICK_STEPS = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600];

/** Smallest nice step (seconds) that yields at most `maxTicks` ticks across `spanSec`. */
export function pickTickStep(spanSec: number, maxTicks: number): number {
  for (const s of TICK_STEPS) {
    if (spanSec / s <= maxTicks) return s;
  }
  return TICK_STEPS[TICK_STEPS.length - 1];
}

/**
 * Tick positions (same unit as the view) aligned to multiples of the step.
 * `unitPerSec` is 1 for second-based views and 1000 for ms-based views;
 * `origin` is the value step multiples are aligned to (local midnight).
 */
export function tickValues(v: TimeView, stepSec: number, unitPerSec: number, origin: number): number[] {
  const step = stepSec * unitPerSec;
  const out: number[] = [];
  let x = origin + Math.ceil((v.start - origin) / step) * step;
  for (; x <= v.end + 1e-9 && out.length < 500; x += step) out.push(x);
  return out;
}
