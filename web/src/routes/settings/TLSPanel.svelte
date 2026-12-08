<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { ShieldCheck, Download, RefreshCw } from 'lucide-svelte';
  import { getTLSStatus, generateSelfSignedTLS, downloadTLSCert, type TLSStatus } from '$lib/api';

  let status = $state<TLSStatus | null>(null);
  let busy = $state(false);
  let secureContext = $state(false);
  let videoDecoder = $state(false);
  let isolated = $state(false);

  async function load() {
    try {
      status = await getTLSStatus();
    } catch {
      status = null;
    }
  }

  onMount(() => {
    secureContext = window.isSecureContext;
    videoDecoder = typeof (window as unknown as { VideoDecoder?: unknown }).VideoDecoder !== 'undefined';
    isolated = window.crossOriginIsolated;
    void load();
  });

  async function generate(overwrite: boolean) {
    busy = true;
    try {
      const res = await generateSelfSignedTLS({ overwrite, extra_hosts: [] });
      const msgKey = res.restart_required ? 'tls.restartRequired' : 'tls.appliedLive';
      showToast(t(msgKey).replace('{listen}', res.listen));
      await load();
    } catch (e) {
      showToast(String(e), 'error');
    } finally {
      busy = false;
    }
  }

  async function download() {
    try {
      const blob = await downloadTLSCert();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'mibee-nvr-ca.crt';
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      showToast(String(e), 'error');
    }
  }
</script>

<div class="card p-4 border th-border mb-4">
  <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
    <ShieldCheck size={16} class="text-accent" />
    {t('tls.title')}
  </h3>
  <p class="text-xs th-text-muted mt-1">{t('tls.hint')}</p>

  <div class="mt-3 text-sm space-y-1">
    <div>
      <span class="th-text-muted">{t('tls.state')}:</span>
      {#if status?.enabled}
        <span class="font-semibold text-green-500">{t('tls.enabled')}</span>
        <span class="th-text-muted">({status.listen})</span>
      {:else}
        <span class="font-semibold th-text-muted">{t('tls.disabled')}</span>
      {/if}
    </div>
    {#if status?.cert}
      <div class="text-xs th-text-muted">
        {status.cert.common_name} · {status.cert.sans.join(', ')}
      </div>
      <div class="text-xs th-text-muted">
        {t('tls.expires')}: {status.cert.not_after} · SHA-256 {status.cert.sha256_fingerprint.slice(0, 16)}…
      </div>
    {/if}
  </div>

  <div class="flex flex-wrap gap-2 mt-3">
    {#if status?.cert}
      <button class="btn btn-sm" onclick={() => generate(true)} disabled={busy}>
        <RefreshCw size={14} /> {t('tls.regenerate')}
      </button>
      <button class="btn btn-sm" onclick={download}>
        <Download size={14} /> {t('tls.download')}
      </button>
    {:else}
      <button class="btn btn-primary btn-sm" onclick={() => generate(false)} disabled={busy}>
        <ShieldCheck size={14} /> {t('tls.generate')}
      </button>
    {/if}
  </div>

  <div class="flex flex-wrap gap-3 mt-3 text-xs th-text-muted">
    <span>isSecureContext: {secureContext ? '✓' : '✗'}</span>
    <span>VideoDecoder: {videoDecoder ? '✓' : '✗'}</span>
    <span>crossOriginIsolated: {isolated ? '✓' : '✗'}</span>
  </div>
</div>
