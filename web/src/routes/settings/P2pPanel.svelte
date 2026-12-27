<script lang="ts">
  import { onMount } from 'svelte';
  import { getP2pStatus } from '$lib/api';
  import SettingsCard from '$lib/components/SettingsCard.svelte';
  import P2pBindingCard from './P2pBindingCard.svelte';
  import { t } from '$lib/i18n';

  let loading = $state(true);
  let error = $state('');
  let online = $state(false);

  async function refreshStatus() {
    try {
      online = (await getP2pStatus()).online;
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

  <!-- 仅展示连接状态：NVR 不对服务器做配置/授权操作，均由 App 反向喂入 -->
  <SettingsCard title={t('settings.p2p.statusTitle')} defaultOpen>
    <div class="flex items-center gap-2 text-sm">
      <span
        class="inline-block w-2 h-2 rounded-full {online ? 'bg-green-500' : 'bg-gray-400'}"
      ></span>
      <span class="th-text-primary"
        >{online ? t('settings.p2p.online') : t('settings.p2p.offline')}</span
      >
    </div>
  </SettingsCard>
{/if}
