<script lang="ts">
  import { onMount } from 'svelte';
  import { getP2pStatus, getP2pBindings, type P2pBindingMirror } from '$lib/api';
  import { apiRequestBlob } from '$lib/api/client';
  import SettingsCard from '$lib/components/SettingsCard.svelte';
  import P2pBindingCard from './P2pBindingCard.svelte';
  import { t } from '$lib/i18n';

  let loading = $state(true);
  let error = $state('');
  let online = $state(false);
  let mirror = $state<P2pBindingMirror | null>(null);
  let exporting = $state(false);

  async function exportDiagnostics() {
    if (exporting) return;
    exporting = true;
    try {
      const blob = await apiRequestBlob('/diagnostics/bundle', {
        credentials: 'same-origin',
      });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `mibee-nvr-diag-${new Date().toISOString().slice(0, 10)}.zip`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } finally {
      exporting = false;
    }
  }

  async function refreshStatus() {
    try {
      const [st, bm] = await Promise.all([getP2pStatus(), getP2pBindings()]);
      online = st.online;
      mirror = bm;
    } catch {
      online = false;
    }
  }

  onMount(() => {
    void refreshStatus().finally(() => {
      loading = false;
    });
    const timer = setInterval(() => void refreshStatus(), 15000);
    return () => clearInterval(timer);
  });
</script>
{#if loading}
  <div class="animate-pulse space-y-3">
    <div class="h-8 th-bg-secondary rounded"></div>
    <div class="h-32 th-bg-secondary rounded"></div>
  </div>
{:else if error}
  <div class="p-4 rounded-lg bg-red-500/10 text-red-500 text-sm">{error}</div>
{:else}
  <!-- 绑定状态与名额 + 二维码（已绑定隐藏、解绑恢复、过期自动刷新） -->
  <P2pBindingCard />

  <!-- 仅展示连接状态与每个本地账号的绑定名额；NVR 不对服务器做配置/授权操作 -->
  <SettingsCard title={t('settings.p2p.statusTitle')} defaultOpen>
    <div class="flex items-center gap-2 text-sm">
      <span
        class="inline-block w-2 h-2 rounded-full {online ? 'bg-green-500' : 'bg-gray-400'}"
      ></span>
      <span class="th-text-primary"
        >{online ? t('settings.p2p.online') : t('settings.p2p.offline')}</span
      >
    </div>
    {#if mirror}
      <div class="mt-3 text-xs th-text-secondary">
        {t('settings.p2p.bindingSummary', {
          bound: mirror.bound_count,
          quota: mirror.quota,
        })}
      </div>
      {#each mirror.bindings as entry (entry.nvr_local_account)}
        <div
          data-p2p-binding-row
          class="mt-2 flex items-center justify-between rounded border th-border px-3 py-2 text-xs"
        >
          <span class="th-text-primary">{entry.nvr_local_account}</span>
          <span class="th-text-secondary">{t('settings.p2p.bound')}</span>
        </div>
      {/each}
      {#if mirror.bindings.length === 0}
        <div class="mt-2 text-xs th-text-secondary">{t('settings.p2p.bindEmpty')}</div>
      {/if}
      <div class="mt-4 border-t th-border pt-3">
        <button
          type="button"
          data-p2p-diag-export
          disabled={exporting}
          onclick={exportDiagnostics}
          class="rounded border th-border px-3 py-1.5 text-xs th-text-primary hover:th-bg-secondary disabled:opacity-50"
        >
          {t('settings.p2p.diagExport')}
        </button>
      </div>
    {/if}
  </SettingsCard>
{/if}
