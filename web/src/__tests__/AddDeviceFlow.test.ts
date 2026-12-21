import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, afterEach } from 'vitest';
import AddDeviceFlow from '../lib/components/AddDeviceFlow.svelte';
import type { ProtocolInfo } from '../lib/api';

vi.mock('$lib/i18n', () => ({ t: (key: string) => key }));

vi.mock('lucide-svelte', () => {
  const icons = ['ArrowLeft', 'CheckCircle2', 'PenLine', 'Radar', 'X'];
  const mock: Record<string, () => HTMLElement> = {};
  for (const name of icons) mock[name] = () => document.createElement('span');
  return mock;
});

async function stubPanel() {
  const mod = await import('./__fixtures__/BlankPanel.svelte');
  return { default: mod.default };
}
vi.mock('$lib/components/CameraForm.svelte', () => stubPanel());
vi.mock('$lib/components/DiscoveryPanel.svelte', () => stubPanel());

const protocols = [
  {
    id: 'rtsp',
    label: 'RTSP',
    encodings: ['h264'],
    builtIn: true,
    capabilities: { hls: true, ptz: false, snapshot: false, discovery: false, auth: true },
  },
  {
    id: 'onvif',
    label: 'ONVIF',
    encodings: ['h264'],
    builtIn: true,
    capabilities: { hls: true, ptz: true, snapshot: true, discovery: true, auth: false },
  },
] as ProtocolInfo[];

function props(overrides: Record<string, unknown> = {}) {
  return {
    protocols,
    protocolsMap: new Map(protocols.map((p) => [p.id, p])),
    cameras: [],
    onclose: vi.fn(),
    ...overrides,
  };
}

describe('AddDeviceFlow', () => {
  afterEach(() => cleanup());

  it('starts on the mode step with scan and manual choices', () => {
    const { container } = render(AddDeviceFlow, { props: props() });
    expect(container.textContent).toContain('cameras.addFlow.chooseProtocol');
    expect(container.textContent).toContain('discovery.scanDevices');
    expect(container.textContent).toContain('cameras.addManually');
  });

  it('honours initialMode="manual"', () => {
    const { container } = render(AddDeviceFlow, { props: props({ initialMode: 'manual' }) });
    expect(container.textContent).toContain('cameras.addFlow.manualFor');
  });

  it('honours initialMode="scan" when a discovery protocol exists', () => {
    const { container } = render(AddDeviceFlow, { props: props({ initialMode: 'scan' }) });
    expect(container.textContent).toContain('cameras.addFlow.back');
    expect(container.textContent).not.toContain('cameras.addFlow.manualFor');
  });

  it('goes to the manual step with the chosen protocol and back again', async () => {
    const { container } = render(AddDeviceFlow, { props: props() });
    const onvif = [...container.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'ONVIF');
    expect(onvif).toBeTruthy();
    await fireEvent.click(onvif!);
    expect(container.textContent).toContain('cameras.addFlow.manualFor');
    const back = [...container.querySelectorAll('button')].find((b) => b.textContent?.includes('cameras.addFlow.back'));
    await fireEvent.click(back!);
    expect(container.textContent).toContain('cameras.addFlow.chooseProtocol');
  });
});
