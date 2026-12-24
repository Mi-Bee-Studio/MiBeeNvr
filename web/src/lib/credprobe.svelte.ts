import { getCredProbeStatus, type WeakCredential } from '$lib/api';

// Shared store of confirmed factory-default camera credentials (#63 item 4).
export const weakCredentials = $state<{ list: WeakCredential[] }>({ list: [] });

export async function loadWeakCredentials(): Promise<void> {
  try {
    weakCredentials.list = (await getCredProbeStatus()).findings ?? [];
  } catch {
    weakCredentials.list = []; // 403 for viewer or disabled backend
  }
}

export function isWeakCamera(cameraID: string): boolean {
  return weakCredentials.list.some((f) => f.camera_id === cameraID);
}