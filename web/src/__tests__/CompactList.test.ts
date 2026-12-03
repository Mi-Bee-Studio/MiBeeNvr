import { render, cleanup } from '@testing-library/svelte';
import { describe, it, expect, afterEach } from 'vitest';
import CompactList from '../lib/components/library/CompactList.svelte';
import type { Recording, Camera } from '../lib/api';
import type { ManagerStatus, TranscodeTask } from '../lib/api/transcoding';

afterEach(() => cleanup());

// Regression coverage for the list view of the recordings page. The component
// renders one row per recording; every per-row lookup (camera name, transcode
// task state) must resolve against the component's own props.

const cameras = [
  { id: 'cam-a', name: 'Front Door' },
  { id: 'cam-b', name: 'Back Yard' },
] as unknown as Camera[];

function rec(id: string, cameraId: string): Recording {
  return {
    id,
    camera_id: cameraId,
    duration: 60,
    file_size: 1024,
    started_at: '2026-12-03T01:00:00Z',
    format: 'h264',
    merge_status: 'none',
  } as unknown as Recording;
}

function task(recordingId: string, patch: Partial<TranscodeTask>): TranscodeTask {
  return {
    id: 1,
    camera_id: 'cam-a',
    recording_id: recordingId,
    input_path: '/data/in.mp4',
    input_format: 'mp4',
    output_path: '/data/out.mp4',
    output_format: 'mp4',
    status: 'running',
    progress: 0,
    error: '',
    created_at: '2026-12-03T01:00:00Z',
    started_at: null,
    completed_at: null,
    original_deleted: false,
    ...patch,
  };
}

function manager(results: TranscodeTask[]): ManagerStatus {
  return { enabled: true, hardware: null, queue_length: 0, active_jobs: 0, recent_results: results };
}

const noop = () => {};

function renderList(recordings: Recording[], transcodingStatus: ManagerStatus | null = null) {
  return render(CompactList, {
    recordings,
    cameras,
    ontoggleselect: noop,
    onview: noop,
    ondelete: noop,
    transcodingStatus,
    currentPage: 1,
    totalPages: 1,
    totalRecordings: recordings.length,
  });
}

const texts = (container: HTMLElement, selector: string) =>
  [...container.querySelectorAll(selector)].map((n) => n.textContent?.trim());

describe('CompactList', () => {
  it('renders one row per recording with the camera name and id', () => {
    const { container } = renderList([rec('r1', 'cam-a'), rec('r2', 'cam-b')]);
    expect(container.querySelectorAll('.list-row')).toHaveLength(2);
    expect(texts(container, '.camera-name')).toEqual(['Front Door', 'Back Yard']);
    expect(texts(container, '.camera-id')).toEqual(['cam-a', 'cam-b']);
  });

  it('falls back to the raw camera id when the camera is not in the list', () => {
    const { container } = renderList([rec('r1', 'cam-archived')]);
    expect(texts(container, '.camera-name')).toEqual(['cam-archived']);
  });

  it('shows transcoding progress only on the row with a running task', () => {
    const status = manager([task('r1', { status: 'running', progress: 40 })]);
    const { container } = renderList([rec('r1', 'cam-a'), rec('r2', 'cam-b')], status);
    const runningRows = container.querySelectorAll('.list-row.has-transcoding');
    expect(runningRows).toHaveLength(1);
    expect(texts(runningRows[0] as HTMLElement, '.camera-name')).toEqual(['Front Door']);
    expect(runningRows[0]?.querySelector('.progress-fill')?.getAttribute('style')).toContain('width: 40%');
    expect(container.querySelectorAll('.progress-row')).toHaveLength(1);
  });

  it('shows error details on the row whose task failed', () => {
    const status = manager([task('r2', { status: 'failed', error: 'ffmpeg exited 1' })]);
    const { container } = renderList([rec('r1', 'cam-a'), rec('r2', 'cam-b')], status);
    const failedRows = container.querySelectorAll('.list-row.has-error');
    expect(failedRows).toHaveLength(1);
    expect(texts(failedRows[0] as HTMLElement, '.camera-name')).toEqual(['Back Yard']);
    expect(texts(container, '.error-pre')).toEqual(['ffmpeg exited 1']);
  });

  it('offers the transcoded download only for completed tasks that kept the original', () => {
    const status = manager([
      task('r1', { status: 'completed', progress: 100 }),
      task('r2', { status: 'completed', progress: 100, original_deleted: true }),
    ]);
    const { container } = renderList([rec('r1', 'cam-a'), rec('r2', 'cam-b')], status);
    const downloadButtons = container.querySelectorAll('.action-btn--download');
    expect(downloadButtons).toHaveLength(1);
    expect(downloadButtons[0]?.closest('.list-row')?.querySelector('.camera-name')?.textContent?.trim()).toBe(
      'Front Door',
    );
  });

  it('gates the transcode actions on transcoding being enabled', () => {
    const done = manager([task('r1', { status: 'completed', progress: 100 })]);
    const disabled = renderList([rec('r1', 'cam-a'), rec('r2', 'cam-b')], { ...done, enabled: false });
    expect(disabled.container.querySelector('.action-btn--transcode')).toBeNull();
    expect(disabled.container.querySelector('.action-btn--download')).toBeNull();
    cleanup();

    const enabled = renderList([rec('r1', 'cam-a'), rec('r2', 'cam-b')], done);
    // Both rows are idle (a completed task is not active) → both offer a transcode.
    expect(enabled.container.querySelectorAll('.action-btn--transcode')).toHaveLength(2);
    expect(enabled.container.querySelectorAll('.action-btn--download')).toHaveLength(1);
  });
});
