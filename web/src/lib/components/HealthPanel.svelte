<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { cameraStatusKey, cameraStatusTone, resourceTierKey } from '$lib/resource-labels';
  import { Activity } from 'lucide-svelte';
  import { getSystemHealthPanel, type SystemHealthPanel } from '$lib/api';
  import { rumEnabled, setRumEnabled } from '$lib/rum';

  let panel = $state<SystemHealthPanel | null>(null);
  let enabled = $state(true);

  onMount(async () => {
    enabled = rumEnabled();
    try {
      panel = await getSystemHealthPanel();
    } catch {
      panel = null;
    }
  });

  function gb(bytes: number): string {
    return (bytes / (1024 * 1024 * 1024)).toFixed(1);
  }

  function toggleRum() {
    enabled = !enabled;
    setRumEnabled(enabled);
  }
</script>

{#if panel}
  {@const tierKey = resourceTierKey(panel.tier)}
  <div class="card p-4 border th-border mb-6">
    <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
      <Activity size={16} class="text-accent" />
      {t('health.panel.title')}
    </h3>
    <div class="grid grid-cols-2 sm:grid-cols-4 gap-3 mt-3 text-sm">
      <div>
        <div class="th-text-muted text-xs">{t('health.panel.tier')}</div>
        <div class="font-semibold">{tierKey ? t(tierKey) : panel.tier}</div>
      </div>
      <div>
        <div class="th-text-muted text-xs">{t('health.panel.process')}</div>
        <div class="font-semibold">{Math.round(panel.rss_bytes / 1048576)} MB · {panel.goroutines}</div>
      </div>
      <div>
        <div class="th-text-muted text-xs">{t('health.panel.disk')}</div>
        <div class="font-semibold">{gb(panel.disk_free_bytes)} / {gb(panel.disk_total_bytes)} GB</div>
      </div>
      <div>
        <div class="th-text-muted text-xs">{t('health.panel.cameras')}</div>
        <div class="flex flex-wrap items-center gap-1.5 font-semibold">
          <span>{panel.cameras_total}</span>
          {#each Object.entries(panel.cameras_by_status) as [status, count] (status)}
            {@const statusKey = cameraStatusKey(status)}
            <span class="badge badge-{cameraStatusTone(status)}">{statusKey ? t(statusKey) : status} {count}</span>
          {/each}
        </div>
      </div>
    </div>
    <div class="flex items-center justify-between mt-3 gap-3">
      <div class="text-xs th-text-muted">
        {t('health.panel.rum')}: {panel.rum_total}{panel.rum_avg_ms?.['first_frame:webrtc'] ? ` · ~${Math.round(panel.rum_avg_ms['first_frame:webrtc'])} ms` : ''}
      </div>
      <label class="flex items-center gap-2 text-xs cursor-pointer">
        <input type="checkbox" checked={enabled} onchange={toggleRum} />
        {t('health.panel.rumToggle')}
      </label>
    </div>
    <p class="text-xs th-text-muted mt-1">{t('health.panel.rumHint')}</p>
  </div>
{:else}
  <div class="card p-4 border th-border mb-6 text-sm th-text-muted">{t('health.panel.unavailable')}</div>
{/if}
