<script lang="ts">
  import { onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { DatabaseBackup, Download, Upload } from 'lucide-svelte';
  import { downloadBackup, getBackupSchedule, healthCheck, restoreBackup, type BackupRestoreResult, type BackupScheduleStatus } from '$lib/api';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';

  let includeSecrets = $state(false);
  let restartAfterRestore = $state(true);
  let downloading = $state(false);
  let restoreFile = $state<File | null>(null);
  let showRestoreConfirm = $state(false);
  let restoring = $state(false);
  let restoreResult = $state<BackupRestoreResult | null>(null);
  let fileInput = $state<HTMLInputElement | undefined>();
  let schedule = $state<BackupScheduleStatus | null>(null);

  onMount(() => {
    void getBackupSchedule().then((s) => { schedule = s; }).catch(() => { /* disabled or unreachable */ });
  });

  function backupFilename(): string {
    const d = new Date();
    const pad = (n: number) => String(n).padStart(2, '0');
    return `mibee-nvr-backup-${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}.tar.gz`;
  }

  async function doDownload() {
    downloading = true;
    try {
      const blob = await downloadBackup(includeSecrets);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = backupFilename();
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    } finally {
      downloading = false;
    }
  }

  function requestRestore() {
    if (!restoreFile) return;
    restoreResult = null;
    showRestoreConfirm = true;
  }

  async function doRestore() {
    if (!restoreFile) return;
    restoring = true;
    try {
      restoreResult = await restoreBackup(restoreFile, restartAfterRestore);
      if (restoreResult.restart_scheduled) {
        showToast(t('backup.restartScheduled'), 'info');
        void reloadAfterRestart();
      } else {
        showToast(t('backup.staged'), 'success');
      }
      restoreFile = null;
      if (fileInput) fileInput.value = '';
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    } finally {
      restoring = false;
      showRestoreConfirm = false;
    }
  }

  // The NVR goes down shortly after the response and comes back within
  // seconds. Wait past the shutdown, then reload as soon as /api/health
  // answers again (giving up silently after ~2 minutes).
  async function reloadAfterRestart() {
    await new Promise((r) => setTimeout(r, 6000));
    for (let i = 0; i < 120; i++) {
      try {
        await healthCheck(AbortSignal.timeout(2000));
        location.reload();
        return;
      } catch {
        // still down or not ready yet
      }
      await new Promise((r) => setTimeout(r, 1000));
    }
  }
</script>

<div class="card p-4 border th-border mb-4">
  <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
    <DatabaseBackup size={16} class="text-accent" />
    {t('backup.title')}
  </h3>
  <p class="text-xs th-text-muted mt-1">{t('backup.hint')}</p>

  <!-- Scheduled backups (#63): status view; configuration lives in mibee-nvr.yaml -->
  <div class="mt-4 rounded border th-border p-3 text-xs space-y-1">
    <h4 class="text-sm font-medium th-text-primary">{t('backup.scheduleTitle')}</h4>
    {#if schedule?.enabled}
      <p class="th-text-secondary">{t('backup.scheduleEnabled', { interval: schedule.interval, retention: String(schedule.retention), directory: schedule.directory })}</p>
      {#if schedule.last_run_at}
        <p class="th-text-muted">{t('backup.scheduleLastRun', { at: new Date(schedule.last_run_at).toLocaleString() })}</p>
      {/if}
      {#if schedule.last_error}
        <p class="text-error">{t('backup.scheduleLastError', { error: schedule.last_error })}</p>
      {/if}
    {:else}
      <p class="th-text-muted">{t('backup.scheduleDisabled')}</p>
    {/if}
    <p class="th-text-muted">{t('backup.scheduleConfigHint')}</p>
  </div>

  <!-- Export -->
  <div class="mt-4 space-y-2">
    <h4 class="text-sm font-medium th-text-primary">{t('backup.exportTitle')}</h4>
    <label class="flex items-center gap-2 text-sm th-text-secondary">
      <input type="checkbox" class="checkbox checkbox-sm" bind:checked={includeSecrets} />
      {t('backup.includeSecrets')}
    </label>
    <p class="text-xs th-text-muted">{t('backup.includeSecretsHint')}</p>
    <button class="btn btn-sm btn-primary" onclick={() => void doDownload()} disabled={downloading}>
      <Download size={14} /> {t('backup.download')}
    </button>
  </div>

  <!-- Restore -->
  <div class="mt-5 space-y-2">
    <h4 class="text-sm font-medium th-text-primary">{t('backup.restoreTitle')}</h4>
    <p class="text-xs th-text-muted">{t('backup.restoreHint')}</p>
    <div class="flex flex-wrap items-center gap-2">
      <input
        bind:this={fileInput}
        type="file"
        class="file-input file-input-sm"
        accept=".tar.gz,.tgz,.gz"
        onchange={(e) => {
          const f = (e.currentTarget as HTMLInputElement).files?.[0];
          restoreFile = f ?? null;
        }}
      />
      <button class="btn btn-sm" onclick={requestRestore} disabled={!restoreFile || restoring}>
        <Upload size={14} /> {t('backup.restore')}
      </button>
    </div>
    <label class="flex items-center gap-2 text-sm th-text-secondary">
      <input type="checkbox" class="checkbox checkbox-sm" bind:checked={restartAfterRestore} />
      {t('backup.restartAfterRestore')}
    </label>

    {#if restoreResult}
      <div class="mt-2 p-3 rounded-lg border border-amber-500/40 bg-amber-500/10 text-sm">
        <p class="font-medium th-text-primary">{t('backup.stagedTitle')}</p>
        {#if restoreResult.restart_scheduled}
          <p class="text-xs th-text-muted mt-1">{t('backup.restartingHint')}</p>
        {:else}
          <p class="text-xs th-text-muted mt-1">{t('backup.restartHint')}</p>
        {/if}
        {#if restoreResult.config_skipped}
          <p class="text-xs th-text-muted mt-1">{t('backup.configSkipped')}</p>
        {/if}
        {#if restoreResult.manifest?.created_at}
          <p class="text-xs th-text-muted mt-1">
            {t('backup.manifestCreated')}: {restoreResult.manifest.created_at}
          </p>
        {/if}
      </div>
    {/if}
  </div>
</div>

{#if showRestoreConfirm}
  <ConfirmDialog
    title={t('backup.confirmTitle')}
    message={t('backup.confirmMessage', { name: restoreFile?.name ?? '' })}
    variant="danger"
    loading={restoring}
    onconfirm={() => void doRestore()}
    oncancel={() => (showRestoreConfirm = false)}
  />
{/if}
