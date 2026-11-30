import { render, fireEvent, cleanup } from '@testing-library/svelte';
import { describe, it, expect, vi, afterEach } from 'vitest';
import CameraListRow from '$lib/components/CameraListRow.svelte';
import type { Camera } from '$lib/api';

vi.mock('lucide-svelte', () => ({
  Pencil: () => null,
  Trash2: () => null,
  Play: () => null,
  Square: () => null,
  RotateCw: () => null,
  Loader2: () => null,
  WifiOff: () => null,
  AlertCircle: () => null,
  Eye: () => null,
  Headphones: () => null,
}));

const baseCamera = (over: Partial<Camera> = {}): Camera =>
  ({
    id: 'cam-1',
    name: 'Front Door',
    status: 'recording',
    protocol: 'onvif',
    encoding: 'h265',
    group: '室外',
    ...over,
  }) as Camera;

const baseProps = (over: Partial<Camera> = {}) => ({
  camera: baseCamera(over),
  onedit: vi.fn(),
  ondelete: vi.fn(),
  onstart: vi.fn(),
  onstop: vi.fn(),
  onrestart: vi.fn(),
  onrediscover: vi.fn(),
  onactivate: vi.fn().mockResolvedValue(undefined),
});

const buttonByLabel = (container: HTMLElement, label: string) =>
  Array.from(container.querySelectorAll('button')).find(
    (b) => b.getAttribute('aria-label') === label || b.getAttribute('title') === label,
  ) as HTMLButtonElement | undefined;

afterEach(() => cleanup());

describe('CameraListRow', () => {
  it('renders name, group, protocol and the live link', () => {
    const props = baseProps();
    const { container } = render(CameraListRow, { props });
    expect(container.textContent).toContain('Front Door');
    expect(container.textContent).toContain('室外');
    expect(container.textContent).toContain('onvif');
    const link = container.querySelector('a[href="#/live/cam-1"]');
    expect(link).not.toBeNull();
  });

  it('shows the thermal badge only for thermal channels', () => {
    const plain = render(CameraListRow, { props: baseProps() });
    expect(plain.container.textContent).not.toContain('Thermal');
    cleanup();
    const thermal = render(CameraListRow, { props: baseProps({ imaging_type: 'thermal' }) });
    expect(thermal.container.textContent).toContain('Thermal');
  });

  it('offers stop while recording and start while stopped', async () => {
    const rec = baseProps();
    const first = render(CameraListRow, { props: rec });
    const stopBtn = buttonByLabel(first.container, 'Stop')!;
    expect(stopBtn).toBeTruthy();
    await fireEvent.click(stopBtn);
    expect(rec.onstop).toHaveBeenCalledWith(rec.camera);
    cleanup();

    const stopped = baseProps({ status: 'stopped' });
    const second = render(CameraListRow, { props: stopped });
    const startBtn = buttonByLabel(second.container, 'Start')!;
    expect(startBtn).toBeTruthy();
    await fireEvent.click(startBtn);
    expect(stopped.onstart).toHaveBeenCalledWith(stopped.camera);
  });

  it('fires edit and delete callbacks', async () => {
    const props = baseProps();
    const { container } = render(CameraListRow, { props });
    await fireEvent.click(buttonByLabel(container, 'Edit')!);
    await fireEvent.click(buttonByLabel(container, 'Move to Archive')!);
    expect(props.onedit).toHaveBeenCalledWith(props.camera);
    expect(props.ondelete).toHaveBeenCalledWith(props.camera);
  });

  it('activates a pending camera through the inline dialog', async () => {
    const props = baseProps({ activation_state: 'pending_activation', status: 'stopped' });
    const { container, getByPlaceholderText } = render(CameraListRow, { props });
    await fireEvent.click(buttonByLabel(container, 'Activate')!);
    const user = getByPlaceholderText('Username') as HTMLInputElement;
    const pass = getByPlaceholderText('Password') as HTMLInputElement;
    await fireEvent.input(user, { target: { value: 'admin' } });
    await fireEvent.input(pass, { target: { value: 'secret' } });
    const submit = Array.from(container.querySelectorAll('button')).find((b) => /Activate/.test(b.textContent || ''))!;
    await fireEvent.click(submit);
    expect(props.onactivate).toHaveBeenCalledWith(props.camera, {
      username: 'admin',
      password: 'secret',
    });
  });
});
