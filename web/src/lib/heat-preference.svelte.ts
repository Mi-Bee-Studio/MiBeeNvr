// heat-preference.svelte.ts — whether recording bands are colored by motion
// score (#435) or drawn as neutral coverage. Shared by DayTimeline and
// TimelineBar and remembered across visits. Default off: with AI events drawn
// as their own lane, the per-segment heat color mostly competes with them.

const KEY = 'nvr.timelineHeat';

function load(): boolean {
  try {
    return globalThis.localStorage?.getItem(KEY) === '1';
  } catch {
    return false;
  }
}

export const heatPref = $state({ on: load() });

export function setHeat(on: boolean): void {
  heatPref.on = on;
  try {
    globalThis.localStorage?.setItem(KEY, on ? '1' : '0');
  } catch {
    // storage unavailable (private mode) — keep the in-memory value
  }
}
