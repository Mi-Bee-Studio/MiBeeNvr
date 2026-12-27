<script lang="ts">
  // 远程服务排查图（#96）：NVR↔云端心跳折线 + 每本地账号连接申请/质量。
  // 仅在存在绑定时展示——零绑定即无长连，图表无意义。
  import { onMount } from 'svelte';
  import { getP2pMetrics, type P2pMetricsResponse } from '$lib/api';
  import { t } from '$lib/i18n';

  let data = $state<P2pMetricsResponse | null>(null);

  async function refresh() {
    try {
      data = await getP2pMetrics(24);
    } catch {
      /* keep last sample on transient failure */
    }
  }

  onMount(() => {
    void refresh();
    const timer = setInterval(() => void refresh(), 15000);
    return () => clearInterval(timer);
  });

  const points = $derived.by(() => {
    const hb = data?.heartbeat ?? [];
    if (hb.length < 2) return '';
    const w = 560;
    const h = 64;
    const min = Math.min(...hb.map((s) => s.at));
    const max = Math.max(...hb.map((s) => s.at));
    const span = Math.max(1, max - min);
    return hb
      .map((s) => {
        const x = ((s.at - min) / span) * w;
        const y = s.heartbeat_ok ? 12 : 52;
        return `${x.toFixed(1)},${y}`;
      })
      .join(' ');
  });
</script>

{#if data && data.bound > 0}
  <div class="card p-4 space-y-3" data-p2p-health-charts>
    <h3 class="text-sm font-semibold th-text-primary">{t('dashboard.p2pHeartbeatTitle')}</h3>
    <svg data-p2p-heartbeat-chart viewBox="0 0 560 64" class="w-full h-16" role="img" aria-label="heartbeat">
      <line x1="0" y1="12" x2="560" y2="12" stroke="currentColor" stroke-opacity="0.12" />
      <line x1="0" y1="52" x2="560" y2="52" stroke="currentColor" stroke-opacity="0.12" />
      {#if points}
        <polyline fill="none" stroke="#00B368" stroke-width="2" points={points} />
      {/if}
    </svg>
    <div class="border-t th-border pt-3">
      <h4 class="text-xs font-semibold th-text-secondary mb-2">
        {t('dashboard.p2pAccountTitle')}
      </h4>
      {#each data.accounts.filter((a) => a.app_account) as acc (acc.nvr_account)}
        <div
          data-p2p-account-row
          class="flex flex-wrap items-center justify-between gap-2 py-1.5 text-xs th-text-primary"
        >
          <span class="font-medium">{acc.nvr_account}</span>
          <span class="th-text-secondary">
            {t('dashboard.p2pConnectStats', {
              requests: acc.connect_requests,
              success: acc.connect_success,
              rejected: acc.connect_rejected,
            })}
          </span>
          {#if acc.last_rtt_ms}
            <span class="th-text-secondary">{acc.last_rtt_ms} ms · {acc.last_mode ?? ''}</span>
          {/if}
        </div>
      {/each}
    </div>
  </div>
{:else if data}
  <div class="card p-4 text-xs th-text-secondary" data-p2p-no-binding>
    {t('settings.p2p.noBinding')}
  </div>
{/if}
