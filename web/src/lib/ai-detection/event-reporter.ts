/**
 * BrowserEventReporter — aggregates per-frame ONNX detections into AI events.
 *
 * The inference worker returns raw detections on nearly every decoded frame
 * (same object, many times). Writing each one to the NVR would flood the
 * ai_events table, so this reporter keeps one state machine per object class:
 *
 *   - a class must be seen `minHits` cycles before it counts as an appearance;
 *   - while present, it tracks first/last seen, max confidence and latest bbox;
 *   - when it disappears for `endAfterMs`, ONE closed duration event
 *     (started_at..ended_at) is posted;
 *   - continuously present objects are split at `maxDurationMs` so a stuck
 *     detection never grows an unbounded event.
 *
 * Only completed appearances are posted: a closed event is a single idempotent
 * write, there is no open row to orphan when a tab closes, and the backend can
 * dedup identical reports from several tabs. `flush()` closes whatever is in
 * flight on player unmount.
 */
import type { Detection } from './inference';
import { reportBrowserAIEvent, type BrowserAIEventPayload } from '$lib/api/ai-events';

export interface BrowserEventReporterOptions {
  cameraId: string;
  /** Consecutive inference cycles a class must appear before an event starts. */
  minHits?: number;
  /** Absence duration that closes an event. */
  endAfterMs?: number;
  /** Split continuously present objects into segments of this length. */
  maxDurationMs?: number;
  /** Detections below this confidence are ignored. */
  minConfidence?: number;
  /** Model file/URL, stored in event metadata for attribution. */
  model?: string;
  /** Inference backend (WebGPU / WASM SIMD), stored in metadata. */
  backend?: string;
  /** Per-tab id; defaults to a random UUID. */
  clientId?: string;
  /** Injectable clock (tests). */
  now?: () => number;
  /** Injectable transport (tests); defaults to the NVR API. */
  post?: (payload: BrowserAIEventPayload) => Promise<unknown>;
}

interface ActiveEvent {
  className: string;
  firstSeen: number;
  lastSeen: number;
  hits: number;
  confidence: number;
  bbox?: [number, number, number, number];
}

const DEFAULT_MIN_HITS = 2;
const DEFAULT_END_AFTER_MS = 4000;
const DEFAULT_MAX_DURATION_MS = 5 * 60 * 1000;
const DEFAULT_MIN_CONFIDENCE = 0.4;
// Ignore one-frame flashes: the UI would show a zero-length event otherwise.
const MIN_EVENT_MS = 200;

function clamp01(v: number): number {
  return Math.min(1, Math.max(0, v));
}

/** Normalize a pixel bbox against the decoded frame size (undefined if unknown). */
export function normalizeDetectionBBox(
  bbox: [number, number, number, number],
  frameWidth: number,
  frameHeight: number,
): [number, number, number, number] | undefined {
  if (!(frameWidth > 0) || !(frameHeight > 0)) return undefined;
  return [
    clamp01(bbox[0] / frameWidth),
    clamp01(bbox[1] / frameHeight),
    clamp01(bbox[2] / frameWidth),
    clamp01(bbox[3] / frameHeight),
  ];
}

function randomClientId(): string {
  try {
    return crypto.randomUUID();
  } catch {
    return 'tab-' + Math.random().toString(36).slice(2);
  }
}

export class BrowserEventReporter {
  private readonly cameraId: string;
  private readonly minHits: number;
  private readonly endAfterMs: number;
  private readonly maxDurationMs: number;
  private readonly minConfidence: number;
  private readonly model?: string;
  private readonly backend?: string;
  private readonly clientId: string;
  private readonly now: () => number;
  private readonly post: (payload: BrowserAIEventPayload) => Promise<unknown>;

  private readonly active = new Map<string, ActiveEvent>();
  private disposed = false;

  constructor(options: BrowserEventReporterOptions) {
    this.cameraId = options.cameraId;
    this.minHits = Math.max(1, options.minHits ?? DEFAULT_MIN_HITS);
    this.endAfterMs = Math.max(0, options.endAfterMs ?? DEFAULT_END_AFTER_MS);
    this.maxDurationMs = Math.max(1000, options.maxDurationMs ?? DEFAULT_MAX_DURATION_MS);
    this.minConfidence = options.minConfidence ?? DEFAULT_MIN_CONFIDENCE;
    this.model = options.model;
    this.backend = options.backend;
    this.clientId = options.clientId ?? randomClientId();
    this.now = options.now ?? (() => Date.now());
    this.post = options.post ?? reportBrowserAIEvent;
  }

  /**
   * Feed one inference result. Call with the zone-filtered detections and the
   * decoded frame size (used to normalize bboxes).
   */
  observe(detections: Detection[], frameWidth: number, frameHeight: number): void {
    if (this.disposed) return;
    const now = this.now();

    // One detection per class per cycle: keep the most confident box.
    const seen = new Map<string, Detection>();
    for (const d of detections) {
      if (!Number.isFinite(d.confidence) || d.confidence < this.minConfidence) continue;
      const prev = seen.get(d.label);
      if (!prev || d.confidence > prev.confidence) seen.set(d.label, d);
    }

    for (const [label, det] of seen) {
      const cur = this.active.get(label);
      const bbox = normalizeDetectionBBox(det.bbox, frameWidth, frameHeight);
      if (!cur) {
        this.active.set(label, {
          className: label,
          firstSeen: now,
          lastSeen: now,
          hits: 1,
          confidence: det.confidence,
          bbox,
        });
        continue;
      }
      cur.lastSeen = now;
      cur.hits += 1;
      cur.confidence = Math.max(cur.confidence, det.confidence);
      if (bbox) cur.bbox = bbox;
      if (now - cur.firstSeen >= this.maxDurationMs) {
        this.finish(cur);
        // Restart immediately: the object is still present, it just starts a
        // new segment (which needs minHits again before it can be posted).
        this.active.set(label, {
          className: label,
          firstSeen: now,
          lastSeen: now,
          hits: 1,
          confidence: det.confidence,
          bbox,
        });
      }
    }

    for (const [label, cur] of this.active) {
      if (seen.has(label)) continue;
      if (now - cur.lastSeen >= this.endAfterMs) {
        this.active.delete(label);
        this.finish(cur);
      }
    }
  }

  /** Post every in-flight appearance as a closed event (player unmount). */
  flush(): void {
    for (const [label, cur] of this.active) {
      this.active.delete(label);
      this.finish(cur);
    }
  }

  /** Flush and stop accepting observations. */
  dispose(): void {
    this.flush();
    this.disposed = true;
  }

  /** Number of appearances currently being tracked (tests/diagnostics). */
  get pending(): number {
    return this.active.size;
  }

  private finish(cur: ActiveEvent): void {
    if (cur.hits < this.minHits) return;
    if (cur.lastSeen - cur.firstSeen < MIN_EVENT_MS) return;
    const payload: BrowserAIEventPayload = {
      camera_id: this.cameraId,
      event_type: 'object_detected',
      class_name: cur.className,
      confidence: Math.round(cur.confidence * 1000) / 1000,
      started_at: new Date(cur.firstSeen).toISOString(),
      ended_at: new Date(cur.lastSeen).toISOString(),
      client_id: this.clientId,
    };
    if (cur.bbox) payload.bbox = cur.bbox;
    if (this.model) payload.model = this.model;
    if (this.backend) payload.backend = this.backend;
    // Fire-and-forget: event reporting must never disturb video playback.
    void this.post(payload).catch(() => {});
  }
}
