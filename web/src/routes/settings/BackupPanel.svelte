<script lang="ts">
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { DatabaseBackup, Download, Upload } from 'lucide-svelte';
  import { downloadBackup, restoreBackup, type BackupRestoreResult } from '$lib/api';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';

  let includeSecrets = $state(false);
  let downloading = $state(false);
  let restoreFile = $state<File | null>(null);
  let showRestoreConfirm = $state(false);
  let restoring = $state(false);
  let restoreResult = $state<BackupRestoreResult | null>(null);
  let fileInput = $state<HTMLInputElement | undefined>();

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
      restoreResult = await restoreBackup(restoreFile);
      showToast(t('backup.staged'), 'success');
      restoreFile = null;
      if (fileInput) fileInput.value = '';
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), 'error');
    } finally {
      restoring = false;
      showRestoreConfirm = false;
    }
  }
</script>

<div class="card p-4 border th-border mb-4">
  <h3 class="text-sm font-semibold th-text-primary flex items-center gap-2">
    <DatabaseBackup size={16} class="text-accent" />
    {t('backup.title')}
  </h3>
  <p class="text-xs th-text-muted mt-1">{t('backup.hint')}</p>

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

    {#if restoreResult}
      <div class="mt-2 p-3 rounded-lg border border-amber-500/40 bg-amber-500/10 text-sm">
        <p class="font-medium th-text-primary">{t('backup.stagedTitle')}</p>
        <p class="text-xs th-text-muted mt-1">{t('backup.restartHint')}</p>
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
