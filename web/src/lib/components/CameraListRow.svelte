<script lang="ts">
  // Compact device row for the Cameras page list view (user request
  // 2026-11-30). Mirrors CameraCard's identity/status/actions in a dense
  // single-line layout so a large fleet can be scanned without card tiles.
  // Dialogs stay with the parent (edit/archive confirm); only activation needs
  // an inline credential dialog because it is row-local.
  import { t } from '$lib/i18n';
  import { normalizeProtocol } from '$lib/api';
  import type { Camera } from '$lib/api';
  import type { CameraHealth } from '$lib/api/health';
  import { Pencil, Trash2, Play, Square, RotateCw, WifiOff, AlertCircle, Eye, Headphones, Loader2 } from 'lucide-svelte';

  interface Props {
    camera: Camera;
    health?: CameraHealth;
    onedit: (camera: Camera) => void;
    ondelete: (camera: Camera) => void;
    onstart: (camera: Camera) => void;
    onstop: (camera: Camera) => void;
    onrestart: (camera: Camera) => void;
    onrediscover?: (camera: Camera) => void;
    onactivate?: (camera: Camera, credentials: { username: string; password: string }) => Promise<void>;
    selectable?: boolean;
    selected?: boolean;
    onselect?: (id: string) => void;
    onsaveName?: (camera: Camera, name: string) => void;
  }

  let {
    camera,
    health,
    onedit,
    ondelete,
    onstart,
    onstop,
    onrestart,
    onrediscover,
    onactivate,
    selectable = false,
    selected = false,
    onselect,
    onsaveName,
  }: Props = $props();

  const isAudio = $derived(camera.encoding === 'audio');
  const isPendingActivation = $derived(camera.activation_state === 'pending_activation');
  const isActive = $derived(camera.status === 'recording' || camera.status === 'reconnecting');

  let activateOpen = $state(false);
  let activateUser = $state('');
  let activatePass = $state('');
  let activateSubmitting = $state(false);
  let activateError = $state('');
  let editingName = $state(false);
  let nameInput = $state('');
  $effect(() => {
    nameInput = camera.name;
  });
  function startEditName(): void {
    nameInput = camera.name;
    editingName = true;
  }
  function saveName(): void {
    const trimmed = nameInput.trim();
    if (trimmed && trimmed !== camera.name) onsaveName?.(camera, trimmed);
    editingName = false;
  }
  function cancelEditName(): void {
    editingName = false;
    nameInput = camera.name;
  }

  async function submitActivate(): Promise<void> {
    if (!onactivate || activateSubmitting) return;
    activateSubmitting = true;
    activateError = '';
    try {
      await onactivate(camera, { username: activateUser, password: activatePass });
      activateOpen = false;
      activateUser = '';
      activatePass = '';
    } catch (e) {
      activateError = e instanceof Error ? e.message : String(e);
    } finally {
      activateSubmitting = false;
    }
  }

  const healthDotClass = $derived.by(() => {
    if (!health) return 'bg-gray-400';
    if (health.status === 'healthy') return 'bg-green-500';
    if (health.status === 'warning') return 'bg-amber-400';
    if (health.status === 'error') return 'bg-red-500';
    return 'bg-gray-400';
  });
</script>

<div class="rounded-lg border th-border th-bg-secondary hover:th-bg-hover transition-colors px-4 py-2.5 flex items-center gap-3" data-camera-row={camera.id}>
  {#if selectable}
    <input
      type="checkbox"
      class="h-4 w-4 shrink-0 cursor-pointer accent-[var(--color-primary)]"
      checked={selected}
      onchange={() => onselect?.(camera.id)}
      aria-label={t('cameras.batch.selectOne')}
    />
  {/if}
  <div class="min-w-0 flex-1">
    <div class="flex items-center gap-2 flex-wrap">
      {#if editingName}
        <input
          type="text"
          class="input h-7 max-w-[240px] px-2 py-0.5 text-sm"
          bind:value={nameInput}
          onkeydown={(e) => {
            if (e.key === 'Enter') saveName();
            else if (e.key === 'Escape') cancelEditName();
          }}
          onblur={saveName}
        />
      {:else}
        <button
          type="button"
          class="flex min-w-0 items-center gap-1 text-left font-medium th-text-primary hover:underline"
          onclick={startEditName}
          title={t('cameras.editName')}
        >
          <span class="truncate">{camera.name}</span>
          <Pencil size={12} class="th-text-tertiary shrink-0" />
        </button>
      {/if}
      {#if camera.imaging_type === 'thermal'}
        <span class="badge badge-warning" title={t('cameras.thermalHint')}>{t('cameras.thermalBadge')}</span>
      {/if}
      {#if camera.status === 'recording' && camera.recording_enabled === false}
        <span class="badge badge-info">{t('cameras.statusLive')}</span>
      {:else if camera.status === 'recording' && isAudio}
        <span class="badge badge-success">{t('cameras.statusRecordingAudio')}</span>
      {:else if camera.status === 'recording'}
        <span class="badge badge-success">{t('cameras.statusRecording')}</span>
      {:else if camera.status === 'error'}
        <span class="badge badge-error">{t('cameras.statusError')}</span>
      {:else if camera.status === 'reconnecting'}
        <span class="badge badge-warning">{t('cameras.statusReconnecting')}</span>
      {:else}
        <span class="badge badge-neutral">{t('cameras.statusStopped')}</span>
      {/if}
      {#if isPendingActivation}
        <span class="badge badge-warning">{t('cameras.pendingActivation')}</span>
      {/if}
      {#if camera.error_type === 'tutk_incompatible'}
        <span class="badge badge-error" title={camera.error_detail || ''}>{t('cameras.tutkCardBadge')}</span>
      {:else if camera.error_type === 'connect_failed'}
        <span class="badge badge-error" title={camera.error_detail || ''}>{t('cameras.connectFailedBadge')}</span>
      {/if}
    </div>
    <div class="flex items-center gap-3 flex-wrap text-xs th-text-muted mt-0.5">
      {#if camera.group}
        <span class="truncate">{camera.group}</span>
      {/if}
      <span class="uppercase">{normalizeProtocol(camera.protocol)}</span>
      {#if camera.encoding}
        <span>{camera.encoding.toUpperCase()}</span>
      {/if}
      {#if health}
        <span class="inline-flex items-center gap-1" title={health.last_event?.message || health.status}>
          <span class="inline-block h-2 w-2 rounded-full {healthDotClass}"></span>
          <span class="capitalize">{health.status}</span>
        </span>
      {/if}
    </div>
  </div>

  <div class="flex items-center gap-1 shrink-0">
    {#if isAudio}
      <a href="#/live/{camera.id}" class="btn btn-ghost p-1.5" title={t('cameras.action.listenLabel')} aria-label={t('cameras.action.listenLabel')}>
        <Headphones size={15} />
      </a>
    {:else}
      <a href="#/live/{camera.id}" class="btn btn-ghost p-1.5" title={t('cameras.action.liveLabel')} aria-label={t('cameras.action.liveLabel')}>
        <Eye size={15} />
      </a>
    {/if}

    <button
      type="button"
      class="btn btn-ghost p-1.5"
      onclick={() => (isActive ? onstop(camera) : onstart(camera))}
      title={isActive ? t('cameras.action.stopLabel') : t('cameras.action.startLabel')}
      aria-label={isActive ? t('cameras.action.stopLabel') : t('cameras.action.startLabel')}
    >
      {#if isActive}
        <Square size={14} />
      {:else}
        <Play size={14} />
      {/if}
    </button>

    {#if camera.status === 'recording' || camera.status === 'error' || camera.status === 'reconnecting'}
      <button
        type="button"
        class="btn btn-ghost p-1.5"
        onclick={() => onrestart(camera)}
        title={t('cameras.action.restartLabel')}
        aria-label={t('cameras.action.restartLabel')}
      >
        <RotateCw size={14} />
      </button>
    {/if}

    {#if onrediscover && (camera.status === 'error' || camera.status === 'reconnecting') && normalizeProtocol(camera.protocol) === 'onvif' && camera.stable_id}
      <button
        type="button"
        class="btn btn-ghost p-1.5 text-sky-400"
        onclick={() => onrediscover(camera)}
        title={t('cameras.action.rediscoverLabel')}
        aria-label={t('cameras.action.rediscoverLabel')}
      >
        <WifiOff size={14} />
      </button>
    {/if}

    {#if isPendingActivation && camera.status !== 'recording' && onactivate}
      <button
        type="button"
        class="btn btn-ghost p-1.5 text-amber-400"
        onclick={() => (activateOpen = true)}
        title={t('cameras.activateTitle')}
        aria-label={t('cameras.activate')}
      >
        <AlertCircle size={14} />
      </button>
    {/if}

    <button
      type="button"
      class="btn btn-ghost p-1.5"
      onclick={() => onedit(camera)}
      title={t('cameras.action.editLabel')}
      aria-label={t('cameras.action.editLabel')}
    >
      <Pencil size={14} />
    </button>

    <button
      type="button"
      class="btn btn-ghost p-1.5 th-color-danger"
      onclick={() => ondelete(camera)}
      title={t('cameras.action.archive')}
      aria-label={t('cameras.action.archive')}
    >
      <Trash2 size={14} />
    </button>
  </div>
</div>

{#if activateOpen}
  <div class="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-50" role="dialog" aria-modal="true">
    <div class="card max-w-md w-full p-6">
      <h3 class="text-lg font-medium th-text-primary mb-2">{t('cameras.activateTitle')}</h3>
      <p class="text-sm th-text-secondary mb-4">{t('cameras.activateDescription')}</p>
      <div class="space-y-3">
        <input class="input w-full" placeholder={t('cameras.activateUsername')} bind:value={activateUser} autocomplete="username" />
        <input class="input w-full" type="password" placeholder={t('cameras.activatePassword')} bind:value={activatePass} autocomplete="current-password" />
      </div>
      {#if activateError}
        <p class="text-sm th-color-danger mt-2">{activateError}</p>
      {/if}
      <div class="flex gap-3 justify-end mt-4">
        <button class="btn btn-secondary" onclick={() => (activateOpen = false)} disabled={activateSubmitting}>{t('common.cancel')}</button>
        <button class="btn btn-primary" onclick={submitActivate} disabled={activateSubmitting || !activateUser || !activatePass}>
          {#if activateSubmitting}
            <Loader2 size={14} class="animate-spin" />
          {/if}
          {activateSubmitting ? t('cameras.activateSubmitting') : t('cameras.activate')}
        </button>
      </div>
    </div>
  </div>
{/if}
