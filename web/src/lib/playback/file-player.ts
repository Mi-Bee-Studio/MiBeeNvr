/**
 * File playback backend for the playback-page decode fallback (#1399
 * follow-up / 回放兼容线): plays a recorded MP4 through the shared
 * `lib/webcodecs-player/Decoder` (WebCodecs first, WASM libde265 fallback)
 * when the browser cannot decode it natively.
 *
 * Design:
 *   - The MP4 is fetched whole (segments are bounded; `maxSizeBytes` guards
 *     pathological files — callers fall back to the native <video> path).
 *   - `mp4-demux.ts` yields codec config + samples (decode order, with
 *     composition-corrected ptsMs).
 *   - Audio, when present, plays through a plain hidden <audio> element with
 *     the same URL — browsers decode MP4 audio natively — and doubles as the
 *     playback clock. Without audio, performance.now() drives the clock.
 *   - Decoded frames render into a caller-provided <canvas>.
 *
 * Seek is intentionally NOT in v1: recordings play through sequentially and
 * the timeline UI keeps native playback for MSE-capable browsers. Documented
 * limitation, revisit when the WASM/WebCodecs path becomes primary.
 */

import { demuxMp4Video } from './mp4-demux';
import { Decoder } from '../webcodecs-player/decoder';
import type { CodecInfo } from '../webcodecs-player/protocol';

export const DEFAULT_MAX_FILE_BYTES = 512 * 1024 * 1024;

export interface FilePlayerOptions {
  url: string;
  canvas: HTMLCanvasElement;
  /** Hidden audio element with the same URL; the clock when audio exists. */
  audio: HTMLAudioElement | null;
  maxSizeBytes?: number;
  onState: (state: 'loading' | 'playing' | 'ended') => void;
  onError: (message: string) => void;
}

export interface FilePlayerInfo {
  codec: 'h264' | 'h265';
  tier: 'webcodecs' | 'wasm';
  samples: number;
}

export class FileTooLargeError extends Error {
  constructor(size: number) {
    super(`file too large for decode fallback: ${size} bytes`);
    this.name = 'FileTooLargeError';
  }
}

export interface FilePlayer {
  info: FilePlayerInfo;
  destroy(): void;
}

export async function startFilePlayback(o: FilePlayerOptions): Promise<FilePlayer> {
  const maxSize = o.maxSizeBytes ?? DEFAULT_MAX_FILE_BYTES;
  const abort = new AbortController();

  o.onState('loading');
  const resp = await fetch(o.url, { signal: abort.signal });
  if (!resp.ok) throw new Error(`fetch failed: HTTP ${resp.status}`);
  const declared = Number(resp.headers.get('content-length') ?? 0);
  if (declared > maxSize) throw new FileTooLargeError(declared);
  const buf = await resp.arrayBuffer();
  if (buf.byteLength > maxSize) throw new FileTooLargeError(buf.byteLength);

  const demuxed = demuxMp4Video(buf);
  const codecInfo: CodecInfo = {
    codec: demuxed.codecInfo.codec,
    profile: demuxed.codecInfo.profile,
    level: demuxed.codecInfo.level,
    sps: demuxed.codecInfo.sps,
    pps: demuxed.codecInfo.pps,
    vps: demuxed.codecInfo.vps,
  };

  const decoder = new Decoder();
  await decoder.configure(codecInfo);

  const ctx = o.canvas.getContext('2d');
  if (!ctx) throw new Error('canvas 2d context unavailable');
  let canvasW = 0;
  let canvasH = 0;

  let decodedFrames = 0;
  decoder.onFrame((frame) => {
    if (canvasW !== frame.displayWidth || canvasH !== frame.displayHeight) {
      canvasW = frame.displayWidth;
      canvasH = frame.displayHeight;
      o.canvas.width = canvasW;
      o.canvas.height = canvasH;
    }
    ctx.drawImage(frame, 0, 0, canvasW, canvasH);
    frame.close();
    decodedFrames++;
  });
  decoder.onWasmFrame((frame: { rgba?: Uint8Array; width: number; height: number }) => {
    if (canvasW !== frame.width || canvasH !== frame.height) {
      canvasW = frame.width;
      canvasH = frame.height;
      o.canvas.width = canvasW;
      o.canvas.height = canvasH;
    }
    const img = ctx.createImageData(frame.width, frame.height);
    img.data.set(frame.rgba!);
    ctx.putImageData(img, 0, 0);
    decodedFrames++;
  });

  let raf = 0;
  let stopped = false;
  let cursor = 0;
  const firstPts = demuxed.samples.length ? demuxed.samples[0].ptsMs : 0;
  let wallStart = 0;

  const audio = o.audio;
  const useAudioClock = !!(audio && demuxed.hasAudioTrack);

  const finish = (ended: boolean) => {
    if (stopped) return;
    stopped = true;
    cancelAnimationFrame(raf);
    if (audio && !audio.paused) audio.pause();
    decoder.close();
    o.onState(ended && decodedFrames > 0 ? 'ended' : 'playing');
    if (!ended && decodedFrames === 0) {
      o.onError('no frames decoded');
    }
  };

  // Pump loop: feed every sample whose presentation time has come. Audio
  // element time is the clock (relative to the first sample's pts); without
  // audio, a wall clock started at play time drives the schedule.
  const pump = () => {
    if (stopped) return;
    const nowMs = useAudioClock && audio ? audio.currentTime * 1000 : performance.now() - wallStart;
    // Feed with a small lookahead so the decoder pipeline stays primed.
    while (cursor < demuxed.samples.length && demuxed.samples[cursor].ptsMs - firstPts <= nowMs + 120) {
      const s = demuxed.samples[cursor++];
      decoder.decode(s.nalus, s.ptsMs, s.isKeyframe);
    }
    const audioDone = useAudioClock && audio ? audio.ended : false;
    if (cursor >= demuxed.samples.length && (!useAudioClock || audioDone || nowMs > demuxed.durationMs + 300)) {
      finish(true);
      return;
    }
    raf = requestAnimationFrame(pump);
  };

  const startClock = () => {
    wallStart = performance.now();
    o.onState('playing');
    raf = requestAnimationFrame(pump);
  };

  if (useAudioClock && audio) {
    // The audio element both plays sound and provides the clock. Wait for it
    // to be seekable, then play; a blocked autoplay() still yields a running
    // clock via the timeupdate-free rAF loop reading currentTime (which
    // advances only when actually playing — if the browser blocks playback,
    // the first user gesture on the page resumes it; recordings pages are
    // gesture-context by definition since the user clicked a recording).
    audio.currentTime = 0;
    try {
      await audio.play();
    } catch {
      /* autoplay policy — proceed; pump reads currentTime (0) until it runs */
    }
    startClock();
  } else {
    startClock();
  }

  return {
    info: {
      codec: demuxed.codec,
      tier: (decoder as unknown as { _mode?: 'webcodecs' | 'wasm' })._mode ?? 'webcodecs',
      samples: demuxed.samples.length,
    },
    destroy() {
      stopped = true;
      cancelAnimationFrame(raf);
      abort.abort();
      if (audio && !audio.paused) audio.pause();
      decoder.close();
    },
  };
}
