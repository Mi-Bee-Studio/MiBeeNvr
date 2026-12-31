import { readFileSync } from 'node:fs';
import path from 'node:path';
import { afterEach, expect, it, vi } from 'vitest';
import { startFilePlayback } from './file-player';
import { demuxMp4Video } from './mp4-demux';

// Exercise the WebCodecs fallback with the real demuxer and Decoder in jsdom.
vi.mock('../webcodecs-player/wasm-h265-decoder', () => ({ WasmH265Decoder: class {} }));

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function play(name: string, failAt?: 'decode' | 'flush') {
  const bytes = readFileSync(path.resolve(__dirname, '__fixtures__', name));
  const data = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
  const { samples } = demuxMp4Video(data);
  const submitted: number[] = [];
  const displayed: number[] = [];
  const flush = vi.fn();
  vi.useFakeTimers();
  // A delayed animation tick makes the initial burst exceed the decoder queue.
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => setTimeout(cb, 250));
  vi.stubGlobal('cancelAnimationFrame', clearTimeout);
  vi.stubGlobal('fetch', async () => new Response(data));
  vi.stubGlobal(
    'EncodedVideoChunk',
    class {
      constructor(readonly init: EncodedVideoChunkInit) {}
    },
  );
  vi.stubGlobal(
    'VideoDecoder',
    class {
      decodeQueueSize = 0;
      private delayed: number[] = [];
      constructor(private init: VideoDecoderInit) {}
      configure() {}
      close() {}
      decode({ init }: { init: EncodedVideoChunkInit }) {
        if (failAt === 'decode') throw new Error('bad sample');
        submitted.push(init.timestamp);
        this.decodeQueueSize++;
        // A whole 500 ms lookahead can be offered before the queue drains.
        setTimeout(() => {
          this.decodeQueueSize--;
          this.delayed.push(init.timestamp);
          this.delayed.sort((a, b) => a - b);
          if (this.delayed.length > 2) this.output();
        }, 1);
      }
      private output() {
        this.init.output({ timestamp: this.delayed.shift(), close() {} } as VideoFrame);
      }
      async flush() {
        flush();
        if (failAt === 'flush') throw new Error('drain failed');
        while (this.decodeQueueSize) await new Promise((resolve) => setTimeout(resolve, 1));
        while (this.delayed.length) this.output();
      }
    },
  );

  const drawImage = (frame: VideoFrame) => displayed.push(frame.timestamp);
  const onError = vi.fn();
  const onState = vi.fn();
  const player = await startFilePlayback({
    url: name,
    canvas: { getContext: () => ({ drawImage }) } as unknown as HTMLCanvasElement,
    audio: null,
    onError,
    onState,
  });
  try {
    await vi.advanceTimersByTimeAsync(3000);
    return { samples, submitted, displayed, flush, onError, onState };
  } finally {
    player.destroy();
  }
}

it.each(['h264.mp4', 'hevc.mp4'])('feeds every %s sample and drains reordered frames at EOF', async (name) => {
  const { samples, submitted, displayed, flush, onError, onState } = await play(name);
  const timestamps = samples.map((sample) => sample.ptsMs * 90);
  expect(submitted).toEqual(timestamps);
  expect(flush).toHaveBeenCalledTimes(1);
  expect(displayed).toEqual(timestamps.toSorted((a, b) => a - b));
  expect(onState).toHaveBeenLastCalledWith('ended');
  expect(onError).not.toHaveBeenCalled();
});

it.each(['decode', 'flush'] as const)('reports %s failure once without signalling success', async (failAt) => {
  const { onError, onState } = await play('h264.mp4', failAt);
  expect(onError).toHaveBeenCalledTimes(1);
  expect(onError).toHaveBeenCalledWith(failAt === 'decode' ? 'decode error: bad sample' : 'decode error: drain failed');
  expect(onState).not.toHaveBeenCalledWith('ended');
});
