const TIER_KEYS: Record<string, string> = {
  tiny: 'resources.tier.tiny',
  small: 'resources.tier.small',
  normal: 'resources.tier.normal',
  large: 'resources.tier.large',
};

const SOURCE_KEYS: Record<string, string> = {
  env: 'resources.source.env',
  config: 'resources.source.config',
  auto: 'resources.source.auto',
};

const CAMERA_STATUS: Record<string, { key: string; tone: 'success' | 'warning' | 'error' | 'neutral' }> = {
  recording: { key: 'cameras.statusRecording', tone: 'success' },
  active: { key: 'health.statusHealthy', tone: 'success' },
  healthy: { key: 'health.statusHealthy', tone: 'success' },
  reconnecting: { key: 'cameras.statusReconnecting', tone: 'warning' },
  pending_activation: { key: 'cameras.pendingActivation', tone: 'warning' },
  stopped: { key: 'cameras.statusStopped', tone: 'neutral' },
  archived: { key: 'cameras.status.archived', tone: 'neutral' },
  unknown: { key: 'health.statusUnknown', tone: 'neutral' },
  error: { key: 'cameras.statusError', tone: 'error' },
};

function norm(raw: string): string {
  return (raw || '').trim().toLowerCase();
}

/** i18n key for a resource tier, or null when the backend adds a new one. */
export function resourceTierKey(tier: string): string | null {
  return TIER_KEYS[norm(tier)] ?? null;
}

/** i18n key for where the tier came from (env / config / auto). */
export function resourceSourceKey(source: string): string | null {
  return SOURCE_KEYS[norm(source)] ?? null;
}

/** i18n key for a camera status, or null when it is not a known vocabulary. */
export function cameraStatusKey(status: string): string | null {
  return CAMERA_STATUS[norm(status)]?.key ?? null;
}

/** Badge tone for a camera status (colour is never the only signal). */
export function cameraStatusTone(status: string): 'success' | 'warning' | 'error' | 'neutral' {
  return CAMERA_STATUS[norm(status)]?.tone ?? 'neutral';
}
