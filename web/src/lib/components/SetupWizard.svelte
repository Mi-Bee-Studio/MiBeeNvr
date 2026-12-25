<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { Sparkles, HardDrive, ShieldCheck, ArrowRight, ArrowLeft, X } from 'lucide-svelte';
  import OnboardingPanel from './OnboardingPanel.svelte';
  import { getSettings } from '$lib/api';
  import {
    getSetupGuide,
    completeSetup,
    generateSelfSignedTLS,
    downloadTLSCert,
    type SetupGuide,
  } from '$lib/api';

  let guide = $state<SetupGuide | null>(null);
  let step = $state(0);
  let busy = $state(false);
  let tlsGenerated = $state(false);
  let onboardingAvailable = $state(false);

  onMount(async () => {
    try {
      const g = await getSetupGuide();
      guide = g.completed ? null : g;
      if (guide) {
        onboardingAvailable = await getSettings().then((s) => !!s.camera_onboarding?.enabled).catch(() => false);
      }
    } catch {
      guide = null; // unauthenticated / old server: stay out of the way
    }
  });

  function gb(bytes: number): string {
    return (bytes / (1024 * 1024 * 1024)).toFixed(1) + ' GB';
  }

  async function finish() {
    busy = true;
    try {
      await completeSetup();
      guide = null;
    } finally {
      busy = false;
    }
  }

  async function generateTls() {
    busy = true;
    try {
      await generateSelfSignedTLS({ overwrite: false, extra_hosts: [] });
      tlsGenerated = true;
    } finally {
      busy = false;
    }
  }

  async function downloadCert() {
    const blob = await downloadTLSCert();
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'mibee-nvr-ca.crt';
    a.click();
    URL.revokeObjectURL(url);
  }
</script>

{#if guide}
  <div class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4" role="dialog" aria-modal="true">
    <div class="card border th-border p-6 max-w-xl w-full space-y-4">
      <div class="flex items-center justify-between">
        <h2 class="text-lg font-semibold flex items-center gap-2">
          <Sparkles size={18} class="text-accent" />
          {t('setup.wizard.title')}
        </h2>
        <button class="btn btn-ghost btn-sm" onclick={finish} disabled={busy} aria-label={t('setup.wizard.skip')}>
          <X size={16} />
        </button>
      </div>

      {#if step === 0}
        <div class="space-y-2 text-sm">
          <div class="font-medium flex items-center gap-2"><Sparkles size={14} /> {t('setup.wizard.env')}</div>
          <div class="th-text-muted">
            {t('setup.wizard.tier')}: <b>{guide.environment.tier}</b> ({guide.environment.source}) ·
            {t('setup.wizard.memory')}: {gb(guide.environment.mem_total)} ·
            {t('setup.wizard.cpus')}: {guide.environment.cpus}
          </div>
          <div class="th-text-muted">{t('setup.wizard.cameras')}: {guide.cameras.count}</div>
          <p class="th-text-muted">{guide.recommendation.reason}</p>
        </div>
      {:else if step === 1}
        <div class="space-y-2 text-sm">
          <div class="font-medium flex items-center gap-2"><HardDrive size={14} /> {t('setup.wizard.storage')}</div>
          <div class="th-text-muted">{guide.storage.root || '—'}</div>
          {#if guide.storage.total_bytes > 0}
            <div class="th-text-muted">{gb(guide.storage.free_bytes)} / {gb(guide.storage.total_bytes)}</div>
          {/if}
          <div class="th-text-muted">
            {t('setup.wizard.recommended')}: <b>{guide.recommendation.protocol}</b> ·
            {guide.recommendation.recording ? t('setup.wizard.recOn') : t('setup.wizard.recOff')}
          </div>
        </div>
      {:else if step === 2}
        <div class="space-y-2 text-sm">
          <div class="font-medium flex items-center gap-2"><ShieldCheck size={14} /> {t('setup.wizard.security')}</div>
          {#if guide.security.https_enabled || tlsGenerated}
            <div class="th-text-muted">{t('setup.wizard.httpsOn')}</div>
            <button class="btn btn-sm" onclick={downloadCert}>{t('setup.wizard.download')}</button>
          {:else}
            <div class="th-text-muted">{t('setup.wizard.httpsOff')}</div>
            <button class="btn btn-sm" onclick={generateTls} disabled={busy}>{t('setup.wizard.generate')}</button>
          {/if}
          {#if tlsGenerated}<div class="text-xs th-text-muted">{t('setup.wizard.restartNote')}</div>{/if}
        </div>
      {:else}
        <OnboardingPanel />
      {/if}

      <div class="flex items-center justify-between pt-2">
        <button class="btn btn-ghost btn-sm" onclick={() => (step = Math.max(0, step - 1))} disabled={step === 0 || busy}>
          <ArrowLeft size={14} /> {t('setup.wizard.back')}
        </button>
        <div class="flex gap-2">
          <button class="btn btn-ghost btn-sm" onclick={finish} disabled={busy}>{t('setup.wizard.skip')}</button>
          {#if step < 2 || (step === 2 && onboardingAvailable)}
            <button class="btn btn-primary btn-sm" onclick={() => (step += 1)} disabled={busy}>
              {t('setup.wizard.next')} <ArrowRight size={14} />
            </button>
          {:else}
            <button class="btn btn-primary btn-sm" onclick={finish} disabled={busy}>{t('setup.wizard.finish')}</button>
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}
