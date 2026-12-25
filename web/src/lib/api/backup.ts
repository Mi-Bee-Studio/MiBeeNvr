/**
 * Consistency backup/restore API (#1325) — download a transaction-consistent
 * bundle and stage a restore (applied at next start; nothing live is replaced).
 */
import {
  API_BASE,
  ApiRequestError,
  appendAuthToken,
  getAuthHeader,
  apiRequest,
  apiRequestBlob,
  readJson,
} from './client';

export interface BackupScheduleStatus {
  enabled: boolean;
  interval: string;
  directory: string;
  retention: number;
  include_secrets: boolean;
  s3_prefix: string;
  last_run_at?: string;
  last_path?: string;
  last_size?: number;
  last_error?: string;
  next_run_at?: string;
}

// Read the configured automatic backup schedule and last run status (#63).
export function getBackupSchedule(): Promise<BackupScheduleStatus> {
  return apiRequest<BackupScheduleStatus>('/backup/schedule');
}

export interface BackupRestoreResult {
  restart_required: boolean;
  /** True when the restore asked for an immediate apply and the NVR is restarting itself. */
  restart_scheduled?: boolean;
  config_skipped: boolean;
  manifest?: {
    created_at?: string;
    db_schema_version?: string;
    app_version?: string;
  };
}

// Download the backup bundle. By default credentials (raw YAML secrets) are
// redacted; include_secrets keeps them — only for restores onto the SAME
// installation.
export function downloadBackup(includeSecrets: boolean): Promise<Blob> {
  return apiRequestBlob(`/backup${includeSecrets ? '?include_secrets=1' : ''}`);
}

// Stage an uploaded bundle for the next start. multipart field: "backup".
// restart=true asks the NVR to apply it immediately by restarting itself
// (unsupported platforms answer restart_scheduled=false).
export function restoreBackup(file: File, restart = false): Promise<BackupRestoreResult> {
  const form = new FormData();
  form.append('backup', file);
  return apiRequestForm<BackupRestoreResult>(`/backup/restore${restart ? '?restart=1' : ''}`, form);
}

// apiRequest always sets a JSON Content-Type, which would break the multipart
// boundary; this variant sends FormData header-free so the browser generates
// it. Auth mirrors apiRequest: Bearer header on direct access, ?token= when
// the header cannot ride along (gateway fronting / local-bypass tokenless).
async function apiRequestForm<T>(endpoint: string, form: FormData): Promise<T> {
  let url = `${API_BASE}${endpoint}`;
  const headers: Record<string, string> = {};
  const authHeader = getAuthHeader();
  if (authHeader) {
    headers['Authorization'] = authHeader;
  } else {
    url = appendAuthToken(url);
  }

  const doFetch = (): Promise<Response> =>
    fetch(url, { method: 'POST', headers, body: form, signal: AbortSignal.timeout(120000) });
  let response: Response;
  try {
    response = await doFetch();
  } catch (e) {
    if (e instanceof DOMException && (e.name === 'TimeoutError' || e.name === 'AbortError')) {
      throw new ApiRequestError('Request timed out', 'TIMEOUT');
    }
    throw e;
  }
  if (!response.ok) {
    const errorData = (await response.json().catch(() => ({ error: `HTTP ${response.status}` }))) as {
      error?: string;
    };
    throw new ApiRequestError(errorData.error || `HTTP ${response.status}`);
  }
  return readJson<T>(response, doFetch);
}
