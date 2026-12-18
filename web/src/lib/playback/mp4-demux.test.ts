import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { demuxMp4Video } from './mp4-demux';

const fixture = (name: string) => {
  // Node pools small Buffers inside a shared ArrayBuffer with byteOffset != 0 —
  // slice out an exactly-sized standalone ArrayBuffer for absolute-offset parsing.
  const b = readFileSync(path.resolve(__dirname, '__fixtures__', name));
  return b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength) as ArrayBuffer;
};

describe('mp4-demux (real ffmpeg fixtures)', () => {
  it('parses an H.265 MP4: codec config, samples, keyframes, timing', () => {
    const d = demuxMp4Video(fixture('hevc.mp4'));
    expect(d.codec).toBe('h265');
    expect(d.codecInfo.codec).toBe('h265');
    expect(d.codecInfo.sps.length).toBeGreaterThan(0);
    expect(d.codecInfo.pps.length).toBeGreaterThan(0);
    expect(d.codecInfo.vps?.length ?? 0).toBeGreaterThan(0);
    expect(d.samples.length).toBe(20); // 2s @ 10fps
    // 10fps → 100ms per frame. x265 emits B-frames (bframes=4 default), so
    // samples arrive in DECODE order and ptsMs (stts+ctts composition) is
    // non-monotonic — the first decoded sample (IDR) displays at a later pts;
    // the SORTED presentation timestamps step uniformly at ~100ms. (ffmpeg
    // ctts v0 cannot carry negative offsets, so the earliest displayed pts is
    // the B-frame cascade depth — 200ms here — not 0.)
    const sorted = d.samples.map((s) => s.ptsMs).sort((a, b) => a - b);
    expect(sorted[0]).toBeGreaterThanOrEqual(0);
    for (let i = 1; i < sorted.length; i++) {
      expect(sorted[i] - sorted[i - 1]).toBeCloseTo(100, 4);
    }
    expect(sorted[sorted.length - 1]).toBeGreaterThan(1500);
    expect(d.samples.some((s) => s.isKeyframe)).toBe(true);
    // First sample of an x265 encode starts with the parameter sets inline
    // (VPS/SPS/PPS + IDR) — at least an IDR NAL must be present.
    expect(d.samples[0].nalus.length).toBeGreaterThan(0);
    expect(d.hasAudioTrack).toBe(false);
    expect(d.durationMs).toBeGreaterThan(1500);
    expect(d.durationMs).toBeLessThan(4000);
  });

  it('parses an H.264 MP4: avcC config → SPS/PPS, no VPS', () => {
    const d = demuxMp4Video(fixture('h264.mp4'));
    expect(d.codec).toBe('h264');
    expect(d.codecInfo.sps.length).toBeGreaterThan(0);
    expect(d.codecInfo.pps.length).toBeGreaterThan(0);
    expect(d.codecInfo.vps).toBeUndefined();
    expect(d.samples.length).toBe(20);
  });

  it('rejects non-MP4 input with a clear error', () => {
    expect(() => demuxMp4Video(new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8, 9]).buffer)).toThrow(/moov/);
  });
});
