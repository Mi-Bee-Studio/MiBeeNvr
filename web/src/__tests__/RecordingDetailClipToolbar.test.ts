import { render, screen, waitFor, cleanup } from '@testing-library/svelte';
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';

const getRecordingMock = vi.hoisted(() => vi.fn());
const listTimelapseMergesMock = vi.hoisted(() => vi.fn());

vi.mock('$lib/api', async (importOriginal) => {
  const orig = await importOriginal<typeof import('$lib/api')>();
  return {
    ...orig,
    getRecording: getRecordingMock,
    listTimelapseMerges: listTimelapseMergesMock,
    listRecordings: vi.fn(async () => ({ recordings: [] })),
    getCamera: vi.fn(async () => ({ id: 'cam1', name: 'cam', recording_enabled: true })),
    probeMergedRecordingCodec: vi.fn(async () => null),
    getTimelapseMergeDownloadUrl: vi.fn(() => ''),
  };
});

vi.mock('lucide-svelte', () => {
  const names = [
    'AlertTriangle', 'RefreshCw', 'Clapperboard', 'Hourglass', 'Download', 'Trash2',
    'ChevronLeft', 'ChevronRight', 'Scissors', 'Play', 'Pause', 'Volume2', 'VolumeX',
    'Maximize', 'Loader2', 'Calendar', 'Clock', 'X', 'Copy', 'Link', 'Film', 'Scissors',
  ];
  const mock: Record<string, unknown> = {};
  for (const name of names) mock[name] = () => document.createElement('span');
  return mock;
});

vi.mock('../routes/recordings/MergePanel.svelte', () => ({ default: () => null }));
vi.mock('../routes/recordings/PlaybackPanel.svelte', () => ({ default: () => null }));
vi.mock('../routes/recordings/MetaEditor.svelte', () => ({ default: () => null }));
vi.mock('../lib/components/TimelapseMergePlayer.svelte', () => ({ default: () => null }));
vi.mock('../lib/components/ThermalHistoryChart.svelte', () => ({ default: () => null }));
vi.mock('../lib/components/recordings/AudioCompanion.svelte', () => ({ default: () => null }));

import RecordingDetail from '../routes/RecordingDetail.svelte';

const recording = {
  id: 'rec1',
  camera_id: 'cam1',
  camera_name: 'cam',
  started_at: '2026-12-02T00:00:00Z',
  ended_at: '2026-12-02T00:01:00Z',
  duration: 60,
  format: 'mp4',
  file_size: 1024,
  file_path: '/x.mp4',
  merge_status: 'pending',
};

describe('RecordingDetail clip toolbar (#1290)', () => {
  beforeEach(() => {
    getRecordingMock.mockResolvedValue(recording);
    listTimelapseMergesMock.mockResolvedValue({ merges: [] });
  });
  afterEach(() => cleanup());

  it('offers clip sharing even when the day has no timelapse merge', async () => {
    render(RecordingDetail, { props: { recordingId: 'rec1' } });
    await waitFor(() => expect(screen.getByText('Clip & share')).toBeTruthy());
    expect(screen.getByText('Select range')).toBeTruthy();
  });
});
