<script lang="ts">
  import { t } from '$lib/i18n';
  import { Scissors, Copy, Check, X } from 'lucide-svelte';
  import { showToast } from '$lib/toast.svelte';
  import { createClip, getClip, shareClip, type ClipInfo } from '$lib/api';

  let { recordingId, durationSec, open, onclose }: {
    recordingId: string;
    durationSec: number;
    open: boolean;
    onclose: () => void;
  } = $props();

  let startSec = $state(0);
  let endSec = $state(30);
  let clip = $state<ClipInfo | null>(null);
  let link = $state('');
  let busy = $state(false);
  let copied = $state(false);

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
    try {
      const res = await createClip(recordingId, Math.round(start * 1000), Math.round(end * 1000));
      const deadline = Date.now() + 60_000;
      while (Date.now() < deadline) {
        clip = await getClip(res.clip_id);
        if (clip.status === 'done' || clip.status === 'failed') break;
        await new Promise((r) => setTimeout(r, 700));
      }
      if (clip?.status !== 'done') {
        showToast(clip?.error || t('clip.failed'), 'error');
        return;
      }
      const shared = await shareClip(clip.id, 24 * 3600, 0);
      link = new URL(shared.url, window.location.origin).toString();
      showToast(t('clip.ready'), 'success');
    } catch (e) {
      showToast(String(e), 'error');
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
      <p class="text-xs th-text-muted">{t('clip.hint')}</p>
      <div class="flex items-center gap-2">
        <button class="btn btn-primary btn-sm" onclick={generate} disabled={busy}>
          {busy ? t('clip.working') : t('clip.generate')}
        </button>
        {#if clip?.status === 'done'}
          <span class="text-xs th-text-muted">{t('clip.result', { size: (clip.size_bytes / 1048576).toFixed(1), dur: (clip.duration_ms / 1000).toFixed(1) })}</span>
        {/if}
      </div>
      {#if link}
        <div class="flex items-center gap-2">
          <input class="input flex-1 text-xs" readonly value={link} />
          <button class="btn btn-sm" onclick={copy}>{#if copied}<Check size={14} />{:else}<Copy size={14} />{/if}</button>
        </div>
        <p class="text-xs th-text-muted">{t('clip.expiry')}</p>
      {/if}
    </div>
  </div>
{/if}
