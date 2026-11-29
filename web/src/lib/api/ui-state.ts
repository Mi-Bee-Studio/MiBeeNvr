/**
 * Shared UI-state API (#1207) — the NVR-persisted surveillance-wall layout.
 */
import { apiRequest } from './client';
import type { SurveillanceLayout } from '../surveillance-layout';

export interface SurveillanceLayoutResponse {
  layout: SurveillanceLayout | null;
  updated_at: string;
}

/** Read the global wall layout. `layout` is null until one is saved. */
export function getSurveillanceLayout(): Promise<SurveillanceLayoutResponse> {
  return apiRequest('/ui/layout');
}

/** Last-write-wins save of the global wall layout. */
export function saveSurveillanceLayout(layout: SurveillanceLayout): Promise<SurveillanceLayoutResponse> {
  return apiRequest('/ui/layout', {
    method: 'PUT',
    body: JSON.stringify(layout),
  });
}
