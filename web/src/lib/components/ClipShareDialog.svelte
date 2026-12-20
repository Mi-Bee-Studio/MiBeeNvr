<script lang="ts">
  import { t } from '$lib/i18n';
  import { Scissors, Copy, Check, X } from 'lucide-svelte';
  import { showToast } from '$lib/toast.svelte';
  import { createClip, createClipRange, getClip, shareClip, type ClipInfo } from '$lib/api';
  import { enforceMinLength, percentOf, rangeFromDrag, timeAtRatio } from '$lib/clip-range';
  import QrCode from '$lib/components/QrCode.svelte';

  let { recordingId, durationSec, open, onclose, wallRange = null }: {
    recordingId: string;
    durationSec: number;
    open: boolean;
    onclose: () => void;
    /** Cross-recording selection from the playback timeline (#1290). */
    wallRange?: { cameraId: string; startISO: string; endISO: string } | null;
  } = $props();

  let startSec = $state(0);
  let endSec = $state(30);
  let clip = $state<ClipInfo | null>(null);
  let link = $state('');
  let busy = $state(false);
  let copied = $state(false);
  let showQR = $state(false);
  // Failure text shown INSIDE the dialog — toasts vanish and the generation
  // failure (e.g. a range past the real media) used to leave the dialog
  // looking untouched with no clue what went wrong.
  let dialogError = $state('');
  let barEl = $state<HTMLDivElement | null>(null);
  let dragAnchor: number | null = $state(null);

  function ratioAt(e: PointerEvent): number {
    if (!barEl) return 0;
    const rect = barEl.getBoundingClientRect();
    if (rect.width <= 0) return 0;
    return (e.clientX - rect.left) / rect.width;
  }

  function onRangeDown(e: PointerEvent) {
    if (!barEl || durationSec <= 0) return;
    e.preventDefault();
    try {
      barEl.setPointerCapture?.(e.pointerId);
    } catch {
      /* synthetic or already-released pointer: dragging still works */
    }
    dragAnchor = timeAtRatio(ratioAt(e), durationSec);
    const r = rangeFromDrag(dragAnchor, dragAnchor, durationSec);
    startSec = r.start;
    endSec = r.end;
  }

  function onRangeMove(e: PointerEvent) {
    if (dragAnchor == null || durationSec <= 0) return;
    const r = rangeFromDrag(dragAnchor, timeAtRatio(ratioAt(e), durationSec), durationSec);
    startSec = r.start;
    endSec = r.end;
  }

  function onRangeUp(e: PointerEvent) {
    if (dragAnchor == null) return;
    dragAnchor = null;
    const r = enforceMinLength({ start: startSec, end: endSec }, durationSec);
    startSec = r.start;
    endSec = r.end;
    try {
      barEl?.releasePointerCapture?.(e.pointerId);
    } catch {
      /* pointer capture may already be gone */
    }
  }

  async function generate() {
    const max = Math.floor(durationSec || 0);
    const start = Math.max(0, Math.min(startSec, max));
    const end = Math.min(max, endSec);
    if (end <= start) {
      showToast(t('clip.badRange'), 'error');
      return;
    }
    busy = true;
    link = '';
    copied = false;
    showQR = false;
    dialogError = '';
    try {
      const res = wallRange
        ? await createClipRange(wallRange.cameraId, wallRange.startISO, wallRange.endISO)
        : await createClip(recordingId, Math.round(start * 1000), Math.round(end * 1000));
      const deadline = Date.now() + 60_000;
      while (Date.now() < deadline) {
        clip = await getClip(res.clip_id);
        if (clip.status === 'done' || clip.status === 'failed') break;
        await new Promise((r) => setTimeout(r, 700));
      }
      if (clip?.status !== 'done') {
        dialogError = clip?.error || t('clip.failed');
        showToast(dialogError, 'error');
        return;
      }
      const shared = await shareClip(clip.id, 24 * 3600, 0);
      link = new URL(shared.url, window.location.origin).toString();
      showToast(t('clip.ready'), 'success');
    } catch (e) {
      dialogError = String(e);
      showToast(dialogError, 'error');
    } finally {
      busy = false;
    }
  }

  async function copy() {
    await navigator.clipboard.writeText(link);
    copied = true;
  }
</script>

{#if open}
  <div class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4" role="dialog" aria-modal="true">
    <div class="card border th-border p-5 max-w-lg w-full space-y-3">
      <div class="flex items-center justify-between">
        <h3 class="text-base font-semibold flex items-center gap-2"><Scissors size={16} class="text-accent" /> {t('clip.title')}</h3>
        <button class="btn btn-ghost btn-sm" onclick={onclose} aria-label={t('common.close')}><X size={16} /></button>
      </div>
      {#if wallRange}
        <p class="text-xs th-text-muted">{t('clip.wallRange', { from: wallRange.startISO, to: wallRange.endISO })}</p>
      {:else}
      <div class="grid grid-cols-2 gap-3 text-sm">
        <label>
          <span class="th-text-muted text-xs">{t('clip.start')} (s)</span>
          <input class="input" type="number" min="0" max={durationSec} bind:value={startSec} />
        </label>
        <label>
          <span class="th-text-muted text-xs">{t('clip.end')} (s)</span>
          <input class="input" type="number" min="0" max={durationSec} bind:value={endSec} />
        </label>
      </div>
      <!-- Timeline drag selection (#1278): drag to pick the range; the number
           inputs stay as the precise/accessible fallback. -->
      <div
        bind:this={barEl}
        data-clip-range
        class="relative h-9 rounded-lg border th-border th-bg-secondary select-none"
        style="touch-action: none; cursor: crosshair;"
        role="slider"
        aria-label={t('clip.dragHint')}
        aria-valuemin={0}
        aria-valuemax={Math.floor(durationSec)}
        aria-valuenow={Math.round(startSec)}
        tabindex="0"
        onpointerdown={onRangeDown}
        onpointermove={onRangeMove}
        onpointerup={onRangeUp}
        onpointercancel={onRangeUp}
      >
        <div
          class="absolute inset-y-0 bg-accent/30"
          style="left: {percentOf(startSec, durationSec)}%; width: {Math.max(0, percentOf(endSec, durationSec) - percentOf(startSec, durationSec))}%"
        ></div>
        <div class="absolute inset-y-0 w-0.5 bg-accent" style="left: {percentOf(startSec, durationSec)}%"></div>
        <div class="absolute inset-y-0 w-0.5 bg-accent" style="left: {percentOf(endSec, durationSec)}%"></div>
        <span class="absolute left-1 top-1/2 -translate-y-1/2 text-[10px] th-text-muted">0s</span>
        <span class="absolute right-1 top-1/2 -translate-y-1/2 text-[10px] th-text-muted">{Math.floor(durationSec)}s</span>
      </div>
      <p class="text-xs th-text-muted">{t('clip.dragHint')}</p>
      <p class="text-xs th-text-muted">{t('clip.hint')}</p>
      {/if}
      <div class="flex items-center gap-2">
        <button class="btn btn-primary btn-sm" onclick={generate} disabled={busy}>
          {busy ? t('clip.working') : t('clip.generate')}
        </button>
        {#if clip?.status === 'done'}
          <span class="text-xs th-text-muted">{t('clip.result', { size: (clip.size_bytes / 1048576).toFixed(1), dur: (clip.duration_ms / 1000).toFixed(1) })}</span>
        {/if}
      </div>
      {#if dialogError}
        <p class="text-xs th-color-danger" role="alert">{dialogError}</p>
      {/if}
      {#if link}
        <div class="flex items-center gap-2">
          <input class="input flex-1 text-xs" readonly value={link} />
          <button class="btn btn-sm" onclick={copy}>{#if copied}<Check size={14} />{:else}<Copy size={14} />{/if}</button>
          <!-- Face-to-face share: scan the same short link on a phone. -->
          <button class="btn btn-ghost btn-sm" onclick={() => (showQR = !showQR)} aria-label={t('clip.showQR')}>
            {t('clip.showQR')}
          </button>
        </div>
        {#if showQR}
          <div class="flex justify-center py-1">
            <QrCode value={link} size={160} label={t('clip.qrLabel')} />
          </div>
        {/if}
        <p class="text-xs th-text-muted">{t('clip.expiry')}</p>
      {/if}
    </div>
  </div>
{/if}
