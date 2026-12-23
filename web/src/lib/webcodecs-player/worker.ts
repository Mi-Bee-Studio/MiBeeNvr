/**
 * Web Worker for video decoding (WebCodecs + WASM H.265 fallback).
 *
 * Runs the decoder off the main thread to avoid blocking UI.
 * Receives codec info and NALUs via postMessage, sends decoded frames back.
 *
 * Message protocol (main → worker):
 *   { type: 'codec-info', data: { codec, profile, level, sps, pps, vps? } }
 *   { type: 'video-frame', data: { pts, isKeyframe, nalus } }
 *   { type: 'reset' }
 *   { type: 'close' }
 *
 * Message protocol (worker → main):
 *   { type: 'frame', data: VideoFrame }        — frame for rendering (transferable if GPU-backed)
 *   { type: 'wasm-frame', data: {rgba,width,height,pts} } — raw RGBA frame (HTTP, no VideoFrame)
 *   { type: 'error', error: string }            — error notification
 *
 * NOTE: WASM-decoded frames are CPU-backed (synthetic VideoFrame from RGBA).
 * These cannot be transferred — postMessage falls back to structured clone.
 * The worker does NOT close the frame after posting; main thread owns it.
 */

// ─── Inline imports (bundled by Vite) ────────────────────────────────────

import { Decoder } from './decoder';

// ─── Decoder state ─────────────────────────────────────────────────────────

let decoder: any = null;
let pendingFrames: { frame: any }[] = [];
let isMjpegMode = false;
// Set by the main thread when it can render packed I420 with WebGL2.
let preferYuv = false;
// Wall low-power mode: only intra frames are decoded. Re-applied whenever a
// new decoder is created from codec-info.
let keyframeOnly = false;
// Minimum spacing between decoded keyframes in thumbnail mode.
let thumbnailIntervalMs = 0;

// ─── Message handler ──────────────────────────────────────────────────────

self.onmessage = (event: MessageEvent) => {
  const msg = event.data;

  switch (msg.type) {
    case 'codec-info':
      handleCodecInfo(msg.data);
      break;

    case 'video-frame':
      handleVideoFrame(msg.data);
      break;

    case 'reset':
      handleReset();
      break;

    case 'close':
      handleClose();
      break;

    case 'render-mode':
      preferYuv = !!msg.yuv;
      decoder?.setPreferI420?.(preferYuv);
      break;

    case 'keyframe-only':
      keyframeOnly = !!msg.on;
      decoder?.setKeyframeOnly?.(keyframeOnly);
      break;

    case 'thumbnail-interval':
      thumbnailIntervalMs = Number(msg.ms) || 0;
      decoder?.setThumbnailInterval?.(thumbnailIntervalMs);
      break;
  }
};

// ─── Handlers ────────────────────────────────────────────────────────────

async function handleCodecInfo(data: {
  codec: string;
  profile: number;
  level: number;
  sps: Uint8Array;
  pps: Uint8Array;
  vps?: Uint8Array;
}): Promise<void> {
  // Close existing decoder if any
  if (decoder) {
    decoder.close();
    decoder = null;
  }

  // MJPEG mode: no WebCodecs decoder needed. JPEG frames are decoded via
  // createImageBitmap in handleVideoFrame, bypassing the Decoder entirely.
  if (data.codec === 'mjpeg') {
    isMjpegMode = true;
    self.postMessage({ type: 'codec-ready' });
    return;
  }
  isMjpegMode = false;

  // Create new decoder
  decoder = new Decoder();
  decoder.setPreferI420?.(preferYuv);
  decoder.setKeyframeOnly?.(keyframeOnly);
  decoder.setThumbnailInterval?.(thumbnailIntervalMs);
  if (!decoder) {
    self.postMessage({ type: 'error', error: 'Failed to create decoder' });
    return;
  }

  // Set frame output callback — forward to main thread
  // Tracks whether frames are from WASM (CPU backed, not transferable)
  let isWasmMode = false;

  // WASM RGBA frame callback (HTTP, no VideoFrame) — forward raw pixels.
  decoder.onWasmFrame((frame: any) => {
    // Packed I420 keeps the transfer at 1.5 B/px and lets the main thread
    // convert on the GPU; RGBA remains the fallback (#1226).
    if (frame && frame.i420) {
      self.postMessage({ type: 'wasm-yuv', data: frame });
    } else {
      self.postMessage({ type: 'wasm-frame', data: frame });
    }
  });

  decoder.onFrame((frame: any) => {
    try {
      // GPU-backed VideoFrames (WebCodecs) can be transferred — zero-copy.
      // CPU-backed VideoFrames (WASM/RGBA) cannot be transferred — structured clone.
      if (isWasmMode) {
        // WASM frame: post without transfer list (structured clone copy)
        self.postMessage({ type: 'frame', data: frame });
        // Worker created the synthetic frame — close our reference after sending copy
        try {
          frame.close();
        } catch {
          /* already closed */
        }
      } else {
        // WebCodecs frame: transfer ownership (zero-copy)
        self.postMessage({ type: 'frame', data: frame }, [frame] as any);
      }
    } catch {
      // postMessage failed — frame still owned by worker, must close to prevent leak
      try {
        frame.close();
      } catch {
        /* already closed */
      }
      throw new Error('Failed to send frame to main thread');
    }
  });

  // Set error callback — forward to main thread
  decoder.onError((err: Error) => {
    self.postMessage({ type: 'error', error: err.message });
  });

  // Set backpressure callback — forward to main thread so ConnectionManager can skip frames
  decoder.onBackpressure((paused: boolean) => {
    self.postMessage({ type: 'backpressure', paused });
  });

  // Set stall callback — decoder is configured but produced no output for
  // DECODE_STALL_MS (e.g. long-GOP camera where P-frames keep arriving but no
  // keyframe ever reaches the decoder). Forward to main thread so the
  // ConnectionManager can reconnect (hoping to catch a keyframe on the fresh
  // stream) or demote to another protocol.
  decoder.onStall(() => {
    self.postMessage({ type: 'decode-stall' });
  });

  try {
    await decoder.configure({
      codec: data.codec as any,
      profile: data.profile,
      level: data.level,
      sps: data.sps,
      pps: data.pps,
      vps: data.vps,
    });
    isWasmMode = decoder.isWasm;
    self.postMessage({ type: 'codec-ready' });
  } catch (err: any) {
    self.postMessage({ type: 'error', error: err?.message || 'Codec configuration failed' });
  }
}

function handleVideoFrame(data: { pts: number; isKeyframe: boolean; nalus: Uint8Array[] }): void {
  // MJPEG mode: decode JPEG via createImageBitmap (no WebCodecs decoder needed).
  // nalus[0] contains the complete JPEG image bytes.
  if (isMjpegMode) {
    if (data.nalus.length === 0 || data.nalus[0].length === 0) return;
    const jpegData = data.nalus[0];
    createImageBitmap(new Blob([jpegData], { type: 'image/jpeg' }))
      .then((bitmap) => {
        self.postMessage({ type: 'frame', data: { bitmap, pts: data.pts } }, [bitmap] as any);
      })
      .catch(() => {
        // Corrupt JPEG — silently skip (common during camera reconnection)
      });
    return;
  }

  if (!decoder) return;

  try {
    decoder.decode(data.nalus, data.pts, data.isKeyframe);
  } catch (err: any) {
    self.postMessage({ type: 'error', error: err?.message || 'Decode failed' });
  }
}

function handleReset(): void {
  if (decoder) {
    decoder.reset();
  }
}

function handleClose(): void {
  isMjpegMode = false;
  if (decoder) {
    decoder.close();
    decoder = null;
  }
}
