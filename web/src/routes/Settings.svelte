<script lang="ts">
  import { onMount, untrack } from 'svelte';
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
    Wifi,
    RotateCcw,
    Globe,
    Users,
    ScrollText,
    DatabaseBackup,
    ChevronDown,
    Monitor,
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
  import WallPanel from './settings/WallPanel.svelte';
  import OnboardingPanel from '$lib/components/OnboardingPanel.svelte';

  // Grouped, task-oriented navigation (#1348). Item ids are the URL contract
  // (#/settings/<id>) and the panel-registration ids used by settingsForm, so
  // they must stay stable even when the presentation changes.
  const SETTINGS_GROUPS = [
    {
      labelKey: 'settings.groups.general',
      items: [
        { id: 'general', labelKey: 'settings.sidebar.general', icon: Settings, components: [GeneralPanel, TLSPanel] },
        { id: 'wall', labelKey: 'settings.sidebar.wall', icon: Monitor, components: [WallPanel] },
        { id: 'about', labelKey: 'settings.sidebar.about', icon: Info, components: [UpdatePanel] },
      ],
    },
    {
      labelKey: 'settings.groups.storageRecording',
      items: [
        { id: 'storage', labelKey: 'settings.sidebar.storage', icon: HardDrive, components: [StoragePanel] },
        { id: 'processing', labelKey: 'settings.sidebar.processing', icon: Film, components: [ProcessingPanel] },
      ],
    },
    {
      labelKey: 'settings.groups.devices',
      items: [
        { id: 'cameras', labelKey: 'settings.sidebar.cameras', icon: Camera, components: [CameraAccessPanel] },
        { id: 'onboarding', labelKey: 'settings.sidebar.onboarding', icon: Wifi, components: [OnboardingPanel], adminOnly: true },
        { id: 'gb28181', labelKey: 'settings.sidebar.gb28181', icon: RadioTower, components: [GB28181Panel] },
        { id: 'doorbell', labelKey: 'settings.sidebar.doorbell', icon: BellRing, components: [DoorbellPanel] },
      ],
    },
    {
      labelKey: 'settings.groups.network',
      items: [
        { id: 'streaming', labelKey: 'settings.sidebar.streaming', icon: Radio, components: [StreamingPanel] },
        { id: 'p2p', labelKey: 'settings.sidebar.p2p', icon: Globe, components: [P2pPanel] },
        { id: 'dlna', labelKey: 'settings.sidebar.dlna', icon: Tv, components: [DlnaPanel] },
      ],
    },
    {
      labelKey: 'settings.groups.intelligence',
      items: [
        { id: 'ai', labelKey: 'settings.sidebar.ai', icon: BrainCircuit, components: [AIPanel] },
        { id: 'notifications', labelKey: 'settings.sidebar.notifications', icon: Bell, components: [NotificationsPanel] },
      ],
    },
    {
      labelKey: 'settings.groups.security',
      items: [
        { id: 'users', labelKey: 'settings.sidebar.users', icon: Users, components: [UsersPanel], adminOnly: true },
        { id: 'audit', labelKey: 'settings.sidebar.audit', icon: ScrollText, components: [AuditPanel], adminOnly: true },
        { id: 'backup', labelKey: 'settings.sidebar.backup', icon: DatabaseBackup, components: [BackupPanel], adminOnly: true },
      ],
    },
  ];

  const ALL_ITEMS = SETTINGS_GROUPS.flatMap((g) => g.items);
  const ADMIN_IDS = new Set(ALL_ITEMS.filter((i) => 'adminOnly' in i && i.adminOnly).map((i) => i.id));
  const LAST_SECTION_KEY = 'mibee_nvr_settings_last_section';
  const SECTION_HASH = new RegExp('^#/settings(?:/([^/?]+))?');

  function isKnownSection(id: string | null | undefined): id is string {
    return !!id && ALL_ITEMS.some((i) => i.id === id);
  }

  function sectionFromHash(): string | null {
    if (typeof window === 'undefined') return null;
    const m = window.location.hash.match(SECTION_HASH);
    return m && isKnownSection(m[1]) ? m[1] : null;
  }

  function storedSection(): string | null {
    if (typeof window === 'undefined') return null;
    try {
      const value = localStorage.getItem(LAST_SECTION_KEY);
      return isKnownSection(value) ? value : null;
    } catch {
      return null;
    }
  }

  function initialSection(): string {
    return sectionFromHash() ?? storedSection() ?? 'general';
  }

  let activeCategory = $state(initialSection());
  // Panels mount on first visit and then stay mounted: switching away must not
  // unregister a panel or drop its edits (#160), but mounting all of them on
  // entry fired a dozen API reads at once (#1348).
  let visited = $state(new Set<string>([untrack(() => activeCategory)]));
  let isAdmin = $state(false);
  let mobileMenuOpen = $state(false);

  let visibleGroups = $derived(
    SETTINGS_GROUPS.map((group) => ({
      labelKey: group.labelKey,
      items: group.items.filter((item) => !('adminOnly' in item && item.adminOnly) || isAdmin),
    })).filter((group) => group.items.length > 0),
  );
  let activeItem = $derived(ALL_ITEMS.find((item) => item.id === activeCategory) ?? ALL_ITEMS[0]);

  function selectCategory(id: string, updateHash = true) {
    if (!isKnownSection(id)) return;
    if (ADMIN_IDS.has(id) && !isAdmin) return;
    activeCategory = id;
    if (!visited.has(id)) visited = new Set([...visited, id]);
    try {
      localStorage.setItem(LAST_SECTION_KEY, id);
    } catch {
      /* private mode */
    }
    mobileMenuOpen = false;
    if (updateHash && window.location.hash !== `#/settings/${id}`) {
      window.location.hash = `#/settings/${id}`;
    }
  }

  let saving = $state(false);
  let showDestructiveConfirm = $state(false);
  let destructiveMessages = $state<string[]>([]);
  let showNavGuard = $state(false);
  let pendingHash = $state('');
  let showResetConfirm = $state(false);

  // Reactive dirty state from coordinator
  let isDirty = $derived(settingsForm.isAnyDirty);
  let dirtySections = $derived(visibleGroups.flatMap((group) => group.items).filter((item) => settingsForm.isDirty(item.id)).length);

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
    showResetConfirm = true;
  }

  function confirmReset() {
    showResetConfirm = false;
    settingsForm.resetAll();
  }

  function confirmNavigation() {
    showNavGuard = false;
    if (pendingHash) window.location.hash = pendingHash;
  }

  function cancelNavigation() {
    showNavGuard = false;
    pendingHash = '';
  }

  onMount(() => {
    if (!sectionFromHash()) {
      window.history.replaceState(null, '', `#/settings/${activeCategory}`);
    }
    try {
      localStorage.setItem(LAST_SECTION_KEY, activeCategory);
    } catch {
      /* private mode */
    }

    void getMe()
      .then((me) => {
        isAdmin = me.role === 'admin';
        if (!isAdmin && ADMIN_IDS.has(activeCategory)) selectCategory('general');
      })
      .catch(() => {
        isAdmin = false;
        if (ADMIN_IDS.has(activeCategory)) selectCategory('general');
      });

    const onHashChange = () => {
      // Section switches never unmount panels, so they cannot lose edits.
      const section = sectionFromHash();
      if (section && section !== activeCategory) selectCategory(section, false);
    };
    // hashchange cannot be cancelled, so guard the click that causes it.
    // beforeunload covers refresh/close; browser back/forward with unsaved
    // edits remains unguardable in this SPA shell.
    const onClick = (e: MouseEvent) => {
      if (!isDirty || showNavGuard) return;
      const anchor = (e.target as HTMLElement | null)?.closest?.('a[href]');
      const href = anchor?.getAttribute('href') ?? '';
      if (!href.startsWith('#/') || href.startsWith('#/settings')) return;
      e.preventDefault();
      e.stopPropagation();
      pendingHash = href;
      showNavGuard = true;
    };
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      if (!isDirty) return;
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('hashchange', onHashChange);
    document.addEventListener('click', onClick, true);
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('hashchange', onHashChange);
      document.removeEventListener('click', onClick, true);
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  });
</script>

<div class="min-h-screen th-bg-primary pt-[68px]">
  <main class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
    <div class="mb-6">
      <h2 class="text-2xl font-bold th-text-primary">{t('settings.title')}</h2>
    </div>

    <div class="flex flex-col md:flex-row gap-6">
      <aside class="md:w-60 shrink-0">
        <!-- Mobile: current section + grouped menu (15 pills do not fit) -->
        <div class="md:hidden mb-3">
          <button
            type="button"
            class="w-full flex items-center justify-between gap-3 px-4 py-3 rounded-xl border th-border th-bg-secondary text-sm font-medium th-text-primary"
            aria-expanded={mobileMenuOpen}
            aria-controls="settings-mobile-nav"
            onclick={() => (mobileMenuOpen = !mobileMenuOpen)}
          >
            <span>{t(activeItem.labelKey)}</span>
            <ChevronDown size={16} class="transition-transform {mobileMenuOpen ? 'rotate-180' : ''}" />
          </button>
          {#if mobileMenuOpen}
            <div id="settings-mobile-nav" class="mt-2 rounded-xl border th-border th-bg-primary shadow-sm p-2 max-h-[60vh] overflow-y-auto">
              {#each visibleGroups as group (group.labelKey)}
                <div class="px-2 pt-2 pb-1 text-[11px] font-semibold uppercase tracking-wider th-text-tertiary" data-settings-group={group.labelKey}>
                  {t(group.labelKey)}
                </div>
                {#each group.items as item (item.id)}
                  {@const Icon = item.icon}
                  <a
                    href={`#/settings/${item.id}`}
                    onclick={() => selectCategory(item.id)}
                    aria-current={activeCategory === item.id ? 'page' : undefined}
                    data-settings-id={item.id}
                    class="flex items-center gap-2.5 px-3 py-2 rounded-lg text-sm transition-colors {activeCategory === item.id
                      ? 'bg-violet-500/10 text-violet-500 font-semibold'
                      : 'th-text-secondary hover:th-bg-hover'}"
                  >
                    <Icon size={16} />
                    <span class="flex-1">{t(item.labelKey)}</span>
                    {#if settingsForm.isDirty(item.id)}
                      <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500" aria-label={t('settings.unsavedChanges')}></span>
                    {/if}
                  </a>
                {/each}
              {/each}
            </div>
          {/if}
        </div>

        <!-- Desktop: grouped, sticky sidebar -->
        <nav class="hidden md:block" aria-label={t('settings.title')}>
          <div class="md:sticky md:top-[84px] flex flex-col gap-5">
            {#each visibleGroups as group (group.labelKey)}
              <div>
                <div class="px-3 pb-1.5 text-[11px] font-semibold uppercase tracking-wider th-text-tertiary" data-settings-group={group.labelKey}>
                  {t(group.labelKey)}
                </div>
                <div class="flex flex-col gap-0.5">
                  {#each group.items as item (item.id)}
                    {@const Icon = item.icon}
                    <a
                      href={`#/settings/${item.id}`}
                      onclick={() => selectCategory(item.id)}
                      aria-current={activeCategory === item.id ? 'page' : undefined}
                      data-settings-id={item.id}
                      class="flex items-center gap-3 px-3 py-2.5 rounded-lg text-sm font-medium transition-colors text-left {activeCategory === item.id
                        ? 'bg-violet-500/10 text-violet-500'
                        : 'th-text-secondary hover:th-bg-hover'}"
                    >
                      <Icon size={18} />
                      <span>{t(item.labelKey)}</span>
                      {#if settingsForm.isDirty(item.id)}
                        <span class="ml-auto h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500" aria-label={t('settings.unsavedChanges')}></span>
                      {/if}
                    </a>
                  {/each}
                </div>
              </div>
            {/each}
          </div>
        </nav>
      </aside>

      <!--
        Right content area (#160 + #1348).

        A panel is mounted on its FIRST visit and then kept mounted, toggled via
        CSS `hidden`. Conditional render on every switch would unmount the
        panel, fire onDestroy -> settingsForm.unregister(panelId), and silently
        drop its dirty predicate, form values and last-saved snapshot. Mounting
        every panel on entry (the old behaviour) preserved state but fired a
        dozen API reads at once; the visited set keeps both properties.
      -->
      <div class="flex-1 min-w-0 space-y-6 pb-24">
        <!-- Each panel sits in its own boundary: one panel throwing must not
             take the whole shell down silently (#1355 class, #1358). -->
        {#each ALL_ITEMS as item (item.id)}
          {#if visited.has(item.id) && (!('adminOnly' in item && item.adminOnly) || isAdmin)}
            <div class={activeCategory === item.id ? '' : 'hidden'} data-settings-panel={item.id}>
              <ErrorBoundary name={`settings-${item.id}`}>
                {#each item.components as Panel}
                  <Panel />
                {/each}
              </ErrorBoundary>
            </div>
          {/if}
        {/each}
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
            {t('settings.unsavedCount', { count: dirtySections })}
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

<!-- Reset-all confirmation -->
{#if showResetConfirm}
  <ConfirmDialog
    title={t('settings.resetTitle')}
    message={t('settings.resetMessage')}
    confirmText={t('settings.reset')}
    onconfirm={confirmReset}
    oncancel={() => (showResetConfirm = false)}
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
