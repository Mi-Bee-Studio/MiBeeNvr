/**
 * Audit log API (#1324) — read surface over the append-only audit trail
 * (#1223). Admin-only server-side.
 */
import { apiRequest, API_BASE, appendAuthToken, getAuthHeader } from './client';

export interface AuditEntry {
  id?: number;
  source?: 'http' | 'audio';
  ts: string;
  actor: string;
  role: string;
  action: string;
  target: string;
  result: string;
  ip: string;
  detail?: string;
}

export interface AuditQuery {
  source?: 'all' | 'http' | 'audio';
  actor?: string;
  action?: string;
  result?: string;
  from?: string;
  to?: string;
  limit?: number;
}

function auditQueryString(q: AuditQuery): string {
  const params = new URLSearchParams();
  if (q.source && q.source !== 'all') params.set('source', q.source);
  if (q.actor) params.set('actor', q.actor);
  if (q.action) params.set('action', q.action);
  if (q.result) params.set('result', q.result);
  if (q.from) params.set('from', q.from);
  if (q.to) params.set('to', q.to);
  if (q.limit) params.set('limit', String(q.limit));
  const s = params.toString();
  return s ? `?${s}` : '';
}

export async function listAudit(q: AuditQuery = {}): Promise<{ entries: AuditEntry[]; count: number }> {
  return apiRequest<{ entries: AuditEntry[]; count: number }>(`/audit${auditQueryString(q)}`);
}

// CSV export href for the SAME filtered view. An <a download> cannot carry
// headers, so the session token rides as ?token= (the backend accepts it on
// the same paths); when no token exists (local bypass) the URL stays clean.
export function auditCsvUrl(q: AuditQuery = {}): string {
  let url = `${API_BASE}/audit/export.csv${auditQueryString(q)}`;
  if (!getAuthHeader()) {
    url = appendAuthToken(url);
  }
  return url;
}
