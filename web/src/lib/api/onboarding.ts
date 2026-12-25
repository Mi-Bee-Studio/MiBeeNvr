/**
 * Zero-touch camera onboarding API (#1120, #63 item 3).
 * Backend answers 409 when camera_onboarding.enabled is false.
 */
import { apiRequest } from './client';

export interface OnboardingStatus {
  enabled: boolean;
  subnet?: string;
  alias_ip?: string;
  alias_active: boolean;
  last_scan?: string;
  last_scan_found: number;
}

export interface OnboardingCandidate {
  ip: string;
  state: string;
  serial?: string;
  manufacturer?: string;
  model?: string;
  device_name?: string;
}

export interface OnboardingAdoptResult {
  serial?: string;
  new_ip: string;
  camera_id: string;
  reboot_needed: boolean;
  time_harden?: { detail?: string };
}

export interface OnboardingJob {
  id: string;
  kind: 'scan' | 'adopt';
  state: string;
  started_at: string;
  error?: string;
  candidates?: OnboardingCandidate[];
  adopt?: OnboardingAdoptResult;
}

export interface OnboardingAdoptRequest {
  ip: string;
  username?: string;
  password?: string;
  mode?: string;
  static_ip?: string;
  prefix_len?: number;
  time_harden?: boolean;
}

export function getOnboardingStatus(): Promise<OnboardingStatus> {
  return apiRequest<OnboardingStatus>('/onboarding/status');
}

export function startOnboardingScan(): Promise<{ job_id: string }> {
  return apiRequest<{ job_id: string }>('/onboarding/scan', { method: 'POST' });
}

export function startOnboardingAdopt(req: OnboardingAdoptRequest): Promise<{ job_id: string }> {
  return apiRequest<{ job_id: string }>('/onboarding/adopt', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
  });
}

export function getOnboardingJob(id: string): Promise<OnboardingJob> {
  return apiRequest<OnboardingJob>(`/onboarding/jobs/${encodeURIComponent(id)}`);
}