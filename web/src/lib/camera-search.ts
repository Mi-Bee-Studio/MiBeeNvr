import type { Camera } from './api';

/**
 * Free-text filter for the device management page. Terms are AND-ed, the
 * search is case-insensitive, and every user-visible identity field is
 * indexed (name, group, address, protocol, codec, location, vendor/model,
 * serial, ONVIF endpoint, description, channel).
 */
export function matchesCameraSearch(camera: Camera, query: string): boolean {
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (terms.length === 0) return true;
  const haystack = [
    camera.name,
    camera.group,
    camera.url,
    camera.protocol,
    camera.encoding,
    camera.location,
    camera.brand,
    camera.model,
    camera.serial_number,
    camera.onvif_endpoint,
    camera.description,
    camera.channel,
  ]
    .filter((value): value is string => typeof value === 'string' && value.length > 0)
    .join('\n')
    .toLowerCase();
  return terms.every((term) => haystack.includes(term));
}
