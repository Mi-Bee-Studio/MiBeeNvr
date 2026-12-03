/**
 * One polling scheduler for the whole SPA (#1219).
 *
 * Every page used to own a raw setInterval: they kept firing in background
 * tabs, had no backoff after a backend restart, and could not be paused. This
 * helper keeps the same simple call shape while adding the behaviour the
 * pages actually need:
 *
 *   - pauses while the document is hidden or the browser is offline,
 *   - refreshes immediately when it resumes (no stale data on tab switch),
 *   - backs off on failures and resets on the first success,
 *   - stretches the interval on slow/save-data connections,
 *   - cancels pending work on stop() (component unmount).
 *
 * One instance per consumer — never a global singleton, because pages have
 * independent lifetimes.
 */

export interface PollOptions {
  /** Base interval in milliseconds (visible, online, healthy). */
  interval: number;
  /** Run immediately on start/resume. Default true. */
  immediate?: boolean;
  /** Multiplier per consecutive failure. Default 2. */
  backoffFactor?: number;
  /** Upper bound for the interval. Default max(interval * 10, 5 minutes). */
  maxInterval?: number;
  /** ±fraction of random jitter applied to every delay. Default 0.2. */
  jitter?: number;
  /** Called after each failure, before the backoff delay. */
  onError?: (err: unknown) => void;
}

export interface Poller {
  start(): void;
  stop(): void;
  /** Run now (resets the backoff) and reschedule. */
  refresh(): void;
  isRunning(): boolean;
  /** Interval that would be used for the next tick (after backoff/network). */
  nextDelay(): number;
}

interface ConnectionLike {
  saveData?: boolean;
  effectiveType?: string;
}

function slowNetworkMultiplier(): number {
  const nav = navigator as Navigator & { connection?: ConnectionLike };
  const c = nav.connection;
  if (!c) return 1;
  if (c.saveData) return 2;
  if (c.effectiveType === 'slow-2g' || c.effectiveType === '2g') return 2;
  return 1;
}

/** Debug registry (dev builds only) so E2E tests can assert what is active. */
function debugRegistry(): Record<string, unknown> | null {
  if (!import.meta.env.DEV) return null;
  const w = window as unknown as { __nvr_poll_debug?: Record<string, unknown> };
  if (!w.__nvr_poll_debug) w.__nvr_poll_debug = {};
  return w.__nvr_poll_debug;
}

export function createPoll(fn: () => unknown | Promise<unknown>, opts: PollOptions): Poller {
  const interval = Math.max(1000, opts.interval);
  const backoffFactor = opts.backoffFactor ?? 2;
  const maxInterval = opts.maxInterval ?? Math.max(interval * 10, 5 * 60_000);
  const jitter = opts.jitter ?? 0.2;
  const immediate = opts.immediate ?? true;

  let running = false;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let inFlight = false;
  let failures = 0;
  let lastRun = 0;
  let seq = 0;

  const id = 'poll-' + Math.random().toString(36).slice(2, 8);
  const registry = debugRegistry();

  function baseDelay(): number {
    const grown = interval * backoffFactor ** failures;
    return Math.min(maxInterval, Math.round(grown * slowNetworkMultiplier()));
  }

  function withJitter(ms: number): number {
    if (jitter <= 0) return ms;
    const delta = ms * jitter;
    return Math.max(1000, Math.round(ms - delta + Math.random() * delta * 2));
  }

  function publish(extra: Record<string, unknown> = {}): void {
    if (!registry) return;
    registry[id] = { interval: baseDelay(), failures, lastRun, ...extra };
  }

  function clearTimer(): void {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
  }

  function paused(): boolean {
    return document.visibilityState === 'hidden' || navigator.onLine === false;
  }

  function schedule(delayMs: number): void {
    clearTimer();
    if (!running) return;
    if (paused()) return; // resume() re-arms
    timer = setTimeout(() => {
      timer = null;
      void run();
    }, delayMs);
  }

  async function run(): Promise<void> {
    if (!running || inFlight) return;
    if (paused()) return;
    inFlight = true;
    const token = ++seq;
    lastRun = Date.now();
    try {
      await fn();
      if (token !== seq) return;
      failures = 0;
      publish({ state: 'ok' });
    } catch (err) {
      if (token !== seq) return;
      failures += 1;
      publish({ state: 'error' });
      opts.onError?.(err);
    } finally {
      if (token === seq) {
        inFlight = false;
        schedule(withJitter(baseDelay()));
      }
    }
  }

  function onVisibility(): void {
    if (!running) return;
    if (document.visibilityState === 'hidden') {
      clearTimer();
      publish({ state: 'hidden' });
      return;
    }
    publish({ state: 'visible' });
    void run();
  }

  function onOnline(): void {
    if (!running) return;
    if (navigator.onLine === false) {
      clearTimer();
      publish({ state: 'offline' });
      return;
    }
    void run();
  }

  return {
    start() {
      if (running) return;
      running = true;
      document.addEventListener('visibilitychange', onVisibility);
      window.addEventListener('online', onOnline);
      window.addEventListener('offline', onOnline);
      publish({ state: 'started' });
      if (immediate) void run();
      else schedule(withJitter(baseDelay()));
    },
    stop() {
      running = false;
      seq += 1; // invalidate any in-flight result
      clearTimer();
      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('online', onOnline);
      window.removeEventListener('offline', onOnline);
      if (registry) delete registry[id];
    },
    refresh() {
      if (!running) return;
      failures = 0;
      clearTimer();
      void run();
    },
    isRunning: () => running,
    nextDelay: () => withJitter(baseDelay()),
  };
}
