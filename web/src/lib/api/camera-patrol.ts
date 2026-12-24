/**
 * Camera API — preset patrol (#1443): config, runtime control and status.
 */

import { apiRequest } from './client';
import type { PatrolConfig, PatrolStatus, PatrolInfo } from './camera-types';

export type { PatrolConfig, PatrolStatus, PatrolInfo };

export function getPatrol(cameraId: string, signal?: AbortSignal): Promise<PatrolInfo> {
  return apiRequest<PatrolInfo>(`/cameras/${cameraId}/patrol`, { signal });
}

export function savePatrol(cameraId: string, config: PatrolConfig): Promise<{ status: string; config: PatrolConfig }> {
  return apiRequest<{ status: string; config: PatrolConfig }>(`/cameras/${cameraId}/patrol`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(config),
  });
}

export type PatrolAction = 'start' | 'stop' | 'pause' | 'resume';

export function patrolAction(cameraId: string, action: PatrolAction): Promise<{ status: string; patrol?: PatrolStatus }> {
  return apiRequest<{ status: string; patrol?: PatrolStatus }>(`/cameras/${cameraId}/patrol/${action}`, {
    method: 'POST',
  });
}
