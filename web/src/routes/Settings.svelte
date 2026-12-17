<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { settingsForm } from '$lib/settings/settings-form.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import ErrorBoundary from '$lib/components/ErrorBoundary.svelte';
  import {
    Settings,
    HardDrive,
    Camera,
    Radio,
    RadioTower,
    BellRing,
    Bell,
    Tv,
    BrainCircuit,
    Film,
    Info,
    Save,
    RotateCcw,
    Globe,
    Users,
    ScrollText,
    DatabaseBackup,
  } from 'lucide-svelte';
  import { getMe } from '$lib/api';

  import GeneralPanel from './settings/GeneralPanel.svelte';
  import TLSPanel from './settings/TLSPanel.svelte';
  import StoragePanel from './settings/StoragePanel.svelte';
  import CameraAccessPanel from './settings/CameraAccessPanel.svelte';
  import StreamingPanel from './settings/StreamingPanel.svelte';
  import GB28181Panel from './settings/GB28181Panel.svelte';
  import DoorbellPanel from './settings/DoorbellPanel.svelte';
  import DlnaPanel from './settings/DlnaPanel.svelte';
  import NotificationsPanel from './settings/NotificationsPanel.svelte';
  import AIPanel from './settings/AIPanel.svelte';
  import ProcessingPanel from './settings/ProcessingPanel.svelte';
  import UpdatePanel from './settings/UpdatePanel.svelte';
  import P2pPanel from './settings/P2pPanel.svelte';
  import UsersPanel from './settings/UsersPanel.svelte';
  import AuditPanel from './settings/AuditPanel.svelte';
  import BackupPanel from './settings/BackupPanel.svelte';

  let activeCategory = $state('general');

  // Account management, audit history and backup/restore are admin surfaces
  // (the backend enforces this independently — hiding is UX only).
  let isAdmin = $state(false);
  onMount(async () => {
    try {
      const me = await getMe();
      isAdmin = me.role === 'admin';
    } catch {
      isAdmin = false;
    }
  });

  let categories = $derived([
    { id: 'general', label: t('settings.sidebar.general'), icon: Settings },
    { id: 'storage', label: t('settings.sidebar.storage'), icon: HardDrive },
    { id: 'cameras', label: t('settings.sidebar.cameras'), icon: Camera },
    { id: 'streaming', label: t('settings.sidebar.streaming'), icon: Radio },
    { id: 'gb28181', label: t('settings.sidebar.gb28181'), icon: RadioTower },
    { id: 'doorbell', label: t('settings.sidebar.doorbell'), icon: BellRing },
    { id: 'dlna', label: t('settings.sidebar.dlna'), icon: Tv },
    { id: 'notifications', label: t('settings.sidebar.notifications'), icon: Bell },
    { id: 'p2p', label: t('settings.sidebar.p2p'), icon: Globe },
    { id: 'ai', label: t('settings.sidebar.ai'), icon: BrainCircuit },
    { id: 'processing', label: t('settings.sidebar.processing'), icon: Film },
    ...(isAdmin
      ? [
          { id: 'users', label: t('settings.sidebar.users'), icon: Users },
          { id: 'audit', label: t('settings.sidebar.audit'), icon: ScrollText },
          { id: 'backup', label: t('settings.sidebar.backup'), icon: DatabaseBackup },
        ]
      : []),
    { id: 'about', label: t('settings.sidebar.about'), icon: Info },
  ]);

  let saving = $state(false);
  let showDestructiveConfirm = $state(false);
  let destructiveMessages = $state<string[]>([]);
  let showNavGuard = $state(false);
  let pendingHash = $state('');

  // Reactive dirty state from coordinator
  let isDirty = $derived(settingsForm.isAnyDirty);

  async function handleSave() {
    // Check for destructive changes first
    const warnings = settingsForm.getDestructiveWarnings();
    if (warnings.length > 0) {
      destructiveMessages = warnings;
      showDestructiveConfirm = true;
      return;
    }
    await performSave();
  }

  async function performSave() {
    saving = true;
    try {
      await settingsForm.saveAll();
      showToast(t('settings.saved'), 'success');
    } catch (e) {
      showToast(e instanceof Error ? e.message : t('common.failedSaveSettings'), 'error');
    } finally {
      saving = false;
    }
  }

  function confirmDestructiveSave() {
    showDestructiveConfirm = false;
    performSave();
  }

  function cancelDestructiveSave() {
    showDestructiveConfirm = false;
  }

  function handleReset() {
    settingsForm.resetAll();
  }

  // Navigation guard — intercept hash change when dirty
  function handleHashChange(e: HashChangeEvent) {
    if (isDirty && !showNavGuard) {
      e.preventDefault();
      pendingHash = window.location.hash;
      showNavGuard = true;
    }
  }

  function confirmNavigation() {
    showNavGuard = false;
    window.removeEventListener('hashchange', handleHashChange);
    if (pendingHash) window.location.hash = pendingHash;
    window.addEventListener('hashchange', handleHashChange);
  }

  function cancelNavigation() {
    showNavGuard = false;
    pendingHash = '';
  }

  window.addEventListener('hashchange', handleHashChange);
  onDestroy(() => {
    window.removeEventListener('hashchange', handleHashChange);
  });
</script>

<div class="min-h-screen th-bg-primary pt-[68px]">
  <main class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
    <div class="mb-6">
      <h2 class="text-2xl font-bold th-text-primary">{t('settings.title')}</h2>
    </div>

    <div class="flex flex-col md:flex-row gap-6">
      <!-- Left sidebar (desktop) / horizontal scroll (mobile) -->
      <nav class="md:w-56 shrink-0" role="navigation" aria-label={t('settings.title')}>
        <!-- Mobile: horizontal scroll tabs -->
        <div class="md:hidden flex gap-2 overflow-x-auto pb-2 mb-2">
          {#each categories as cat (cat.id)}
            {@const Icon = cat.icon}
            <button
              class="flex items-center gap-1.5 px-3 py-2 rounded-lg text-sm font-medium whitespace-nowrap transition-colors {activeCategory === cat.id ? 'bg-blue-600 text-white' : 'th-bg-hover th-text-secondary'}"
              onclick={() => (activeCategory = cat.id)}
            >
              <Icon size={16} />
              {cat.label}
            </button>
          {/each}
        </div>
        <!-- Desktop: vertical sidebar -->
        <div class="hidden md:flex flex-col gap-1">
          {#each categories as cat (cat.id)}
            {@const Icon = cat.icon}
            <button
              class="flex items-center gap-3 px-4 py-2.5 rounded-lg text-sm font-medium transition-colors text-left {activeCategory === cat.id ? 'bg-blue-50 dark:bg-blue-950/40 text-blue-600 dark:text-blue-400' : 'th-text-secondary hover:th-bg-hover'}"
              onclick={() => (activeCategory = cat.id)}
            >
              <Icon size={18} />
              {cat.label}
            </button>
          {/each}
        </div>
      </nav>

      <!--
        Right content area (#160 fix).

        All panels are MOUNTED SIMULTANEOUSLY and toggled via CSS
        `hidden`, NOT conditionally rendered with `{#if}`. This is deliberate:

          - Conditional render (`{#if activeCategory === 'general'}`) unmounts
            the inactive panel → fires its `onDestroy` → calls
            `settingsForm.unregister(panelId)` → the panel's dirty predicate,
            unsaved form values, and last-saved snapshot are dropped from the
            coordinator. Switching back remounts it from scratch (fresh
            `loadSettings()`), so any edits made before the switch are silently
            lost. This broke the unified-save promise (#159): users expect a
            single Save at the bottom to persist every category's edits.

          - Keeping every panel mounted means `onDestroy` never fires while the
            user navigates between categories, so each panel's registration —
            and its in-progress edits — survive the switch. The unified Save bar
            then sees the accumulated dirty state across all panels at once.

        Trade-off: all panels load their API data on first mount. This is a few
        extra GETs on the Settings page entry (one-time, idempotent), well
        within the RPi-3B budget. Panels already guard their fetches with
        loading states, and these are read-only config reads (no per-frame or
        streaming cost). The alternative — lifting form state into the
        coordinator — is a larger rewrite for no user-facing benefit.
      -->
      <div class="flex-1 min-w-0 space-y-6 pb-24">
        <!-- Each panel sits in its own boundary: one panel throwing must not
             take the whole shell down silently (#1355 class, #1358). -->
        <div class={activeCategory === 'general' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-general">
            <GeneralPanel />
            <TLSPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'storage' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-storage">
            <StoragePanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'cameras' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-cameras">
            <CameraAccessPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'streaming' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-streaming">
            <StreamingPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'gb28181' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-gb28181">
            <GB28181Panel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'doorbell' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-doorbell">
            <DoorbellPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'dlna' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-dlna">
            <DlnaPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'notifications' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-notifications">
            <NotificationsPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'ai' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-ai">
            <AIPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'p2p' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-p2p">
            <P2pPanel />
          </ErrorBoundary>
        </div>
        <div class={activeCategory === 'processing' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-processing">
            <ProcessingPanel />
          </ErrorBoundary>
        </div>
        {#if isAdmin}
          <div class={activeCategory === 'users' ? '' : 'hidden'}>
            <ErrorBoundary name="settings-users">
              <UsersPanel />
            </ErrorBoundary>
          </div>
          <div class={activeCategory === 'audit' ? '' : 'hidden'}>
            <ErrorBoundary name="settings-audit">
              <AuditPanel />
            </ErrorBoundary>
          </div>
          <div class={activeCategory === 'backup' ? '' : 'hidden'}>
            <ErrorBoundary name="settings-backup">
              <BackupPanel />
            </ErrorBoundary>
          </div>
        {/if}
        <div class={activeCategory === 'about' ? '' : 'hidden'}>
          <ErrorBoundary name="settings-about">
            <UpdatePanel />
          </ErrorBoundary>
        </div>
      </div>
    </div>
  </main>

  <!-- Sticky bottom save bar -->
  {#if isDirty || saving}
    <div class="fixed bottom-0 left-0 right-0 z-40 border-t th-border th-bg-primary shadow-lg">
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-3 flex items-center justify-between gap-4">
        <span class="text-sm th-text-secondary">
          {#if saving}
            {t('settings.saving')}
          {:else}
            {t('settings.unsavedChanges')}
          {/if}
        </span>
        <div class="flex items-center gap-3">
          <button class="btn btn-ghost btn-sm" onclick={handleReset} disabled={saving}>
            <RotateCcw size={14} />
            {t('settings.reset')}
          </button>
          <button class="btn btn-primary btn-sm" onclick={handleSave} disabled={saving}>
            {#if saving}
              <span class="spinner mr-1"></span>
            {:else}
              <Save size={14} />
            {/if}
            {t('settings.save')}
          </button>
        </div>
      </div>
    </div>
  {/if}
</div>

<!-- Destructive change confirmation -->
{#if showDestructiveConfirm}
  <ConfirmDialog
    title={t('settings.confirmSaveTitle')}
    message={destructiveMessages.join('\n\n')}
    confirmText={t('settings.confirmSave')}
    onconfirm={confirmDestructiveSave}
    oncancel={cancelDestructiveSave}
    variant="danger"
  />
{/if}

<!-- Unsaved changes navigation guard -->
{#if showNavGuard}
  <ConfirmDialog
    title={t('settings.unsavedTitle')}
    message={t('settings.unsavedMessage')}
    confirmText={t('settings.unsavedDiscard')}
    onconfirm={confirmNavigation}
    oncancel={cancelNavigation}
    variant="danger"
  />
{/if}
