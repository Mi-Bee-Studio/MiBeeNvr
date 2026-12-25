import { render, cleanup, fireEvent, waitFor } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import Cameras from '$lib/../routes/Cameras.svelte';
import { showToast } from '$lib/toast.svelte';

vi.mock('$lib/i18n', () => ({
  t: (key: string, params?: Record<string, unknown>) =>
    params ? `${key}:${JSON.stringify(params)}` : key,
}));

vi.mock('lucide-svelte', () => {
  const names = [
    'AlertCircle', 'Camera', 'Archive', 'Plus', 'ExternalLink', 'Loader2',
    'Pencil', 'ChevronRight', 'ChevronDown', 'Trash2', 'LayoutGrid', 'List',
    'Folder', 'FolderOpen', 'ChevronsUp', 'ChevronsDown', 'Search', 'X',
    'Eye', 'EyeOff', 'AlertTriangle',
  ];
  return Object.fromEntries(names.map((n) => [n, () => null]));
});

vi.mock('$lib/toast.svelte', () => ({ showToast: vi.fn() }));

const mocks = vi.hoisted(() => ({
  listCameras: vi.fn(),
  getMe: vi.fn(),
  getUnusedCameraCleanupCandidates: vi.fn(),
  cleanupUnusedCameras: vi.fn(),
}));

vi.mock('$lib/api', async () => {
  const actual = await vi.importActual('$lib/api');
  return {
    ...actual,
    listCameras: mocks.listCameras,
    getMe: mocks.getMe,
    getUnusedCameraCleanupCandidates: mocks.getUnusedCameraCleanupCandidates,
    cleanupUnusedCameras: mocks.cleanupUnusedCameras,
    listCameraGroups: vi.fn().mockResolvedValue([]),
    listProtocols: vi.fn().mockResolvedValue([]),
    xiaomiDevices: vi.fn().mockResolvedValue({ devices: [] }),
    getHealthStatus: vi.fn().mockResolvedValue({}),
    getTranscodingSettings: vi.fn().mockResolvedValue({ enabled: false }),
    getTranscodingCheck: vi.fn().mockResolvedValue({}),
    getUntranscodedRecordingCount: vi.fn().mockResolvedValue(0),
    getCameraRecordingStats: vi.fn().mockResolvedValue({ recording_count: 0, total_size: 0 }),
    batchCameras: vi.fn(),
    getCameraBatchJob: vi.fn(),
    getCameraProtocols: vi.fn().mockResolvedValue([]),
    rediscoverCamera: vi.fn(),
    activateCamera: vi.fn(),
    startCamera: vi.fn(),
    stopCamera: vi.fn(),
    updateCamera: vi.fn(),
    deleteCamera: vi.fn(),
    renameCameraGroup: vi.fn(),
    setCameraGroupsOrder: vi.fn(),
    createCameraGroup: vi.fn(),
    deleteCameraGroup: vi.fn(),
    appendAuthToken: (u: string) => u,
    API_BASE: '/api',
  };
});

async function stubPanel() {
  return { default: (await import('./__fixtures__/BlankPanel.svelte')).default };
}
vi.mock('$lib/components/AddDeviceFlow.svelte', () => stubPanel());
vi.mock('$lib/components/CameraForm.svelte', () => stubPanel());
vi.mock('$lib/components/CameraCard.svelte', () => stubPanel());
vi.mock('$lib/components/CameraListRow.svelte', () => stubPanel());
vi.mock('$lib/components/OnboardingOverlay.svelte', () => stubPanel());
vi.mock('$lib/components/cameras/ArchivesTab.svelte', () => stubPanel());

class FakeEventSource {
  addEventListener() {}
  close() {}
  onerror: (() => void) | null = null;
}

describe('Cameras manual unused-camera cleanup', () => {
  beforeEach(() => {
    vi.stubGlobal('EventSource', FakeEventSource);
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    mocks.listCameras.mockResolvedValue([]);
    mocks.getMe.mockResolvedValue({ username: 'admin', role: 'admin' });
    mocks.getUnusedCameraCleanupCandidates.mockResolvedValue({ count: 111, cameras: [] });
    mocks.cleanupUnusedCameras.mockResolvedValue({ deleted: 111, failed: 0, ids: [], errors: [] });
    vi.mocked(showToast).mockClear();
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('shows an admin-only manual cleanup button with candidate count and confirms before deleting', async () => {
    const { findByRole, queryByRole, getByText } = render(Cameras);
    const btn = await findByRole('button', { name: /cameras.cleanupUnused.button/ });
    expect(btn.textContent).toContain('"count":"111"');
    expect(queryByRole('dialog')).toBeNull();

    await fireEvent.click(btn);
    const dialog = await waitFor(() => getByText('cameras.cleanupUnused.title')).then(() =>
      document.querySelector('[role="dialog"]')!,
    );
    expect(dialog).not.toBeNull();
    expect(dialog.textContent).toContain('cameras.cleanupUnused.message');
    expect(mocks.cleanupUnusedCameras).not.toHaveBeenCalled();

    const confirmBtn = Array.from(dialog.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('cameras.cleanupUnused.confirm'),
    )!;
    await fireEvent.click(confirmBtn);
    await waitFor(() => expect(mocks.cleanupUnusedCameras).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(vi.mocked(showToast)).toHaveBeenCalledWith(
      expect.stringContaining('cameras.cleanupUnused.done'), 'success',
    ));
  });

  it('hides the cleanup button for non-admin users', async () => {
    mocks.getMe.mockResolvedValue({ username: 'viewer', role: 'viewer' });
    const { queryByRole, findByText } = render(Cameras);
    await findByText('cameras.title');
    await waitFor(() => expect(mocks.getMe).toHaveBeenCalled());
    expect(queryByRole('button', { name: /cameras.cleanupUnused.button/ })).toBeNull();
  });
});