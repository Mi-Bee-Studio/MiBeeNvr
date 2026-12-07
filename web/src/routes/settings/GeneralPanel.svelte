<script lang="ts">
  import { onMount, onDestroy } from 'svelte';
  import { getSettings, updateSettings, getVersion } from '$lib/api';
  import type { SettingsConfig } from '$lib/api';
  import { getItemsPerPage, setItemsPerPage, getAutoRefresh, setAutoRefresh } from '$lib/preferences';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { settingsForm } from '$lib/settings/settings-form.svelte';
  import { AlertCircle } from 'lucide-svelte';

  // --- Form state ---
  // `selectedTimezone` flows through the unified save pipeline (server-persisted).
  // `itemsPerPage` / `autoRefresh` are pure localStorage prefs — they persist
  // instantly on change, so they are NOT part of dirty tracking or the save flow.
  let selectedTimezone = $state('Local');
  let itemsPerPage = $state(getItemsPerPage());
  let autoRefresh = $state(getAutoRefresh());

  let loading = $state(true);
  let error = $state('');

  // Last-saved timezone snapshot — drives isDirty and reset.
  let savedTimezone = $state('Local');
  // True after a save that actually changed the timezone: automatic schedules
  // (merge windows, recording schedules) resolve their location at startup,
  // so a changed timezone needs a service restart to re-align (#timelapse-tz).
  let tzChanged = $state(false);

  // Web UI listen port (server-persisted; flows through unified save).
  let listenPort = $state('9090');
  let savedListenPort = $state('9090');
  let deployment = $state(''); // "docker" | "binary" | "" — drives restart hint
  let portChanged = $state(false); // true after save when the port actually changed

  // Timezone options: the full IANA list (the backend validates with
  // time.LoadLocation, which accepts every zone) instead of a hand-picked
  // whitelist; 'Local'/'UTC' are backend pseudo-zones and stay on top.
  // $derived keeps the 'Local' label translated when the language switches.
  const FALLBACK_ZONES = [
    'Asia/Shanghai', 'Asia/Hong_Kong', 'Asia/Singapore', 'Asia/Tokyo',
    'America/New_York', 'America/Los_Angeles', 'America/Chicago',
    'Europe/London', 'Europe/Berlin', 'Europe/Paris',
    'Australia/Sydney', 'Pacific/Auckland',
  ];
  const ianaZones: string[] = (() => {
    try {
      return Intl.supportedValuesOf('timeZone');
    } catch {
      return FALLBACK_ZONES;
    }
  })();
  let timezoneOptions = $derived.by(() => {
    const opts = [
      { value: 'Local', label: t('settings.timezoneLocal') },
      { value: 'UTC', label: 'UTC' },
      ...ianaZones.map((z) => ({ value: z, label: z })),
    ];
    // yaml 里手工配过列表外的值（IANA 别名等）时补进去，防止 select
    // 静默跳回第一项、保存时把原值冲掉。
    if (savedTimezone && !opts.some((o) => o.value === savedTimezone)) {
      opts.push({ value: savedTimezone, label: savedTimezone });
    }
    return opts;
  });

  // Dirty only tracks the server-persisted timezone; prefs are instant-save.
  // The port input is type="number", so Svelte 5 coerces `listenPort` to a
  // number on every edit — normalize to a string before comparing (#1355).
  let isDirty = $derived.by(() => {
    if (loading) return false;
    return selectedTimezone !== savedTimezone || portInputValue() !== savedListenPort;
  });

  function portInputValue(): string {
    return String(listenPort ?? '').trim();
  }

  // --- Load / save / reset ---

  async function loadSettings() {
    loading = true;
    error = '';
    try {
      const settings = await getSettings();
      selectedTimezone = settings.timezone || 'Local';
      savedTimezone = selectedTimezone; // snapshot
      tzChanged = false;
      const raw = settings.server?.listen || ':9090';
      listenPort = raw.startsWith(':') ? raw.slice(1) : raw;
      savedListenPort = listenPort; // snapshot
      portChanged = false;
    } catch (e) {
      error = e instanceof Error ? e.message : t('common.failedLoadSettings');
    } finally {
      loading = false;
    }
    // Deployment type (non-fatal) — drives the port-change restart hint.
    try {
      const v = await getVersion();
      deployment = v.deployment || '';
    } catch {
      deployment = '';
    }
  }

  async function performSave() {
    const port = portInputValue();
    const portNum = Number(port);
    if (!/^\d+$/.test(port) || portNum < 1 || portNum > 65535) {
      const msg = t('settings.listenPortInvalid');
      showToast(msg, 'error');
      throw new Error(msg);
    }
    try {
      const body: SettingsConfig = { timezone: selectedTimezone };
      if (port !== savedListenPort) {
        body.server = { listen: `:${portNum}` };
      }
      await updateSettings(body);
      portChanged = port !== savedListenPort;
      tzChanged = selectedTimezone !== savedTimezone;
      savedTimezone = selectedTimezone; // re-snapshot after success
      savedListenPort = port; // re-snapshot after success
      showToast(t('settings.saved'), 'success');
    } catch (e) {
      showToast(e instanceof Error ? e.message : t('common.failedSaveSettings'), 'error');
      throw e; // let the shell surface save failures
    }
  }

  function resetForm() {
    selectedTimezone = savedTimezone;
    listenPort = savedListenPort;
    tzChanged = false;
    portChanged = false;
  }

  // --- localStorage prefs (instant-save) ---

  function handleItemsPerPageChange() {
    setItemsPerPage(itemsPerPage);
  }

  function handleAutoRefreshChange(event: Event) {
    const select = event.target as HTMLSelectElement;
    setAutoRefresh(select.value);
  }

  // --- Register with the unified settings form ---

  let unregister: (() => void) | undefined;

  onMount(() => {
    loadSettings();
    unregister = settingsForm.register('general', {
      isDirty: () => isDirty,
      save: performSave,
      reset: resetForm,
    });
  });

  onDestroy(() => unregister?.());
</script>

<!-- Error -->
{#if error}
  <div class="card border th-border-danger p-8 text-center">
    <div class="flex justify-center mb-4 th-color-danger">
      <AlertCircle size={48} />
    </div>
    <h3 class="text-lg font-medium th-text-primary mb-2">{t('common.error')}</h3>
    <p class="th-text-secondary mb-4">{error}</p>
    <button onclick={loadSettings} class="btn btn-primary btn-sm">{t('common.retry')}</button>
  </div>
{:else if loading}
  <div class="card border th-border">
    <div class="p-6 space-y-4">
      <div class="h-6 w-40 th-bg-tertiary rounded animate-pulse"></div>
      <div class="h-4 w-64 th-bg-tertiary rounded animate-pulse"></div>
      <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
        <div class="space-y-2">
          <div class="h-4 w-24 th-bg-tertiary rounded animate-pulse"></div>
          <div class="h-10 th-bg-tertiary rounded animate-pulse"></div>
        </div>
        <div class="space-y-2">
          <div class="h-4 w-28 th-bg-tertiary rounded animate-pulse"></div>
          <div class="h-10 th-bg-tertiary rounded animate-pulse"></div>
        </div>
      </div>
    </div>
  </div>
{:else}
  <!-- Timezone (server-persisted; flows through unified save) -->
  <div class="card p-8 border th-border">
    <h3 class="text-lg font-semibold th-text-primary mb-1">{t('settings.timezone')}</h3>
    <p class="text-sm th-text-tertiary mb-8">{t('settings.timezoneDesc')}</p>
    <div class="max-w-sm">
      <label for="timezone" class="input-label">{t('settings.timezone')}</label>
      <select id="timezone" class="input" bind:value={selectedTimezone}>
        {#each timezoneOptions as opt}
          <option value={opt.value}>{opt.label}</option>
        {/each}
      </select>
    </div>
    {#if tzChanged}
      <div class="mt-4 p-3 th-bg-warning-soft th-color-warning text-sm rounded">
        {deployment === 'docker' ? t('settings.timezoneRestartHintDocker') : t('settings.timezoneRestartHint')}
      </div>
    {/if}
  </div>

  <!-- Web UI Port (server-persisted; flows through unified save) -->
  <div class="card p-8 border th-border">
    <h3 class="text-lg font-semibold th-text-primary mb-1">{t('settings.listenPort')}</h3>
    <p class="text-sm th-text-tertiary mb-8">{t('settings.listenPortDesc')}</p>
    <div class="max-w-sm">
      <label for="listenPort" class="input-label">{t('settings.listenPort')}</label>
      <input
        id="listenPort"
        class="input"
        type="number"
        min="1"
        max="65535"
        bind:value={listenPort}
        placeholder="9090"
      />
    </div>
    {#if portChanged}
      <div class="mt-4 p-3 th-bg-warning-soft th-color-warning text-sm rounded">
        {deployment === 'docker' ? t('settings.portRestartHintDocker') : t('settings.portRestartHint')}
      </div>
    {/if}
  </div>


  <!-- Frontend Preferences (localStorage, instant-save) -->
  <div class="card p-8 border th-border">
    <h3 class="text-lg font-semibold th-text-primary mb-1">{t('settings.frontendPrefs')}</h3>
    <p class="text-sm th-text-tertiary mb-8">{t('settings.frontendPrefsDesc')}</p>

    <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
      <div>
        <label for="itemsPerPage" class="input-label">{t('settings.itemsPerPage')}</label>
        <select id="itemsPerPage" class="input" bind:value={itemsPerPage} onchange={handleItemsPerPageChange}>
          <option value={20}>20</option>
          <option value={50}>50</option>
          <option value={100}>100</option>
        </select>
      </div>

      <div>
        <label for="autoRefresh" class="input-label">{t('settings.autoRefresh')}</label>
        <select id="autoRefresh" class="input" bind:value={autoRefresh} onchange={handleAutoRefreshChange}>
          <option value="30s">{t('settings.every30s')}</option>
          <option value="60s">{t('settings.every60s')}</option>
          <option value="120s">{t('settings.every2m')}</option>
          <option value="off">{t('settings.off')}</option>
        </select>
      </div>
    </div>
  </div>
{/if}
