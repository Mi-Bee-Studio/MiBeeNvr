export interface AttentionInput {
  offline: number;
  warning: number;
  diskPercent: number | null;
}

export interface AttentionItem {
  kind: 'offline' | 'warning' | 'disk';
  severity: 'danger' | 'warning';
  count: number;
}

/** Compact "needs attention" summary for the dashboard header. */
export function attentionItems({ offline, warning, diskPercent }: AttentionInput): AttentionItem[] {
  const items: AttentionItem[] = [];
  if (offline > 0) items.push({ kind: 'offline', severity: 'danger', count: offline });
  if (warning > 0) items.push({ kind: 'warning', severity: 'warning', count: warning });
  if (diskPercent !== null && diskPercent >= 85) {
    items.push({ kind: 'disk', severity: diskPercent >= 95 ? 'danger' : 'warning', count: Math.round(diskPercent) });
  }
  return items;
}

/** A camera needs attention when it is not healthy or its score is poor. */
export function isProblemCamera(camera: { status: string; score: number }): boolean {
  const status = (camera.status || '').toLowerCase();
  if (!['recording', 'active', 'healthy'].includes(status)) return true;
  return camera.score >= 0 && camera.score < 80;
}
