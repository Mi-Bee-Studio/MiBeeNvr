import { render, fireEvent, cleanup, waitFor } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import DiscoveryPanel from '$lib/components/DiscoveryPanel.svelte';
import { ApiRequestError } from '$lib/api/client';
import type { Camera, DiscoveredDevice, XiaomiDevice } from '$lib/api';

// --- Mock i18n: keys stand in for their phrases ---
vi.mock('$lib/i18n', () => ({
  // Error codes resolve to a phrase, as the real catalogs do — friendlyError
  // reads a phrase equal to its key as "no translation".
  t: (key: string) => (key.startsWith('errors.') ? `phrase for ${key}` : key),
}));

// --- Mock lucide-svelte icons ---
vi.mock('lucide-svelte', () => {
  const icons = ['RefreshCw', 'WifiOff', 'Clock', 'AlertTriangle', 'Search'];
  const mock: Record<string, () => HTMLElement> = {};
  for (const name of icons) {
    mock[name] = () => document.createElement('span');
  }
  return mock;
});

const mockShowToast = vi.hoisted(() => vi.fn());
vi.mock('$lib/toast.svelte', () => ({
  showToast: mockShowToast,
}));

const mockDiscover = vi.hoisted(() => vi.fn());
const mockCreateCamera = vi.hoisted(() => vi.fn());
const mockXiaomiDevices = vi.hoisted(() => vi.fn());
const mockCheckVendor = vi.hoisted(() => vi.fn());
vi.mock('$lib/api', async () => {
  const actual = await vi.importActual('$lib/api');
  return {
    ...actual,
    discoverONVIFDevices: mockDiscover,
    createCamera: mockCreateCamera,
    xiaomiDevices: mockXiaomiDevices,
    checkVendor: mockCheckVendor,
  };
});

// A promise the test settles by hand: the parent's camera-list refresh.
function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const onvifDevice = (uuid: string, endpoint: string): DiscoveredDevice => ({
  uuid,
  name: `Camera ${uuid}`,
  endpoint,
  xaddrs: [endpoint],
  scopes: [],
  hardware: '',
});

const enrolled = (camera: Partial<Camera>): Camera => camera as Camera;

const xiaomiDevice: XiaomiDevice = {
  did: '655448418',
  name: 'Doorbell',
  model: 'mijia.camera',
  localip: '192.0.2.30',
  isOnline: true,
};

const ADD = { name: 'onvif.addCamera' };

describe('DiscoveryPanel', () => {
  beforeEach(() => {
    mockDiscover.mockReset();
    mockCreateCamera.mockReset();
    mockXiaomiDevices.mockReset();
    mockCheckVendor.mockReset();
    mockShowToast.mockReset();
  });
  afterEach(() => cleanup());

  it('leaves out devices the backend already enrolled, however their XAddr spells the port', async () => {
    mockDiscover.mockResolvedValue({
      devices: [
        // Enrolled by auto-discover, which stores the endpoint without :80.
        onvifDevice('a', 'http://192.0.2.9:80/onvif/device_service'),
        onvifDevice('b', 'http://192.0.2.10:8080/onvif/device_service'),
      ],
    });
    const screen = render(DiscoveryPanel, {
      props: {
        protocol: 'onvif',
        cameras: [enrolled({ id: 'cam-a', protocol: 'onvif', url: 'http://192.0.2.9/onvif/device_service' })],
      },
    });
    await screen.component.startDiscovery();

    await waitFor(() => expect(screen.getByText('Camera b')).toBeTruthy());
    expect(screen.queryByText('Camera a')).toBeNull();
  });

  it('marks a device one of the cameras already streams from, without hiding it', async () => {
    mockDiscover.mockResolvedValue({
      devices: [
        onvifDevice('a', 'http://192.0.2.9:80/onvif/device_service'),
        onvifDevice('b', 'http://192.0.2.10/onvif/device_service'),
      ],
    });
    const screen = render(DiscoveryPanel, {
      props: {
        protocol: 'onvif',
        // Added by hand as an RTSP pull: credentials and the default port are
        // part of its URL, the host is what it shares with the device.
        cameras: [
          enrolled({
            id: 'cam-front',
            name: 'Front',
            protocol: 'rtsp',
            url: 'rtsp://admin:secret@192.0.2.9:554/stream',
          }),
        ],
      },
    });
    await screen.component.startDiscovery();

    await waitFor(() => expect(screen.getByText('onvif.alreadyAddedAsStream')).toBeTruthy());
    expect(screen.getAllByText('onvif.alreadyAddedAsStream')).toHaveLength(1);
    // Still offered: an NVR may carry channels that are legitimately added over ONVIF.
    expect(screen.getAllByRole('button', ADD)).toHaveLength(2);
  });

  it('keeps the remaining add buttons locked until the camera list has refreshed', async () => {
    const refresh = deferred();
    mockDiscover.mockResolvedValue({
      devices: [
        onvifDevice('a', 'http://192.0.2.9/onvif/device_service'),
        onvifDevice('b', 'http://192.0.2.10/onvif/device_service'),
        onvifDevice('c', 'http://192.0.2.11/onvif/device_service'),
      ],
    });
    mockCreateCamera.mockResolvedValue({ id: 'cam-a' });
    const screen = render(DiscoveryPanel, {
      props: { protocol: 'onvif', cameras: [], oncameraadded: () => refresh.promise },
    });
    await screen.component.startDiscovery();
    await waitFor(() => expect(screen.getAllByRole('button', ADD)).toHaveLength(3));

    await fireEvent.click(screen.getAllByRole('button', ADD)[0]);

    // The add went through and left the list; the refresh is still pending.
    await waitFor(() => expect(screen.getAllByRole('button', ADD)).toHaveLength(2));
    expect(mockCreateCamera).toHaveBeenCalledTimes(1);
    expect(mockShowToast).toHaveBeenCalledWith('cameras.cameraAdded', 'success');
    for (const button of screen.getAllByRole('button', { name: /onvif\.add(A|All)/ })) {
      expect((button as HTMLButtonElement).disabled, button.textContent ?? '').toBe(true);
    }

    refresh.resolve();
    await waitFor(() => {
      for (const button of screen.getAllByRole('button', { name: /onvif\.add(A|All)/ })) {
        expect((button as HTMLButtonElement).disabled, button.textContent ?? '').toBe(false);
      }
    });
  });

  it('keeps a Xiaomi device locked until the camera list shows it as added', async () => {
    const refresh = deferred();
    mockXiaomiDevices.mockResolvedValue({ devices: [xiaomiDevice] });
    mockCheckVendor.mockResolvedValue({ compatible: true });
    mockCreateCamera.mockResolvedValue({ id: 'cam-x' });
    const screen = render(DiscoveryPanel, {
      props: { protocol: 'xiaomi', cameras: [], oncameraadded: () => refresh.promise },
    });
    await screen.component.startDiscovery();
    await waitFor(() => expect(screen.getByRole('button', ADD)).toBeTruthy());

    await fireEvent.click(screen.getByRole('button', ADD));

    // Created, but the list has not refreshed: still offered, and locked —
    // a second click here used to add the same device twice.
    await waitFor(() => expect(mockCreateCamera).toHaveBeenCalledTimes(1));
    expect((screen.getByRole('button', ADD) as HTMLButtonElement).disabled).toBe(true);

    refresh.resolve();
    await screen.rerender({
      cameras: [enrolled({ id: 'cam-x', protocol: 'xiaomi', url: 'xiaomi://655448418' })],
    });
    await waitFor(() => expect(screen.getByRole('button', { name: 'xiaomi.added' })).toBeTruthy());
    expect(screen.queryByRole('button', ADD)).toBeNull();
  });

  it('reports a refused duplicate as such instead of a failed add', async () => {
    mockXiaomiDevices.mockResolvedValue({ devices: [xiaomiDevice] });
    mockCheckVendor.mockResolvedValue({ compatible: true });
    mockCreateCamera.mockRejectedValue(new ApiRequestError('camera already exists: cam-x', 'CAMERA_ALREADY_EXISTS'));
    const screen = render(DiscoveryPanel, { props: { protocol: 'xiaomi', cameras: [] } });
    await screen.component.startDiscovery();
    await waitFor(() => expect(screen.getByRole('button', ADD)).toBeTruthy());

    await fireEvent.click(screen.getByRole('button', ADD));

    await waitFor(() => expect(mockShowToast).toHaveBeenCalledWith('phrase for errors.CAMERA_ALREADY_EXISTS', 'error'));
    expect(mockShowToast).not.toHaveBeenCalledWith('cameras.failedAdd', 'error');
    // The refusal unlocks the button for the next attempt.
    await waitFor(() => expect((screen.getByRole('button', ADD) as HTMLButtonElement).disabled).toBe(false));
  });
});
