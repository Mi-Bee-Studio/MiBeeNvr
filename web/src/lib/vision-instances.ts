import type { VisionInstanceConfig } from './api/settings';

function isHttpUrl(value: string): boolean {
  return /^https?:\/\/[^\s]+$/.test(value);
}

/**
 * Indexes of consumer-instance rows that cannot be saved meaningfully:
 * empty name/url, a non-http url, or a duplicate of an earlier row (name or
 * url). The first occurrence of a duplicate is kept. Disabled rows are valid.
 */
export function invalidVisionInstanceIndexes(list: VisionInstanceConfig[]): number[] {
  const seenNames = new Set<string>();
  const seenUrls = new Set<string>();
  const invalid: number[] = [];
  list.forEach((instance, index) => {
    const name = (instance.name || '').trim();
    const url = (instance.url || '').trim();
    if (!name || !isHttpUrl(url) || seenNames.has(name) || seenUrls.has(url)) {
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
