// Anonymous front-end telemetry (#1233). Records playback health signals
// (first frame, fallback, decode degradation, stalls, long tasks) and ships
// them in small batches to the local NVR. Never includes camera IDs, IPs or
// media; sampling defaults to 10% and can be disabled in the UI.

import { apiRequest } from '$lib/api';

const ENABLED_KEY = 'mibee_rum_enabled';
const SAMPLE_RATE = 0.1;
const FLUSH_MS = 30_000;
const MAX_QUEUE = 20;

export type RumKind =
  | 'first_frame'
  | 'stall'
  | 'protocol_fallback'
  | 'decode_degrade'
  | 'long_task';

interface RumEvent {
  type: RumKind;
  protocol?: string;
  value_ms?: number;
}

let queue: RumEvent[] = [];
let timer: ReturnType<typeof setInterval> | null = null;
let observer: PerformanceObserver | null = null;
const reportedFirstFrame = new Set<string>();

export function rumEnabled(): boolean {
  try {
    return localStorage.getItem(ENABLED_KEY) !== '0';
  } catch {
    return true;
  }
}

export function setRumEnabled(on: boolean): void {
  try {
    localStorage.setItem(ENABLED_KEY, on ? '1' : '0');
  } catch {
    /* private mode: keep the default */
  }
}

export function recordRum(type: RumKind, opts: { protocol?: string; value_ms?: number } = {}): void {
  if (!rumEnabled() || Math.random() > SAMPLE_RATE) return;
  queue.push({ type, protocol: opts.protocol, value_ms: opts.value_ms });
  if (queue.length >= MAX_QUEUE) void flush();
}

/** First frame per camera: counts only, no identifier leaves the browser. */
export function recordFirstFrameOnce(cameraId: string, protocol: string): void {
  if (reportedFirstFrame.has(cameraId)) return;
  reportedFirstFrame.add(cameraId);
  recordRum('first_frame', { protocol });
}

/**
 * Measures the first frame of a camera session (#1280): begin() when the
 * player starts connecting, observe() on the first 'playing'. Repeated
 * observations are ignored; reset() starts a new attempt (protocol switch).
 */
export class FirstFrameTracker {
  private starts = new Map<string, number>();
  private reported = new Set<string>();

  constructor(private now: () => number = () => Date.now()) {}

  begin(cameraId: string): void {
    this.starts.set(cameraId, this.now());
    this.reported.delete(cameraId);
  }

  /** Returns elapsed ms once per attempt, null for repeats/unknown cameras. */
  observe(cameraId: string): number | null {
    if (this.reported.has(cameraId)) return null;
    if (!this.starts.has(cameraId)) this.starts.set(cameraId, this.now());
    this.reported.add(cameraId);
    const start = this.starts.get(cameraId) ?? this.now();
    return Math.max(0, Math.round(this.now() - start));
  }

  reset(cameraId: string): void {
    this.starts.delete(cameraId);
    this.reported.delete(cameraId);
  }
}

export function recordProtocolFallback(from: string, to: string): void {
  recordRum('protocol_fallback', { protocol: from + '->' + to });
}

async function flush(): Promise<void> {
  if (!queue.length) return;
  const events = queue.splice(0, 50);
  try {
    await apiRequest('/rum', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ events }),
      keepalive: true,
    });
  } catch {
    // Telemetry must never affect playback: drop the batch.
  }
}

/** Call once from the app shell. Idempotent. */
export function initRum(): void {
  if (timer) return;
  timer = setInterval(() => void flush(), FLUSH_MS);
  if (typeof PerformanceObserver !== 'undefined') {
    try {
      observer = new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          recordRum('long_task', { value_ms: Math.round(entry.duration) });
        }
      });
      observer.observe({ entryTypes: ['longtask'] });
    } catch {
      observer = null; // browser without longtask support
    }
  }
  if (typeof window !== 'undefined') {
    window.addEventListener('pagehide', () => void flush());
  }
}

/** Test-only visibility into the pending batch (no network involved). */
export function rumQueueLength(): number {
  return queue.length;
}
