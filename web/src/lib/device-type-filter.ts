// Device-type filter for the Cameras page (#1207 follow-up, user request
// 2026-11-30). Groups remain the organization axis; this only cuts the list by
// hardware kind so a deployment with pickups or dual-spectrum cameras can jump
// straight to the relevant devices.
//
// Kept as a pure module (no Svelte state) so the classification rules are
// unit-testable: audio-only devices are NOT cameras, thermal channels ARE
// cameras (they also get their own bucket), everything else is a camera.

import type { Camera } from './api';

export type DeviceTypeFilter = 'all' | 'camera' | 'thermal' | 'audio';

export interface DeviceTypeCounts {
  all: number;
  camera: number;
  thermal: number;
  audio: number;
}

/** Audio pickups are video-less devices (encoding "audio"). */
export function isAudioDevice(camera: Camera): boolean {
  return camera.encoding === 'audio';
}

/** Thermal imaging channel of a dual-spectrum device. */
export function isThermalCamera(camera: Camera): boolean {
  return !isAudioDevice(camera) && camera.imaging_type === 'thermal';
}

export function matchesDeviceTypeFilter(camera: Camera, filter: DeviceTypeFilter): boolean {
  switch (filter) {
    case 'audio':
      return isAudioDevice(camera);
    case 'thermal':
      return isThermalCamera(camera);
    case 'camera':
      return !isAudioDevice(camera);
    default:
      return true;
  }
}

export function countDeviceTypes(cameras: Camera[]): DeviceTypeCounts {
  let audio = 0;
  let thermal = 0;
  for (const camera of cameras) {
    if (isAudioDevice(camera)) audio += 1;
    else if (isThermalCamera(camera)) thermal += 1;
  }
  return { all: cameras.length, camera: cameras.length - audio, thermal, audio };
}
