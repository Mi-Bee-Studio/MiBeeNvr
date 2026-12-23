<script lang="ts">
  // Optional runtime services: FTP, SNTP, LAN discovery, pprof diagnostics and
  // the default-credential probe. Every toggle is applied live by the
  // runtime-services manager (PUT /api/settings/services answers
  // restart_required=false), so this panel never asks for a restart.
  import { onMount, onDestroy } from 'svelte';
  import { getServicesSettings, updateServicesSettings } from '$lib/api';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { settingsForm } from '$lib/settings/settings-form.svelte';
  import SettingsCard from '$lib/components/SettingsCard.svelte';
  import Toggle from '$lib/components/Toggle.svelte';

  let loading = $state(true);
  let error = $state('');

  // FTP
  let ftpEnabled = $state(false);
  let ftpPort = $state(2121);
  let ftpPassiveRange = $state('2122-2140');
  let ftpUsername = $state('');
  let ftpPassword = $state('');
  let ftpPasswordConfigured = $state(false);
  let ftpClearCredentials = $state(false);

  // SNTP
  let sntpEnabled = $state(false);
  let sntpListen = $state(':123');

  // LAN discovery (kept on by default)
  let discoveryUdp = $state(true);
  let discoveryMdns = $state(true);

  // Streaming protocols
  let webrtcEnabled = $state(true);
  let flvEnabled = $state(true);

  // Diagnostics / security
  let pprofEnabled = $state(false);
  let credentialProbeEnabled = $state(false);

  let originalSnapshot = $state('');

  function snapshot(): string {
    return JSON.stringify({
      ftpEnabled, ftpPort, ftpPassiveRange, ftpUsername, ftpPasswordConfigured, ftpClearCredentials,
      sntpEnabled, sntpListen, discoveryUdp, discoveryMdns,
      webrtcEnabled, flvEnabled, pprofEnabled, credentialProbeEnabled,
    });
  }

  let isDirty = $derived.by(() => {
    if (loading) return false;
    return snapshot() !== originalSnapshot;
  });

  function captureSnapshot() {
    originalSnapshot = snapshot();
  }

  async function loadConfig() {
    loading = true;
    error = '';
    try {
      const s = await getServicesSettings();
      ftpEnabled = s.ftp.enabled;
      ftpPort = s.ftp.port;
      ftpPassiveRange = s.ftp.passive_port_range;
      ftpUsername = s.ftp.username;
      ftpPasswordConfigured = s.ftp.password_configured;
      ftpPassword = '';
      ftpClearCredentials = false;
      sntpEnabled = s.sntp.enabled;
      sntpListen = s.sntp.listen;
      discoveryUdp = s.discovery.udp_enabled;
      discoveryMdns = s.discovery.mdns_enabled;
      webrtcEnabled = s.webrtc.enabled;
      flvEnabled = s.flv.enabled;
      pprofEnabled = s.pprof.enabled;
      credentialProbeEnabled = s.credential_probe.enabled;
      captureSnapshot();
    } catch (e) {
      error = e instanceof Error ? e.message : t('common.failedLoadSettings');
    } finally {
      loading = false;
    }
  }

  function validate(): string | null {
    const port = Number(ftpPort);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      return t('settings.services.validationPort');
    }
    if (!/^\d{1,5}-\d{1,5}$/.test(ftpPassiveRange.trim())) {
      return t('settings.services.validationRange');
    }
    const [start, end] = ftpPassiveRange.split('-').map(Number);
    if (start < 1 || end < start || end > 65535) {
      return t('settings.services.validationRange');
    }
    if (!/^\S*:\d{1,5}$/.test(sntpListen.trim())) {
      return t('settings.services.validationListen');
    }
    return null;
  }

  async function performSave() {
    // Validate every field the PUT always carries, not only when FTP is on:
    // the backend rejects a malformed port/range/listen regardless of enabled.
    const msg = validate();
    if (msg) {
      showToast(msg, 'error');
      throw new Error(msg);
    }
    try {
      await updateServicesSettings({
        ftp: {
          enabled: ftpEnabled,
          port: Number(ftpPort),
          passive_port_range: ftpPassiveRange.trim(),
          username: ftpUsername,
          ...(ftpPassword ? { password: ftpPassword } : {}),
          ...(ftpClearCredentials ? { clear_credentials: true } : {}),
        },
        sntp: { enabled: sntpEnabled, listen: sntpListen.trim() },
        discovery: { udp_enabled: discoveryUdp, mdns_enabled: discoveryMdns },
        webrtc: { enabled: webrtcEnabled },
        flv: { enabled: flvEnabled },
        pprof: { enabled: pprofEnabled },
        credential_probe: { enabled: credentialProbeEnabled },
      });
      ftpPassword = '';
      ftpClearCredentials = false;
      // Refresh the masked password flag after a possible set/clear.
      try {
        const fresh = await getServicesSettings();
        ftpPasswordConfigured = fresh.ftp.password_configured;
      } catch { /* keep the local view */ }
      captureSnapshot();
      showToast(t('settings.saved'), 'success');
    } catch (e) {
      showToast(e instanceof Error ? e.message : t('common.failedSaveSettings'), 'error');
      throw e;
    }
  }

  function resetForm() {
    try {
      const snap = JSON.parse(originalSnapshot);
      ftpEnabled = snap.ftpEnabled;
      ftpPort = snap.ftpPort;
      ftpPassiveRange = snap.ftpPassiveRange;
      ftpUsername = snap.ftpUsername;
      ftpPasswordConfigured = snap.ftpPasswordConfigured;
      ftpClearCredentials = snap.ftpClearCredentials;
      sntpEnabled = snap.sntpEnabled;
      sntpListen = snap.sntpListen;
      discoveryUdp = snap.discoveryUdp;
      discoveryMdns = snap.discoveryMdns;
      webrtcEnabled = snap.webrtcEnabled;
      flvEnabled = snap.flvEnabled;
      pprofEnabled = snap.pprofEnabled;
      credentialProbeEnabled = snap.credentialProbeEnabled;
      ftpPassword = '';
    } catch { /* ignore */ }
  }

  let unregister: (() => void) | undefined;
  onMount(() => {
    loadConfig();
    unregister = settingsForm.register('services', {
      isDirty: () => isDirty,
      save: performSave,
      reset: resetForm,
      getDestructiveWarning: () => {
        if (credentialProbeEnabled) return t('settings.services.credentialProbeWarn');
        return null;
      },
    });
  });

  onDestroy(() => unregister?.());
</script>

{#if loading}
  <div class="card border th-border">
    <div class="p-6 space-y-4">
      <div class="h-6 w-40 th-bg-tertiary rounded animate-pulse"></div>
      <div class="h-4 w-64 th-bg-tertiary rounded animate-pulse"></div>
    </div>
  </div>
{:else if error}
  <div class="card border th-border-danger p-8 text-center">
    <h3 class="text-lg font-medium th-text-primary mb-2">{t('common.error')}</h3>
    <p class="th-text-secondary mb-4">{error}</p>
    <button onclick={loadConfig} class="btn btn-primary btn-sm">{t('common.retry')}</button>
  </div>
{:else}
  <SettingsCard title={t('settings.services.ftp')} subtitle={t('settings.services.ftpDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between mb-4">
      <span class="text-sm th-text-secondary">{t('settings.services.ftp')}</span>
      <Toggle checked={ftpEnabled} onChange={(v) => { ftpEnabled = v; }} label={t('settings.services.ftp')} />
    </div>
    {#if ftpEnabled}
      <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
        <div>
          <label class="input-label" for="ftp-port">{t('settings.services.ftpPort')}</label>
          <input id="ftp-port" class="input" type="number" min="1" max="65535" bind:value={ftpPort} />
        </div>
        <div>
          <label class="input-label" for="ftp-passive">{t('settings.services.ftpPassive')}</label>
          <input id="ftp-passive" class="input" type="text" bind:value={ftpPassiveRange} placeholder="2122-2140" />
        </div>
        <div>
          <label class="input-label" for="ftp-user">{t('settings.services.ftpUsername')}</label>
          <input id="ftp-user" class="input" type="text" autocomplete="off" bind:value={ftpUsername} />
        </div>
        <div>
          <label class="input-label" for="ftp-pass">{t('settings.services.ftpPassword')}</label>
          <input
            id="ftp-pass" class="input" type="password" autocomplete="new-password"
            bind:value={ftpPassword} disabled={ftpClearCredentials}
            placeholder={ftpPasswordConfigured ? t('settings.services.ftpPasswordSet') : t('settings.services.ftpPasswordUnset')}
          />
          <div class="flex justify-end mt-1">
            {#if !ftpClearCredentials}
              <button type="button" class="text-xs th-text-muted hover:th-text-danger"
                onclick={() => { ftpClearCredentials = true; ftpPassword = ''; }}>
                {t('settings.services.ftpClear')}
              </button>
            {:else}
              <button type="button" class="text-xs th-text-muted hover:th-text-primary"
                onclick={() => { ftpClearCredentials = false; }}>
                {t('common.cancel')}
              </button>
            {/if}
          </div>
        </div>
      </div>
    {/if}
  </SettingsCard>

  <SettingsCard title={t('settings.services.sntp')} subtitle={t('settings.services.sntpDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between mb-4">
      <span class="text-sm th-text-secondary">{t('settings.services.sntp')}</span>
      <Toggle checked={sntpEnabled} onChange={(v) => { sntpEnabled = v; }} label={t('settings.services.sntp')} />
    </div>
    {#if sntpEnabled}
      <div class="max-w-sm">
        <label class="input-label" for="sntp-listen">{t('settings.services.sntpListen')}</label>
        <input id="sntp-listen" class="input" type="text" bind:value={sntpListen} placeholder=":123" />
      </div>
    {/if}
  </SettingsCard>

  <SettingsCard title={t('settings.services.discovery')} subtitle={t('settings.services.discoveryDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between mb-4">
      <span class="text-sm th-text-secondary">{t('settings.services.discoveryUdp')}</span>
      <Toggle checked={discoveryUdp} onChange={(v) => { discoveryUdp = v; }} label={t('settings.services.discoveryUdp')} />
    </div>
    <div class="flex items-center justify-between">
      <span class="text-sm th-text-secondary">{t('settings.services.discoveryMdns')}</span>
      <Toggle checked={discoveryMdns} onChange={(v) => { discoveryMdns = v; }} label={t('settings.services.discoveryMdns')} />
    </div>
  </SettingsCard>

  <SettingsCard title={t('settings.services.webrtc')} subtitle={t('settings.services.webrtcDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between">
      <span class="text-sm th-text-secondary">{t('settings.services.webrtc')}</span>
      <Toggle checked={webrtcEnabled} onChange={(v) => { webrtcEnabled = v; }} label={t('settings.services.webrtc')} />
    </div>
  </SettingsCard>

  <SettingsCard title={t('settings.services.flv')} subtitle={t('settings.services.flvDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between">
      <span class="text-sm th-text-secondary">{t('settings.services.flv')}</span>
      <Toggle checked={flvEnabled} onChange={(v) => { flvEnabled = v; }} label={t('settings.services.flv')} />
    </div>
  </SettingsCard>

  <SettingsCard title={t('settings.services.pprof')} subtitle={t('settings.services.pprofDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between">
      <span class="text-sm th-text-secondary">{t('settings.services.pprof')}</span>
      <Toggle checked={pprofEnabled} onChange={(v) => { pprofEnabled = v; }} label={t('settings.services.pprof')} />
    </div>
    <p class="text-xs th-text-tertiary mt-3">{t('settings.services.pprofHint')}</p>
  </SettingsCard>

  <SettingsCard title={t('settings.services.credentialProbe')} subtitle={t('settings.services.credentialProbeDesc')} defaultOpen={true}>
    <div class="flex items-center justify-between">
      <span class="text-sm th-text-secondary">{t('settings.services.credentialProbe')}</span>
      <Toggle checked={credentialProbeEnabled} onChange={(v) => { credentialProbeEnabled = v; }} label={t('settings.services.credentialProbe')} />
    </div>
    <p class="text-xs th-text-tertiary mt-3">{t('settings.services.credentialProbeWarn')}</p>
  </SettingsCard>
{/if}