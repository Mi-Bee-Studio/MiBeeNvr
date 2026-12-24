<script lang="ts">
  import { onMount, onDestroy } from 'svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { Wifi, Search, CheckCircle2 } from 'lucide-svelte';
  import {
    getSettings,
    getOnboardingStatus,
    startOnboardingScan,
    startOnboardingAdopt,
    getOnboardingJob,
    type OnboardingStatus,
    type OnboardingCandidate,
    type OnboardingAdoptResult,
  } from '$lib/api';

  let status = $state<OnboardingStatus | null>(null);
  let enabled = $state(false);
  let candidates = $state<OnboardingCandidate[]>([]);
  let activeJob = $state<string | null>(null);
  let busy = $state(false);
  let adoptIP = $state<string | null>(null);
  let adoptUsername = $state('admin');
  let adoptPassword = $state('');
  let result = $state<OnboardingAdoptResult | null>(null);
  let timer: ReturnType<typeof setInterval> | null = null;
  let pollTicks = 0;

  onMount(async () => {
    try {
      // Capability probe rides the 200 /api/settings response: calling
      // /api/onboarding/status while disabled returns 409, which browsers
      // log as a resource error on the settings sweep.
      const cfg = await getSettings();
      enabled = !!cfg.camera_onboarding?.enabled;
      if (enabled) status = await getOnboardingStatus();
    } catch {
      enabled = false;
    }
  });
  onDestroy(() => {
    if (timer) clearInterval(timer);
  });

  function stopPoll() {
    if (timer) {
      clearInterval(timer);
      timer = null;
    }
    busy = false;
    activeJob = null;
  }

  function pollJob(jobId: string, onDone: (job: Awaited<ReturnType<typeof getOnboardingJob>>) => void) {
    activeJob = jobId;
    busy = true;
    pollTicks = 0;
    if (timer) clearInterval(timer);
    timer = setInterval(async () => {
      pollTicks++;
      try {
        const job = await getOnboardingJob(jobId);
        if (job.state !== 'running' && job.state !== 'pending' && job.state !== 'queued') {
          stopPoll();
          if (job.error) {
            showToast(t('onboarding.zt.jobFailed', { error: job.error }), 'error');
            return;
          }
          onDone(job);
        } else if (pollTicks > 180) {
          stopPoll();
          showToast(t('onboarding.zt.jobFailed', { error: 'timeout' }), 'error');
        }
      } catch (e) {
        stopPoll();
        showToast(e instanceof Error ? e.message : String(e), 'error');
      }
    }, 1000);
  }

  async function scan() {
    result = null;
    try {
      const { job_id } = await startOnboardingScan();
      pollJob(job_id, (job) => {
        candidates = job.candidates ?? [];
        void getOnboardingStatus().then((s) => (status = s)).catch(() => {});
      });
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    }
  }

  async function adopt(ip: string) {
    if (!adoptPassword) return;
    result = null;
    try {
      const { job_id } = await startOnboardingAdopt({ ip, username: adoptUsername, password: adoptPassword });
      adoptIP = null;
      adoptPassword = '';
      pollJob(job_id, (job) => {
        result = job.adopt ?? null;
        candidates = candidates.filter((c) => c.ip !== ip);
      });
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    }
  }
</script>

<div class="card p-4 border th-border mb-4">
  <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
    <Wifi size={16} class="text-accent" />
    {t('onboarding.zt.title')}
  </h3>
  <p class="text-xs th-text-muted mt-1">{t('onboarding.zt.hint')}</p>

  {#if !enabled}
    <p class="text-xs th-text-muted mt-3">{t('onboarding.zt.disabledHint')}</p>
  {:else}
    <div class="mt-3 space-y-1 text-xs th-text-secondary">
      <div>{t('onboarding.zt.subnet')}: <b>{status?.subnet || '—'}</b> ·
        {t('onboarding.zt.alias')}: <b>{status?.alias_ip || '—'}</b>
        ({status?.alias_active ? t('onboarding.zt.active') : t('onboarding.zt.inactive')})
      </div>
      {#if status?.last_scan}
        <div class="th-text-muted">{t('onboarding.zt.lastScan', { at: new Date(status.last_scan).toLocaleString(), count: String(status.last_scan_found) })}</div>
      {/if}
    </div>
    <div class="mt-3 flex flex-wrap gap-2 items-center">
      <button class="btn btn-sm btn-primary" disabled={busy} onclick={() => void scan()}>
        <Search size={14} /> {busy ? t('onboarding.zt.scanning') : t('onboarding.zt.scan')}
      </button>
    </div>

    {#if result}
      <div class="mt-3 p-2 rounded border th-border text-xs text-success flex items-center gap-2">
        <CheckCircle2 size={14} />
        {t('onboarding.zt.result', {
          id: result.camera_id,
          ip: result.new_ip,
          reboot: result.reboot_needed ? 'yes' : 'no',
        })}
      </div>
    {/if}

    {#if candidates.length > 0}
      <div class="mt-4 space-y-2">
        <h4 class="text-sm font-medium th-text-primary">{t('onboarding.zt.candidates')}</h4>
        {#each candidates as c (c.ip)}
          <div class="p-2 rounded border th-border text-xs space-y-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div>
                <b>{c.ip}</b> · {c.manufacturer || ''} {c.model || ''} {c.device_name || ''}
                {#if c.serial}<span class="th-text-muted">({c.serial})</span>{/if}
                <span class="ml-1 th-text-muted">[{c.state}]</span>
              </div>
              <button class="btn btn-xs" disabled={busy} onclick={() => { adoptIP = c.ip; adoptPassword = ''; }}>
                {t('onboarding.zt.adopt')}
              </button>
            </div>
            {#if adoptIP === c.ip}
              <div class="flex flex-wrap gap-2 items-center">
                <input class="input input-xs w-32" bind:value={adoptUsername} placeholder={t('onboarding.zt.username')} />
                <input class="input input-xs w-40" type="password" bind:value={adoptPassword} placeholder={t('onboarding.zt.password')} />
                <button class="btn btn-xs btn-primary" disabled={busy || !adoptPassword} onclick={() => void adopt(c.ip)}>
                  {busy ? t('onboarding.zt.adopting') : t('onboarding.zt.adopt')}
                </button>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {:else if !busy}
      <p class="text-xs th-text-muted mt-3">{t('onboarding.zt.empty')}</p>
    {/if}
  {/if}
</div>