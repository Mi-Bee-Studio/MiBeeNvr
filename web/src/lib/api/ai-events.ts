/**
 * AI Events API — MiBeeVision collaboration
 *
 * AI events are detection results written by MiBeeVision (external Rust AI
 * backend) via POST /api/ai/events. This client provides read-only access
 * for the NVR web UI to display AI detection history.
 */
import { apiRequest } from './client';
import { parseServerDate } from '$lib/format';

export interface AIEvent {
  id: number;
  camera_id: string;
  recording_id?: string;
  event_type: string;
  severity: 'info' | 'warning' | 'critical';
  zone_name?: string;
  class_name?: string;
  confidence: number;
  frame_idx?: number;
  frame_timestamp?: string;
  bbox?: string; // JSON array [x1,y1,x2,y2]
  snapshot_path?: string;
  metadata?: string;
  /** Writer instance (API key name) — multi-instance attribution; empty = legacy/anonymous. */
  source?: string;
  created_at: string;
  /**
   * End of a duration event (v47). created_at is the start; absent = point
   * event, or a duration event still in progress.
   */
  ended_at?: string;
}

/**
 * Duration of an AI event in seconds, or null for point events (no ended_at,
 * unparsable bounds, or an end that is not after the start).
 */
export function aiEventDurationSec(e: { created_at: string; ended_at?: string }): number | null {
  if (!e.ended_at) return null;
  const start = parseServerDate(e.created_at).getTime();
  const end = parseServerDate(e.ended_at).getTime();
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return null;
  return (end - start) / 1000;
}

/**
 * Reserved `source` value for events written by the in-browser ONNX detector
 * (the monitoring wall's WasmPlayer) instead of a MiBeeVision instance. The
 * backend forces it on `POST /api/ai/events/browser`, so the UI can tell the
 * two origins apart without a schema change.
 *
 * Keep in sync with `storage.AIEventSourceBrowser` (internal/storage/db_ai.go).
 */
export const BROWSER_AI_SOURCE = 'browser';

/** Payload accepted by POST /api/ai/events/browser (session auth only). */
export interface BrowserAIEventPayload {
  camera_id: string;
  /** Always object_detected today; the backend rejects Vision-only types. */
  event_type?: 'object_detected';
  class_name: string;
  confidence: number;
  /** Normalized [x1, y1, x2, y2] against the decoded frame size. */
  bbox?: [number, number, number, number];
  zone_name?: string;
  started_at: string;
  ended_at: string;
  /** Random per-tab id so the backend can attribute/dedup reports. */
  client_id?: string;
  model?: string;
  backend?: string;
}

export interface BrowserAIEventResponse {
  id: number;
  status: 'stored' | 'deduped';
}

/**
 * Report one aggregated browser-side detection to the NVR.
 *
 * The backend authenticates the browser session (never an API key) and forces
 * source="browser", so these events can never masquerade as Vision events.
 */
export async function reportBrowserAIEvent(payload: BrowserAIEventPayload): Promise<BrowserAIEventResponse> {
  return apiRequest<BrowserAIEventResponse>('/ai/events/browser', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export interface AIEventListResponse {
  events: AIEvent[];
  total: number;
  limit: number;
  offset: number;
}

export interface AIEventStats {
  event_type: string;
  count: number;
}

export interface AIEventStatsResponse {
  camera_id: string;
  period: string;
  stats: AIEventStats[];
}

export interface AIEventFilter {
  camera_id?: string;
  event_type?: string;
  source?: string;
  start?: string;
  end?: string;
  asc?: boolean;
  limit?: number;
  offset?: number;
}

export async function listAIEvents(filter: AIEventFilter = {}): Promise<AIEventListResponse> {
  const params = new URLSearchParams();
  if (filter.camera_id) params.set('camera_id', filter.camera_id);
  if (filter.event_type) params.set('event_type', filter.event_type);
  if (filter.source) params.set('source', filter.source);
  if (filter.start) params.set('start', filter.start);
  if (filter.end) params.set('end', filter.end);
  if (filter.asc) params.set('asc', 'true');
  if (filter.limit) params.set('limit', String(filter.limit));
  if (filter.offset) params.set('offset', String(filter.offset));
  const qs = params.toString();
  return apiRequest(`/ai/events${qs ? '?' + qs : ''}`);
}

export async function getAIEvent(id: number): Promise<AIEvent> {
  return apiRequest(`/ai/events/${id}`);
}

export async function getAIEventStats(cameraId: string, period: string = '24h'): Promise<AIEventStatsResponse> {
  return apiRequest(`/ai/stats?camera_id=${encodeURIComponent(cameraId)}&period=${period}`);
}
