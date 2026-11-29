import { describe, it, expect, vi, beforeEach } from 'vitest';
import { apiRequest } from './client';
import { getSurveillanceLayout, saveSurveillanceLayout } from './ui-state';

vi.mock('./client', () => ({ apiRequest: vi.fn() }));

const mockedRequest = vi.mocked(apiRequest);

describe('UI layout API client', () => {
  beforeEach(() => mockedRequest.mockReset());

  it('reads the shared layout document', async () => {
    const response = { layout: null, updated_at: '' };
    mockedRequest.mockResolvedValue(response);

    await expect(getSurveillanceLayout()).resolves.toBe(response);
    expect(mockedRequest).toHaveBeenCalledWith('/ui/layout');
  });

  it('writes the layout document with PUT', async () => {
    const doc = {
      cameraIds: ['cam-1'],
      maxGridCameras: 4,
      photoWall: false,
      rotationSecs: 0,
      wallTemplateId: 'hero',
      presets: [],
    };
    const response = { layout: doc, updated_at: '2026-11-29T12:00:00Z' };
    mockedRequest.mockResolvedValue(response);

    await expect(saveSurveillanceLayout(doc)).resolves.toBe(response);
    expect(mockedRequest).toHaveBeenCalledWith('/ui/layout', {
      method: 'PUT',
      body: JSON.stringify(doc),
    });
  });
});
