<script lang="ts">
  import { onMount } from 'svelte';
  import {
    getP2pBinding,
    getP2pBindingStatus,
    refreshP2pBindingQr,
    unbindP2pBinding,
    type P2pBindingEntry,
    type P2pBindingState,
  } from '$lib/api';
  import SettingsCard from '$lib/components/SettingsCard.svelte';
  import QrCode from '$lib/components/QrCode.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { bindingQrSecondsLeft, formatBindingCountdown } from '$lib/p2p-binding';

  let binding = $state<P2pBindingState | null>(null);
  let loading = $state(true);
  let loadError = $state('');
  let refreshing = $state(false);
  let unbinding = $state('');
  let confirmUnbind = $state<P2pBindingEntry | null>(null);
  let nowMs = $state(Date.now());
  let tickTimer: ReturnType<typeof setInterval> | undefined;
  let pollTimer: ReturnType<typeof setInterval> | undefined;

  const secondsLeft = $derived(bindingQrSecondsLeft(binding?.qr_expires_at, nowMs));
  const expired = $derived(!!binding && binding.qr_payload !== '' && secondsLeft <= 0);

  async function loadInitial() {
    loading = true;
    loadError = '';
    try {
      binding = await getP2pBinding();
      nowMs = Date.now();
    } catch (e) {
      loadError = e instanceof Error ? e.message : String(e);
    } finally {
      loading = false;
    }
  }

  async function refreshQr() {
    if (refreshing) return;
    refreshing = true;
    try {
      binding = await refreshP2pBindingQr();
      nowMs = Date.now();
    } catch (e) {
      showToast(e instanceof Error ? e.message : t('settings.p2p.bindRefreshFailed'), 'error');
    } finally {
      refreshing = false;
    }
  }

  async function pollStatus() {
    if (!binding || loading || refreshing) return;
    try {
      const status = await getP2pBindingStatus();
      // Status endpoint carries no QR: keep the currently displayed QR/expiry.
      binding = {
        ...status,
        qr_payload: binding.qr_payload,
        qr_expires_at: binding.qr_expires_at,
      };
    } catch {
      /* transient poll failure: keep previous state */
    }
  }

  function askUnbind(entry: P2pBindingEntry) {
    if (unbinding) return;
    confirmUnbind = entry;
  }

  async function doUnbind() {
    const entry = confirmUnbind;
    if (!entry || unbinding) return;
    unbinding = entry.nvr_local_account;
    try {
      await unbindP2pBinding(entry.nvr_local_account);
      confirmUnbind = null;
      showToast(t('settings.p2p.bindUnbindDone'), 'success');
      await pollStatus();
    } catch (e) {
      showToast(e instanceof Error ? e.message : t('settings.p2p.bindUnbindFailed'), 'error');
    } finally {
      unbinding = '';
    }
  }

  onMount(() => {
    void loadInitial();
    tickTimer = setInterval(() => {
      nowMs = Date.now();
    }, 1000);
    pollTimer = setInterval(() => {
      void pollStatus();
    }, 6000);
    return () => {
      if (tickTimer) clearInterval(tickTimer);
      if (pollTimer) clearInterval(pollTimer);
    };
  });
</script>

<SettingsCard title={t('settings.p2p.bindTitle')} defaultOpen>
  {#if loading}
    <div class="animate-pulse space-y-3">
      <div class="h-6 th-bg-secondary rounded w-48"></div>
      <div class="h-44 th-bg-secondary rounded"></div>
    </div>
  {:else if loadError || !binding}
    <div class="space-y-3">
      <div class="p-4 rounded-lg bg-red-500/10 text-red-500 text-sm">
        {loadError || t('settings.p2p.bindLoadFailed')}
      </div>
      <button type="button" class="bind-retry-btn" onclick={() => void loadInitial()}>
        {t('common.retry')}
      </button>
    </div>
  {:else}
    <div class="bind-layout">
      <div class="bind-qr-panel">
        <div class="bind-qr-frame">
          <QrCode value={binding.qr_payload} size={208} label={t('settings.p2p.bindQrLabel')} />
          {#if expired}
            <div class="bind-qr-expired">
              <p>{t('settings.p2p.bindQrExpired')}</p>
              <button type="button" onclick={() => void refreshQr()} disabled={refreshing}>
                {t('settings.p2p.bindQrRefresh')}
              </button>
            </div>
          {/if}
        </div>
        <div class="bind-account-chip">
          <span>
            {t('settings.p2p.bindLocalAccount')}:
            <strong class="th-text-primary">{binding.nvr_account}</strong>
          </span>
          <span class="bind-badge">{t('settings.p2p.bindAdminBadge')}</span>
        </div>
        <div class="bind-expiry">
          {#if expired}
            <span class="text-red-500">{t('settings.p2p.bindQrExpired')}</span>
          {:else}
            <span>{t('settings.p2p.bindQrExpiresIn', { time: formatBindingCountdown(secondsLeft) })}</span>
            <button
              type="button"
              class="bind-link-btn"
              onclick={() => void refreshQr()}
              disabled={refreshing}
            >
              {t('settings.p2p.bindQrRefresh')}
            </button>
          {/if}
        </div>
      </div>

      <div class="bind-info-panel">
        <ol class="bind-steps">
          <li>{t('settings.p2p.bindStep1')}</li>
          <li>{t('settings.p2p.bindStep2')}</li>
          <li>{t('settings.p2p.bindStep3')}</li>
        </ol>
        <div class="bind-summary">
          <span class="bind-quota th-text-primary">
            {t('settings.p2p.bindQuota', { used: binding.bound_count, quota: binding.quota })}
          </span>
          {#if !binding.enrolled}
            <span class="bind-offline">{t('settings.p2p.bindFirstHint')}</span>
          {:else if !binding.platform_ok && binding.platform_error}
            <span class="bind-offline">{t('settings.p2p.bindPlatformOffline')}</span>
          {/if}
        </div>
        {#if binding.bindings.length === 0}
          <p class="bind-empty th-text-secondary">{t('settings.p2p.bindEmpty')}</p>
        {:else}
          <ul class="bind-list">
            {#each binding.bindings as entry (entry.nvr_local_account)}
              <li class="bind-row">
                <div class="bind-row-main">
                  <div class="bind-row-account">
                    <span class="bind-row-label th-text-secondary">{t('settings.p2p.bindNvrAccountLabel')}</span>
                    <span class="bind-row-value th-text-primary">{entry.nvr_local_account}</span>
                  </div>
                  <div class="bind-row-account">
                    <span class="bind-row-label th-text-secondary">{t('settings.p2p.bindAccountLabel')}</span>
                    <span class="bind-row-value th-text-primary">{entry.app_account_id}</span>
                  </div>
                </div>
                <button
                  type="button"
                  class="bind-unbind-btn"
                  disabled={unbinding === entry.nvr_local_account}
                  onclick={() => askUnbind(entry)}
                >
                  {t('settings.p2p.bindUnbind')}
                </button>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</SettingsCard>

{#if confirmUnbind}
  <ConfirmDialog
    title={t('settings.p2p.bindUnbind')}
    message={t('settings.p2p.bindUnbindConfirm', { account: confirmUnbind.nvr_local_account })}
    variant="danger"
    loading={unbinding !== ''}
    confirmText={t('settings.p2p.bindUnbind')}
    onconfirm={() => void doUnbind()}
    oncancel={() => {
      if (!unbinding) confirmUnbind = null;
    }}
  />
{/if}

<style>
  .bind-layout {
    display: grid;
    grid-template-columns: minmax(220px, 280px) minmax(0, 1fr);
    gap: 1.25rem;
    align-items: start;
  }
  @media (max-width: 720px) {
    .bind-layout {
      grid-template-columns: minmax(0, 1fr);
    }
    .bind-qr-panel {
      align-items: center;
      text-align: center;
    }
  }
  .bind-qr-panel {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.625rem;
    min-width: 0;
  }
  .bind-qr-frame {
    position: relative;
    display: flex;
    justify-content: center;
    padding: 12px;
    border-radius: 1rem;
    background: #ffffff;
    border: 1px solid rgba(148, 163, 184, 0.35);
    box-shadow: 0 4px 14px rgba(15, 23, 42, 0.08);
  }
  .bind-qr-expired {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    padding: 1rem;
    border-radius: 1rem;
    background: rgba(255, 255, 255, 0.94);
    color: #b91c1c;
    font-size: 0.875rem;
    font-weight: 600;
    text-align: center;
  }
  .bind-qr-expired button {
    padding: 0.375rem 0.875rem;
    border-radius: 0.5rem;
    background: #2563eb;
    color: #ffffff;
    font-size: 0.8125rem;
    font-weight: 600;
  }
  .bind-account-chip {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 0.5rem;
    font-size: 0.8125rem;
    color: var(--text-secondary, #64748b);
  }
  .bind-badge {
    display: inline-flex;
    align-items: center;
    padding: 0.125rem 0.5rem;
    border-radius: 999px;
    font-size: 0.6875rem;
    font-weight: 700;
    color: #047857;
    background: rgba(16, 185, 129, 0.12);
    border: 1px solid rgba(16, 185, 129, 0.3);
  }
  .bind-expiry {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 0.5rem;
    font-size: 0.8125rem;
    color: var(--text-secondary, #64748b);
  }
  .bind-link-btn {
    font-size: 0.8125rem;
    font-weight: 600;
    color: #2563eb;
  }
  .bind-link-btn:disabled {
    opacity: 0.5;
  }
  .bind-info-panel {
    display: flex;
    flex-direction: column;
    gap: 0.875rem;
    min-width: 0;
  }
  .bind-steps {
    margin: 0;
    padding-left: 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    font-size: 0.875rem;
    color: var(--text-primary, #0f172a);
  }
  .bind-steps li::marker {
    color: #2563eb;
    font-weight: 700;
  }
  .bind-summary {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 0.75rem;
    font-size: 0.8125rem;
  }
  .bind-quota {
    font-weight: 600;
  }
  .bind-offline {
    font-size: 0.75rem;
    color: #b45309;
  }
  .bind-empty {
    margin: 0;
    padding: 0.75rem;
    border: 1px dashed rgba(148, 163, 184, 0.45);
    border-radius: 0.75rem;
    font-size: 0.8125rem;
  }
  .bind-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
  }
  .bind-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.625rem 0.75rem;
    border: 1px solid rgba(148, 163, 184, 0.28);
    border-radius: 0.75rem;
  }
  .bind-row-main {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 1.25rem;
    min-width: 0;
  }
  .bind-row-account {
    display: flex;
    flex-direction: column;
    gap: 0.125rem;
    min-width: 0;
  }
  .bind-row-label {
    font-size: 0.6875rem;
    letter-spacing: 0.02em;
    text-transform: uppercase;
  }
  .bind-row-value {
    font-size: 0.875rem;
    font-weight: 600;
    word-break: break-all;
  }
  .bind-unbind-btn {
    flex-shrink: 0;
    padding: 0.375rem 0.75rem;
    border-radius: 0.5rem;
    border: 1px solid rgba(239, 68, 68, 0.4);
    color: #dc2626;
    font-size: 0.8125rem;
    font-weight: 600;
  }
  .bind-unbind-btn:disabled {
    opacity: 0.5;
  }
  .bind-retry-btn {
    padding: 0.375rem 0.875rem;
    border-radius: 0.5rem;
    background: #2563eb;
    color: #ffffff;
    font-size: 0.8125rem;
    font-weight: 600;
  }
</style>
