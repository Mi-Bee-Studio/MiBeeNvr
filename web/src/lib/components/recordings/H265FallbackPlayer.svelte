<script lang="ts">
  // Decode-fallback player for H.265 recordings on browsers without MSE-HEVC
  // (#1399 回放兼容线): fetches the MP4, demuxes it, and decodes through the
  // shared webcodecs-player Decoder (WebCodecs first, WASM libde265 fallback)
  // into a canvas. Audio (when the file has a track) plays through a hidden
  // <audio> element with the same URL and doubles as the playback clock.
  // v1 limitation: sequential playback, no seeking (see file-player.ts).
  import { onMount, onDestroy } from 'svelte';
  import { Loader2 } from 'lucide-svelte';
  import { startFilePlayback, FileTooLargeError } from '$lib/playback/file-player';
  import type { FilePlayer } from '$lib/playback/file-player';

  let {
    url,
    onended,
    onerror,
  }: {
    url: string;
    onended: () => void;
    onerror: (message: string) => void;
  } = $props();

  let canvas = $state<HTMLCanvasElement | null>(null);
  let audioEl = $state<HTMLAudioElement | null>(null);
  let loading = $state(true);
  let player: FilePlayer | null = null;

  onMount(async () => {
    try {
      player = await startFilePlayback({
        url,
        canvas: canvas!,
        audio: audioEl,
        onState: (s) => {
          if (s === 'loading') {
            loading = true;
            return;
          }
          loading = false;
          if (s === 'ended') onended();
        },
        onError: (m) => {
          teardown();
          onerror(m);
        },
      });
    } catch (e) {
      const msg =
        e instanceof FileTooLargeError
          ? 'recording too large for in-browser decode'
          : e instanceof Error
            ? e.message
            : 'decode failed';
      onerror(msg);
    }
  });

  function teardown() {
    player?.destroy();
    player = null;
  }
  onDestroy(teardown);
</script>

<div class="relative w-full h-full bg-black flex items-center justify-center">
  <canvas bind:this={canvas} class="max-w-full max-h-[80vh]"> </canvas>
  {#if loading}
    <div class="absolute inset-0 flex items-center justify-center">
      <Loader2 size={28} class="animate-spin text-white/70" />
    </div>
  {/if}
  <audio bind:this={audioEl} src={url} class="hidden"></audio>
</div>
