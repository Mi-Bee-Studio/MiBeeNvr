/**
 * Multi-user account management API (#1323) — the settings-side surface of the
 * RBAC account store (#1257). Admin-only server-side; the SPA hides the panel
 * for non-admin roles (getMe) and the backend re-checks every call.
 */
import { apiRequest } from './client';

export type UserRole = 'admin' | 'operator' | 'viewer';

export interface ManagedUser {
  username: string;
  role: UserRole;
  cameras?: string[];
  groups?: string[];
}

export interface MeResponse {
  username: string;
  role: UserRole | string;
  cameras?: string[];
  groups?: string[];
}

export async function getMe(): Promise<MeResponse> {
  return apiRequest<MeResponse>('/auth/me');
}

export async function listUsers(): Promise<ManagedUser[]> {
  const res = await apiRequest<{ users: ManagedUser[] }>('/auth/users');
  return res.users ?? [];
}

export async function createUser(
  username: string,
  password: string,
  role: UserRole,
  scope?: { cameras?: string[]; groups?: string[] },
): Promise<void> {
  await apiRequest('/auth/users', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password, role, ...scope }),
  });
}

export async function updateUser(
  username: string,
  change: { role?: UserRole; password?: string; cameras?: string[]; groups?: string[] },
): Promise<void> {
  await apiRequest(`/auth/users/${encodeURIComponent(username)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(change),
  });
}

export async function deleteUser(username: string): Promise<void> {
  await apiRequest(`/auth/users/${encodeURIComponent(username)}`, { method: 'DELETE' });
}
