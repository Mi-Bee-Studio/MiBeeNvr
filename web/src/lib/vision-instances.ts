import type { VisionInstanceConfig } from './api/settings';

/** Absolute hard cap, enforced by the server on the whole instance table. */
export const MAX_VISION_INSTANCES = 16;

/**
 * UI cap: one configured consumer per online camera (an instance without a
 * camera has nothing to process), at least 1, never above the absolute cap.
 * When cameras are cleaned up, existing instances may exceed this - the UI
 * then blocks ADDING new ones instead of deleting anything.
 */
export function maxVisionInstances(onlineCameras: number): number {
  return Math.max(1, Math.min(MAX_VISION_INSTANCES, Math.floor(onlineCameras)));
}

export interface InstanceCleanupOptions {
  /** Names of non-revoked API keys. When provided, an instance pointing at any other key is invalid. */
  activeKeyNames?: Set<string>;
  /** Key names that have never authenticated successfully (no last_used). */
  neverUsedKeyNames?: Set<string>;
}

function isHttpUrl(value: string): boolean {
  return /^https?:\/\/[^\s]+$/.test(value);
}

/**
 * Indexes of consumer-instance rows that cannot be saved meaningfully:
 * empty name/url, a non-http url, or a duplicate of an earlier row (name or
 * url). The first occurrence of a duplicate is kept. Disabled rows are valid.
 */
export function invalidVisionInstanceIndexes(
  list: VisionInstanceConfig[],
  options: InstanceCleanupOptions = {},
): number[] {
  const seenNames = new Set<string>();
  const seenUrls = new Set<string>();
  const invalid: number[] = [];
  list.forEach((instance, index) => {
    const name = (instance.name || '').trim();
    const url = (instance.url || '').trim();
    const keyName = (instance.apiKeyName || '').trim();
    const unknownKey = keyName !== '' && options.activeKeyNames !== undefined && !options.activeKeyNames.has(keyName);
    // A key that never authenticated is dead configuration; the cleanup is
    // staged in the form and only applied on Save, so it stays reviewable.
    const neverUsedKey = keyName !== '' && options.neverUsedKeyNames?.has(keyName) === true;
    if (!name || !isHttpUrl(url) || seenNames.has(name) || seenUrls.has(url) || unknownKey || neverUsedKey) {
      invalid.push(index);
      return;
    }
    seenNames.add(name);
    seenUrls.add(url);
  });
  return invalid;
}

/** Drops every row flagged by invalidVisionInstanceIndexes (order preserved). */
export function cleanVisionInstances(list: VisionInstanceConfig[]): VisionInstanceConfig[] {
  const invalid = new Set(invalidVisionInstanceIndexes(list));
  return list.filter((_, index) => !invalid.has(index));
}

/** Shape needed to judge whether an API key is disposable. */
export interface VisionKeyLike {
  name: string;
  revoked?: boolean;
  last_used?: string;
}

/**
 * Names of API keys the server-side cleanup will purge: revoked keys and
 * active keys that were never used and are not referenced by a consumer
 * instance. Mirrors handleCleanupAPIKeys so the UI count matches the server.
 */
export function prunableVisionKeyNames(
  keys: VisionKeyLike[],
  referencedKeyNames: Iterable<string> = [],
): string[] {
  const referenced = new Set(referencedKeyNames);
  const out: string[] = [];
  for (const key of keys) {
    const name = (key.name || '').trim();
    if (!name) continue;
    if (key.revoked || (!key.last_used && !referenced.has(name))) out.push(name);
  }
  return out;
}
