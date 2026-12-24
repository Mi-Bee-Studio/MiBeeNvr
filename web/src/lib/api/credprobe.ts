/** Credential-probe weak-password findings (#63 item 4). */
import { apiRequest } from './client';

export interface WeakCredential {
  camera_id: string;
  camera_name: string;
  matched_username: string;
}

export function getCredProbeStatus(): Promise<{ findings: WeakCredential[] }> {
  return apiRequest<{ findings: WeakCredential[] }>('/credprobe/status');
}