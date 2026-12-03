<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { Cpu } from 'lucide-svelte';
  import { getSystemResources, type ResourceReport } from '$lib/api';

  let report = $state<ResourceReport | null>(null);
  let failed = $state(false);

  onMount(async () => {
    try {
      report = await getSystemResources();
    } catch {
      failed = true;
    }
  });

  function mb(bytes: number): string {
    return Math.round(bytes / (1024 * 1024)) + ' MB';
  }
</script>

{#if report}
  <div class="card p-4 border th-border mb-6">
    <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
      <Cpu size={16} class="text-accent" />
      {t('resources.title')}
    </h3>
    <div class="grid grid-cols-2 sm:grid-cols-4 gap-3 mt-3 text-sm">
      <div>
        <div class="th-text-muted text-xs">{t('resources.tier')}</div>
        <div class="font-semibold th-text-primary">{report.tier} · {report.source}</div>
      </div>
      <div>
        <div class="th-text-muted text-xs">{t('resources.sqlite')}</div>
        <div class="font-semibold th-text-primary">{report.budget.sqlite_cache_mb} MB</div>
      </div>
      <div>
        <div class="th-text-muted text-xs">{t('resources.readPool')}</div>
        <div class="font-semibold th-text-primary">{report.budget.read_pool}</div>
      </div>
      <div>
        <div class="th-text-muted text-xs">{t('resources.mergeBuffer')}</div>
        <div class="font-semibold th-text-primary">{mb(report.budget.merge_buffer_bytes)}</div>
      </div>
    </div>
  </div>
{:else if failed}
  <div class="card p-4 border th-border mb-6 text-sm th-text-muted">{t('resources.unavailable')}</div>
{/if}
