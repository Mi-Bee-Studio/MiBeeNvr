/**
 * File playback backend for the playback-page decode fallback (#1399
 * follow-up): plays a recorded MP4 through the shared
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
 *     playback clock. Without audio, performance.now() drives the clock. If
 *     the audio element stops advancing (decode failure / blocked autoplay),
 *     the wall clock takes over so playback never wedges.
 *   - Decoded frames are queued and presented when their presentation time
 *     arrives (decode order != presentation order with B-frames).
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

/** The shared Decoder works in 90 kHz units (the WASM backend derives its frame budget from /90). */
const PTS_UNITS_PER_MS = 90;
/** Feed samples whose presentation time is within this window (covers B-frame reorder). */
const DECODE_LOOKAHEAD_MS = 500;
/** Give up on the audio element as a clock after this long without progress. */
const AUDIO_CLOCK_STALL_MS = 1500;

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

interface PendingFrame {
  /** Presentation time in ms relative to the earliest sample. */
  ptsMs: number;
  /** VideoFrame path (WebCodecs or WASM with VideoFrame available). */
  frame?: VideoFrame;
  /** Raw RGBA path (WASM on plain HTTP): copied out of the decoder's reuse buffer. */
  rgba?: Uint8Array;
  width?: number;
  height?: number;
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
  let stopped = false;
  let raf = 0;
  const pending: PendingFrame[] = [];
  const audio = o.audio;
  const useAudioClock = !!(audio && demuxed.hasAudioTrack);
  let decodedFrames = 0;
  let presentedFrames = 0;

  const dropPending = () => {
    for (const p of pending) {
      if (p.frame) {
        try {
          p.frame.close();
        } catch {
          /* already closed */
        }
      }
    }
    pending.length = 0;
  };

  const finishWithError = (msg: string) => {
    if (stopped) return;
    stopped = true;
    cancelAnimationFrame(raf);
    dropPending();
    if (audio && !audio.paused) audio.pause();
    decoder.close();
    o.onError(msg);
  };

  // Stall and error hooks must be armed before configure/playback so a
  // decoder that produces nothing surfaces as an error instead of hanging.
  decoder.onError((err) => finishWithError(`decode error: ${err?.message || err}`));
  decoder.onStall(() => finishWithError('decoder stalled (no frames produced)'));

  await decoder.configure(codecInfo);

  const ctx = o.canvas.getContext('2d');
  if (!ctx) throw new Error('canvas 2d context unavailable');
  let canvasW = 0;
  let canvasH = 0;

  // Presentation origin = earliest displayed timestamp. The first sample in
  // DECODE order is not the earliest when B-frames are present.
  let originMs = Infinity;
  for (const s of demuxed.samples) {
    if (s.ptsMs < originMs) originMs = s.ptsMs;
  }
  if (!Number.isFinite(originMs)) originMs = 0;

  const drawFrame = (p: PendingFrame) => {
    if (p.frame) {
      const w = p.frame.displayWidth;
      const h = p.frame.displayHeight;
      if (canvasW !== w || canvasH !== h) {
        canvasW = w;
        canvasH = h;
        o.canvas.width = w;
        o.canvas.height = h;
      }
      ctx.drawImage(p.frame, 0, 0, w, h);
      try {
        p.frame.close();
      } catch {
        /* already closed */
      }
    } else if (p.rgba && p.width && p.height) {
      const w = p.width;
      const h = p.height;
      if (canvasW !== w || canvasH !== h) {
        canvasW = w;
        canvasH = h;
        o.canvas.width = w;
        o.canvas.height = h;
      }
      const img = ctx.createImageData(w, h);
      img.data.set(p.rgba);
      ctx.putImageData(img, 0, 0);
    }
    presentedFrames++;
  };

  // Frames arrive in DECODE order; their timestamps are presentation times.
  // After the first frame arrives, the decoder may emit multiple frames per
  // decode call (B-frames), so push them all onto the presentation queue.
  decoder.onFrame((frame) => {
    decodedFrames++;
    pending.push({ frame, ptsMs: frame.timestamp / PTS_UNITS_PER_MS });
    pending.sort((a, b) => a.ptsMs - b.ptsMs);
  });
  decoder.onWasmFrame((frame: { rgba?: Uint8Array; width: number; height: number; pts: number }) => {
    decodedFrames++;
    // The WASM decoder reuses one RGBA buffer — copy before queueing.
    pending.push({
      rgba: frame.rgba ? new Uint8Array(frame.rgba) : undefined,
      width: frame.width,
      height: frame.height,
      ptsMs: frame.pts / PTS_UNITS_PER_MS,
    });
    pending.sort((a, b) => a.ptsMs - b.ptsMs);
  });

  let cursor = 0;
  let drained = false;
  let wallStart = 0;
  let audioClockDead = false;
  let lastAudioMs = 0;
  let lastAudioProgressAt = 0;

  const cleanupAndFinish = () => {
    if (stopped) return;
    stopped = true;
    cancelAnimationFrame(raf);
    dropPending();
    if (audio && !audio.paused) audio.pause();
    decoder.close();
    o.onState(presentedFrames > 0 ? 'ended' : 'playing');
    if (presentedFrames === 0) {
      o.onError('no frames decoded');
    }
  };

  /** Playback position in ms (0 = earliest displayed frame). */
  const nowMs = (): number => {
    if (useAudioClock && audio && !audioClockDead) {
      const t = audio.currentTime * 1000;
      const wall = performance.now();
      if (t > lastAudioMs + 1) {
        lastAudioMs = t;
        lastAudioProgressAt = wall;
      } else if (lastAudioProgressAt > 0 && wall - lastAudioProgressAt > AUDIO_CLOCK_STALL_MS && !audio.paused) {
        // Audio element stopped advancing (decode failure / blocked autoplay):
        // continue on the wall clock from the current position.
        audioClockDead = true;
        wallStart = wall - t;
      }
      if (!audioClockDead) return t;
    }
    return performance.now() - wallStart;
  };

  // Pump loop: feed samples in DECODE order with a small lookahead (the
  // decoder needs references before dependents; B-frames reorder display),
  // then present queued frames whose presentation time has arrived.
  const pump = async () => {
    if (stopped) return;
    const posMs = nowMs();

    try {
      // Keep the next sample for a later tick if the native decoder is full.
      while (
        cursor < demuxed.samples.length &&
        !decoder.decodeQueueFull &&
        demuxed.samples[cursor].ptsMs - originMs <= posMs + DECODE_LOOKAHEAD_MS
      ) {
        const s = demuxed.samples[cursor++];
        // 90 kHz only affects the WASM frame-budget EMA; WebCodecs treats it as
        // an opaque timestamp.
        decoder.decode(s.nalus, s.ptsMs * PTS_UNITS_PER_MS, s.isKeyframe);
      }
      if (cursor === demuxed.samples.length && !drained) {
        // Reordered pictures can remain in the decoder after the last sample.
        await decoder.flush();
        if (stopped) return;
        drained = true;
      }
    } catch (err) {
      finishWithError(`decode error: ${err instanceof Error ? err.message : err}`);
      return;
    }

    while (pending.length > 0 && pending[0].ptsMs - originMs <= posMs) {
      const p = pending.shift()!;
      // Drop frames that are far behind the clock (slow decode) unless this
      // is the only due frame — keep something on screen in every case.
      const stale = posMs - (p.ptsMs - originMs) > 500;
      if (stale && pending.length > 0 && pending[0].ptsMs - originMs <= posMs) {
        if (p.frame) {
          try {
            p.frame.close();
          } catch {
            /* already closed */
          }
        }
        continue;
      }
      drawFrame(p);
    }

    const audioDone = useAudioClock && audio ? audio.ended : false;
    if (drained && (audioDone || (decodedFrames > 0 && posMs > demuxed.durationMs + 300))) {
      cleanupAndFinish();
      return;
    }
    raf = requestAnimationFrame(pump);
  };

  const startClock = () => {
    wallStart = performance.now();
    lastAudioProgressAt = wallStart;
    o.onState('playing');
    raf = requestAnimationFrame(pump);
  };

  if (useAudioClock && audio) {
    // The audio element both plays sound and provides the clock. Wait for it
    // to be seekable, then play; a blocked autoplay() leaves the wall clock
    // taking over after the stall window.
    audio.currentTime = 0;
    try {
      await audio.play();
    } catch {
      /* autoplay policy — the wall clock takes over */
    }
    startClock();
  } else {
    startClock();
  }

  return {
    info: {
      codec: demuxed.codec,
      tier: decoder.isWasm ? 'wasm' : 'webcodecs',
      samples: demuxed.samples.length,
    },
    destroy() {
      stopped = true;
      cancelAnimationFrame(raf);
      abort.abort();
      dropPending();
      if (audio && !audio.paused) audio.pause();
      decoder.close();
    },
  };
}
