<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { ScrollText, RefreshCw, Download } from 'lucide-svelte';
  import { listAudit, auditCsvUrl, type AuditEntry, type AuditQuery } from '$lib/api';
  import { formatDate } from '$lib/format';

  let entries = $state<AuditEntry[]>([]);
  let loading = $state(true);

  let actor = $state('');
  let action = $state('');
  let result = $state('');
  let source = $state<'all' | 'http' | 'audio'>('all');
  let limit = $state(500);

  function query(): AuditQuery {
    return {
      source,
      actor: actor.trim() || undefined,
      action: action.trim() || undefined,
      result: result || undefined,
      limit,
    };
  }

  async function load() {
    loading = true;
    try {
      const res = await listAudit(query());
      entries = res.entries ?? [];
    } catch (e) {
      showToast(String(e), 'error');
    } finally {
      loading = false;
    }
  }

  onMount(() => void load());

  const resultBadge: Record<string, string> = {
    success: 'text-green-500',
    denied: 'text-red-500 font-semibold',
    error: 'text-amber-500',
  };
</script>

<div class="card p-4 border th-border mb-4">
  <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
    <ScrollText size={16} class="text-accent" />
    {t('audit.title')}
  </h3>
  <p class="text-xs th-text-muted mt-1">{t('audit.hint')}</p>

  <div class="mt-3 flex flex-wrap items-end gap-2 text-sm">
    <label class="flex flex-col gap-1">
      <span class="text-xs th-text-muted">{t('audit.actor')}</span>
      <input class="input input-sm w-36" placeholder={t('audit.any')} bind:value={actor} />
    </label>
    <label class="flex flex-col gap-1">
      <span class="text-xs th-text-muted">{t('audit.action')}</span>
      <input class="input input-sm w-28" placeholder="POST/PUT/…" bind:value={action} />
    </label>
    <label class="flex flex-col gap-1">
      <span class="text-xs th-text-muted">{t('audit.source')}</span>
      <select class="select select-sm" bind:value={source}>
        <option value="all">{t('audit.sourceAll')}</option>
        <option value="http">{t('audit.sourceHttp')}</option>
        <option value="audio">{t('audit.sourceAudio')}</option>
      </select>
    </label>
    <label class="flex flex-col gap-1">
      <span class="text-xs th-text-muted">{t('audit.result')}</span>
      <select class="select select-sm" bind:value={result}>
        <option value="">{t('audit.any')}</option>
        <option value="success">{t('audit.resultSuccess')}</option>
        <option value="denied">{t('audit.resultDenied')}</option>
        <option value="error">{t('audit.resultError')}</option>
      </select>
    </label>
    <label class="flex flex-col gap-1">
      <span class="text-xs th-text-muted">{t('audit.limit')}</span>
      <select class="select select-sm" bind:value={limit}>
        <option value={100}>100</option>
        <option value={500}>500</option>
        <option value={2000}>2000</option>
      </select>
    </label>
    <button class="btn btn-sm btn-primary" onclick={() => void load()} disabled={loading}>
      <RefreshCw size={14} /> {t('audit.refresh')}
    </button>
    <a class="btn btn-sm" href={auditCsvUrl(query())} download>
      <Download size={14} /> {t('audit.exportCsv')}
    </a>
  </div>

  {#if loading}
    <p class="text-sm th-text-muted mt-3">{t('common.loading')}</p>
  {:else if entries.length === 0}
    <p class="text-sm th-text-muted mt-3">{t('audit.empty')}</p>
  {:else}
    <div class="mt-3 overflow-x-auto max-h-[28rem] overflow-y-auto">
      <table class="w-full text-sm">
        <thead>
          <tr class="text-left text-xs th-text-muted border-b th-border">
            <th class="py-2 pr-4 whitespace-nowrap">{t('audit.time')}</th>
            <th class="py-2 pr-4">{t('audit.source')}</th>
            <th class="py-2 pr-4">{t('audit.actor')}</th>
            <th class="py-2 pr-4">{t('audit.roleLabel')}</th>
            <th class="py-2 pr-4">{t('audit.action')}</th>
            <th class="py-2 pr-4">{t('audit.target')}</th>
            <th class="py-2 pr-4">{t('audit.result')}</th>
            <th class="py-2">{t('audit.ip')}</th>
          </tr>
        </thead>
        <tbody>
          {#each entries as e, idx (e.id ?? `audio-${e.ts}-${idx}`)}
            <tr class="border-b th-border last:border-0 {e.result === 'denied' ? 'bg-red-500/5' : ''}">
              <td class="py-1.5 pr-4 whitespace-nowrap text-xs th-text-muted">{formatDate(e.ts)}</td>
              <td class="py-1.5 pr-4 text-xs {e.source === 'audio' ? 'text-accent' : 'th-text-muted'}">
                {e.source === 'audio' ? t('audit.sourceAudio') : t('audit.sourceHttp')}
              </td>
              <td class="py-1.5 pr-4">{e.actor}</td>
              <td class="py-1.5 pr-4 text-xs th-text-muted">{e.role}</td>
              <td class="py-1.5 pr-4 font-mono text-xs">{e.action}</td>
              <td class="py-1.5 pr-4 font-mono text-xs max-w-[16rem] truncate" title={e.target}>{e.target}</td>
              <td class="py-1.5 pr-4 {resultBadge[e.result] ?? ''}">{e.result}</td>
              <td class="py-1.5 text-xs th-text-muted">{e.ip}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    <p class="text-xs th-text-muted mt-2">{t('audit.showing', { count: entries.length })}</p>
  {/if}
</div>
