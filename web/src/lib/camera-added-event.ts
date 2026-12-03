/**
 * What the cameras page does about a `camera.added` event.
 *
 * The backend publishes the topic for three different things, told apart by
 * the payload's `source`:
 *   - 'manual'          a user's own add. The adding UI already reports the
 *                       result, so the page only refreshes its list — toasting
 *                       "auto-added" on top read as a second camera.
 *   - 'auto'            an engine enrolled the camera on its own (ONVIF
 *                       auto-discover, GB28181 auto-enroll).
 *   - 'auto-rediscover' an existing camera moved to a new IP and was updated
 *                       in place — nothing was added.
 * A missing or unknown source keeps the original notice.
 */

export interface CameraAddedEvent {
  name?: string;
  activation_state?: string;
  source?: string;
}

export type CameraAddedToast = 'cameras.autoDiscovered' | 'cameras.autoDiscoveredPending' | 'cameras.autoRediscovered';

export type CameraAddedNotice = { tone: 'none' } | { tone: 'success' | 'warning' | 'info'; key: CameraAddedToast };

export function cameraAddedNotice(ev: CameraAddedEvent): CameraAddedNotice {
  switch (ev.source) {
    case 'manual':
      return { tone: 'none' };
    case 'auto-rediscover':
      return { tone: 'info', key: 'cameras.autoRediscovered' };
    default:
      return ev.activation_state === 'pending_activation'
        ? { tone: 'warning', key: 'cameras.autoDiscoveredPending' }
        : { tone: 'success', key: 'cameras.autoDiscovered' };
  }
}
