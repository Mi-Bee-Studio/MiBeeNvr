<script lang="ts">
  // Camera picker / wall configuration panel for the surveillance wall —
  // search + online-only filter + grouped section list (mirrors the
  // management page's grouping), selection chips, and the wall capacity /
  // photo-wall / rotation / layout-template chip groups. Extracted from
  // Surveillance.svelte.
  //
  // Selection state is bindable (the parent syncs it from the applied grid
  // and reads it back on apply); wall preferences persist here and mirror
  // into the parent through bindables. Grid-capacity changes stay in the
  // parent (they grow/trim the applied grid), surfaced as a callback.
  import { Search, X, Plus, Settings as SettingsIcon, Save, Trash2 } from 'lucide-svelte';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import {
    setMaxGridCameras, setPhotoWallEnabled, setWallRotationSecs, setWallTemplateId,
    setClassicLayout, setStrictSlotsEnabled,
    CLASSIC_LAYOUTS, WALL_ROTATION_OPTIONS, MAX_GRID_CAMERAS_OPTIONS,
    type ClassicLayout,
  } from '$lib/preferences';
  import { wallGeometry, WALL_TEMPLATES, CLASSIC_GRID_SIZE, type WallTemplate } from '$lib/wall-layouts';
  import {
    listWallPresets, saveWallPreset, deleteWallPreset, MAX_WALL_PRESETS,
    type WallPreset,
  } from '$lib/wall-presets';
  import type { LayoutSource } from '$lib/surveillance-layout';
  import type { Camera } from '$lib/api';

  interface Props {
    allCameras: Camera[];
    registryGroups: string[];
    effectiveMax: number;
    serverBudget: number;
    gridCapacityOptions: number[];
    maxGridCameras: number;
    photoWall: boolean;
    rotationSecs: number;
    wallTemplateId: string;
    classicLayout: ClassicLayout;
    strictSlots: boolean;
    pendingCameraIds: string[];
    /** Active layout source: browser cache or the shared NVR document. */
    layoutSource: LayoutSource;
    /** Bumped by the parent after a server layout replaced the browser copy —
     *  refreshes the preset chips without remounting the panel. */
    presetsVersion: number;
    /** Fired on Apply — the parent rebuilds the grid from pendingCameraIds. */
    onapply: () => void;
    /** Fired on a capacity chip (parent grows/trims the applied grid). */
    onchangecapacity: (n: number) => void;
    /** Fired when a saved wall preset is loaded — the parent applies it. */
    onloadpreset: (preset: WallPreset) => void;
    /** Fired after any wall setting / preset change — the parent mirrors the
     *  layout locally and (when the NVR source is active) saves it server-side. */
    onlayoutchange: () => void;
    /** Fired when the user picks a different layout source. */
    onchangesource: (source: LayoutSource) => void;
    /** Fired on "reload from NVR" — the parent re-fetches the server document. */
    onreloadlayout: () => void;
    /** Fired on Dismiss — the parent closes the panel. */
    ondismiss: () => void;
  }

  let {
    allCameras,
    registryGroups,
    effectiveMax,
    serverBudget,
    gridCapacityOptions,
    maxGridCameras = $bindable(),
    photoWall = $bindable(),
    rotationSecs = $bindable(),
    wallTemplateId = $bindable(),
    classicLayout = $bindable<ClassicLayout>('classic'),
    strictSlots = $bindable(false),
    pendingCameraIds = $bindable(),
    layoutSource,
    presetsVersion,
    onapply,
    onchangecapacity,
    onloadpreset,
    onlayoutchange,
    onchangesource,
    onreloadlayout,
    ondismiss,
  } = $props();

  let configSearch = $state('');
  let onlineOnly = $state(true);

  // Saved wall combinations (max 3). Loaded on mount and refreshed after
  // every save/delete so the chips always mirror localStorage.
  let wallPresets = $state<WallPreset[]>(listWallPresets());
  let presetName = $state('');

  function refreshPresets() {
    wallPresets = listWallPresets();
  }

  // The parent bumps presetsVersion after a server layout replaced the browser
  // mirror (source switch / reload); re-read so the chips stay in sync.
  $effect(() => {
    presetsVersion;
    refreshPresets();
  });

  function handleSavePreset() {
    if (!presetName.trim()) {
      showToast(t('dashboard.presetNameRequired'), 'error');
      return;
    }
    const saved = saveWallPreset({
      name: presetName,
      cameraIds: pendingCameraIds,
      maxGridCameras,
      photoWall,
      rotationSecs,
      wallTemplateId,
    });
    if (!saved) {
      showToast(t('dashboard.presetFull'), 'error');
      return;
    }
    presetName = '';
    refreshPresets();
    showToast(t('dashboard.presetSaved'), 'success');
    onlayoutchange();
  }

  function handleDeletePreset(preset: WallPreset) {
    wallPresets = deleteWallPreset(preset.id);
    showToast(t('dashboard.presetDeleted'), 'success');
    onlayoutchange();
  }

  function handleLoadPreset(preset: WallPreset) {
    onloadpreset(preset);
    showToast(t('dashboard.presetLoaded', { name: preset.name }), 'success');
  }

  function changeWallTemplate(id: string) {
    wallTemplateId = id;
    setWallTemplateId(id);
    onlayoutchange();
  }

  function changeWallRotation(secs: number) {
    rotationSecs = secs;
    setWallRotationSecs(secs);
    onlayoutchange();
  }

  function changeClassicLayout(form: ClassicLayout) {
    classicLayout = form;
    setClassicLayout(form);
    onlayoutchange();
  }

  function toggleStrictSlots(e: Event) {
    strictSlots = (e.currentTarget as HTMLInputElement).checked;
    setStrictSlotsEnabled(strictSlots);
    onlayoutchange();
  }

  function togglePhotoWall() {
    photoWall = !photoWall;
    setPhotoWallEnabled(photoWall);
    onlayoutchange();
  }

  function isCameraOnline(c: Camera): boolean {
    const st = (c.status || '').toLowerCase();
    return st === 'recording' || st === 'active';
  }

  const pickerSections = $derived.by(() => {
    const q = configSearch.trim().toLowerCase();
    const filtered = allCameras.filter(c => {
      if (q) {
        const name = (c.name || '').toLowerCase();
        const group = (c.group || '').trim().toLowerCase();
        const protocol = (c.protocol || '').toLowerCase();
        if (!name.includes(q) && !group.includes(q) && !protocol.includes(q)) return false;
      }
      // Online-only hides OFFLINE cameras, but a selected one stays visible
      // (so the user can always see and uncheck what's already in the grid).
      if (onlineOnly && !isCameraOnline(c) && !pendingCameraIds.includes(c.id)) return false;
      return true;
    });
    const byGroup = new Map<string, Camera[]>();
    for (const c of filtered) {
      const g = (c.group || '').trim();
      if (!byGroup.has(g)) byGroup.set(g, []);
      byGroup.get(g)!.push(c);
    }
    const inRegistry = new Set(registryGroups);
    const derived = [...byGroup.keys()]
      .filter(g => g !== '' && !inRegistry.has(g))
      .sort((a, b) => a.localeCompare(b, 'zh'));
    const sections: { name: string; cameras: Camera[] }[] = [];
    for (const n of registryGroups) {
      const cams = byGroup.get(n);
      if (cams && cams.length > 0) sections.push({ name: n, cameras: cams });
    }
    for (const n of derived) sections.push({ name: n, cameras: byGroup.get(n)! });
    const ungrouped = byGroup.get('');
    if (ungrouped && ungrouped.length > 0) sections.push({ name: '', cameras: ungrouped });
    return sections;
  });

  function addGroupToSelection(name: string): void {
    const sec = pickerSections.find(s => s.name === name);
    if (!sec) return;
    for (const c of sec.cameras) {
      if (pendingCameraIds.length >= effectiveMax) break;
      if (!pendingCameraIds.includes(c.id)) pendingCameraIds = [...pendingCameraIds, c.id];
    }
  }

  function toggleCameraSelection(cameraId: string) {
    if (pendingCameraIds.includes(cameraId)) {
      pendingCameraIds = pendingCameraIds.filter(id => id !== cameraId);
    } else if (pendingCameraIds.length < effectiveMax) {
      pendingCameraIds = [...pendingCameraIds, cameraId];
    }
  }

  function clearPendingSelection(): void {
    pendingCameraIds = [];
  }
</script>

<div class="card p-4 mb-4">
  <div class="mb-2 flex items-center justify-between gap-2">
    <h3 class="text-sm font-semibold th-text-primary">{t('dashboard.selectCameras')}</h3>
    <span class="flex items-center gap-1.5 text-xs th-text-muted">
      <span class="font-semibold {pendingCameraIds.length >= effectiveMax ? 'text-amber-500' : 'th-text-primary'}">{pendingCameraIds.length}</span>
      / {effectiveMax}
      {#if pendingCameraIds.length >= effectiveMax}
        <span class="badge badge-warning">{t('dashboard.selectionFullShort')}</span>
      {/if}
    </span>
  </div>
  <div class="mb-3 h-1 overflow-hidden rounded-full th-bg-tertiary" aria-hidden="true">
    <div class="h-full rounded-full bg-[var(--color-primary)] transition-all" style="width: {Math.min(100, (pendingCameraIds.length / Math.max(effectiveMax, 1)) * 100)}%"></div>
  </div>

  <!-- Selected chips (ordered — grid position order) -->
  {#if pendingCameraIds.length > 0}
    <div class="flex flex-wrap gap-1.5 mb-3">
      {#each pendingCameraIds as id, i (id)}
        {@const chipCam = allCameras.find(c => c.id === id)}
        <span class="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-full bg-[var(--color-primary)] text-white text-xs">
          <span class="opacity-70">{i + 1}.</span>
          {chipCam?.name || id}
          <button
            type="button"
            class="p-0.5 rounded-full hover:bg-white/20 transition-colors"
            onclick={() => toggleCameraSelection(id)}
            aria-label={t('dashboard.removeCamera')}
            title={t('dashboard.removeCamera')}
          >
            <X size={12} />
          </button>
        </span>
      {/each}
    </div>
  {/if}

  {#if pendingCameraIds.length > 1}
    <p class="mb-3 text-[11px] th-text-muted">{t('dashboard.dragHint')}</p>
  {/if}

  <!-- Selection toolbar: find cameras and manage the pending set -->
  <div class="flex flex-wrap items-center gap-2 mb-3">
    <div class="relative flex-1 min-w-[180px]">
      <Search size={14} class="absolute left-2.5 top-1/2 -translate-y-1/2 th-text-muted pointer-events-none" />
      <input
        type="text"
        class="input pl-8 py-1.5 text-sm"
        placeholder={t('dashboard.searchCameras')}
        bind:value={configSearch}
      />
    </div>
    <label class="flex items-center gap-1.5 text-xs th-text-secondary cursor-pointer whitespace-nowrap select-none">
      <input type="checkbox" bind:checked={onlineOnly} class="accent-[var(--color-primary)]" />
      {t('dashboard.onlineOnly')}
    </label>
    <button
      class="btn btn-ghost text-xs px-2 py-1"
      onclick={clearPendingSelection}
      disabled={pendingCameraIds.length === 0}
    >
      {t('dashboard.clearSelection')}
    </button>
  </div>

  <!-- Display settings: preview count, photo wall, rotation and templates -->
  <div class="mb-3 space-y-3 rounded-lg border th-border p-3">
    <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <h4 class="text-xs font-semibold th-text-primary">{t('dashboard.displaySection')}</h4>
      <span class="text-[11px] th-text-muted">{t('dashboard.capacityHint', { budget: serverBudget })}</span>
    </div>
    <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
      <div
        class="flex items-center gap-1.5 text-xs th-text-secondary whitespace-nowrap select-none"
        role="group"
        aria-label={t('dashboard.gridCapacity')}
      >
        <span>{t('dashboard.gridCapacity')}</span>
        <div class="flex items-center gap-1">
          {#each MAX_GRID_CAMERAS_OPTIONS as n (n)}
            {@const overBudget = n > Math.max(serverBudget, CLASSIC_GRID_SIZE)}
            <button
              type="button"
              class="opt-chip {maxGridCameras === n ? 'opt-chip-active' : ''}"
              disabled={overBudget}
              aria-pressed={maxGridCameras === n}
              title={overBudget ? t('dashboard.budgetHint', { budget: serverBudget }) : `${n}`}
              onclick={() => onchangecapacity(n)}
            >{n}</button>
          {/each}
        </div>
      </div>
      {#if maxGridCameras > 4}
        <label
          class="flex items-center gap-1.5 text-xs th-text-secondary cursor-pointer whitespace-nowrap select-none"
          title={t('dashboard.photoWallHint')}
        >
          <input type="checkbox" checked={photoWall} onchange={togglePhotoWall} class="accent-[var(--color-primary)]" />
          {t('dashboard.photoWall')}
        </label>
        {#if photoWall}
          <div
            class="flex items-center gap-1.5 text-xs th-text-secondary whitespace-nowrap select-none"
            role="group"
            aria-label={t('dashboard.wallRotation')}
            title={t('dashboard.wallRotationHint')}
          >
            <span>{t('dashboard.wallRotation')}</span>
            <div class="flex items-center gap-1">
              {#each WALL_ROTATION_OPTIONS as secs (secs)}
                <button
                  type="button"
                  class="opt-chip {rotationSecs === secs ? 'opt-chip-active' : ''}"
                  aria-pressed={rotationSecs === secs}
                  onclick={() => changeWallRotation(secs)}
                >{secs === 0 ? t('dashboard.wallRotation.off') : secs === 300 ? '5min' : `${secs}s`}</button>
              {/each}
            </div>
          </div>
        {/if}
      {:else}
        <!-- Classic-grid form (#1455): arrangement of 2-4 tiles. -->
        <div
          class="flex items-center gap-1.5 text-xs th-text-secondary whitespace-nowrap select-none"
          role="group"
          aria-label={t('dashboard.classicLayout')}
          title={t('dashboard.classicLayoutHint')}
        >
          <span>{t('dashboard.classicLayout')}</span>
          <div class="flex items-center gap-1">
            {#each CLASSIC_LAYOUTS as form (form)}
              <button
                type="button"
                class="opt-chip {classicLayout === form ? 'opt-chip-active' : ''}"
                aria-pressed={classicLayout === form}
                onclick={() => changeClassicLayout(form)}
              >{t('dashboard.classicLayout.' + form)}</button>
            {/each}
          </div>
        </div>
        <label
          class="flex items-center gap-1.5 text-xs th-text-secondary cursor-pointer whitespace-nowrap select-none"
          title={t('dashboard.strictSlotsHint')}
        >
          <input type="checkbox" checked={strictSlots} onchange={toggleStrictSlots} class="accent-[var(--color-primary)]" />
          {t('dashboard.strictSlots')}
        </label>
      {/if}
    </div>
    {#if photoWall && maxGridCameras > 4}
      <!-- Wall layout templates (#1072): chips render live mini
           previews of each template at the CURRENT camera count, so
           what you pick is what you get. -->
      <div class="w-full flex items-center gap-2 flex-wrap">
        <span class="text-xs th-text-secondary whitespace-nowrap" title={t('dashboard.wallLayoutHint')}>{t('dashboard.wallLayout')}</span>
        {#each WALL_TEMPLATES as tpl (tpl.id)}
          {@const previewCount = Math.max(allCameras.length, 6)}
          {@const geom = wallGeometry(tpl as WallTemplate, previewCount)}
          {@const tooFew = previewCount < tpl.minCameras}
          <button
            type="button"
            class="wall-tpl-chip {wallTemplateId === tpl.id ? 'wall-tpl-chip-active' : ''}"
            title={tooFew
              ? `${t(`dashboard.layout.${tpl.id}`)} — ${t('dashboard.layoutMinHint', { count: tpl.minCameras })}`
              : t(`dashboard.layout.${tpl.id}`)}
            aria-label={t(`dashboard.layout.${tpl.id}`)}
            aria-pressed={wallTemplateId === tpl.id}
            disabled={tooFew}
            onclick={() => changeWallTemplate(tpl.id)}
          >
            <span class="wall-tpl-preview" style="grid-template-columns: repeat({geom.cols}, minmax(0, 1fr));">
              {#each geom.placements as p (p.col * 100 + p.row)}
                <span class="wall-tpl-cell wall-tpl-featured" style="grid-column: {p.col} / span 2; grid-row: {p.row} / span 2;"></span>
              {/each}
              {#each Array(Math.max(previewCount - geom.featured, 0)) as _, si (si)}
                <span class="wall-tpl-cell"></span>
              {/each}
            </span>
          </button>
        {/each}
      </div>
    {/if}
    {#if gridCapacityOptions.length < MAX_GRID_CAMERAS_OPTIONS.length}
      <p class="text-[11px] th-text-muted">{t('dashboard.budgetHint', { budget: serverBudget })}</p>
    {/if}
  </div>

  <!-- Layout storage source (#1207): the browser cache is the per-device
       default; the NVR database holds one global document shared by every
       browser. Reload re-reads the server copy without switching sources. -->
  <div class="flex items-center gap-2 mb-3 flex-wrap text-xs">
    <span class="font-semibold th-text-primary">{t('dashboard.layoutSource')}</span>
    <div class="flex items-center gap-1" role="group" aria-label={t('dashboard.layoutSource')}>
      <button
        type="button"
        class="opt-chip {layoutSource === 'local' ? 'opt-chip-active' : ''}"
        aria-pressed={layoutSource === 'local'}
        onclick={() => onchangesource('local')}
      >{t('dashboard.layoutSourceLocal')}</button>
      <button
        type="button"
        class="opt-chip {layoutSource === 'nvr' ? 'opt-chip-active' : ''}"
        aria-pressed={layoutSource === 'nvr'}
        onclick={() => onchangesource('nvr')}
      >{t('dashboard.layoutSourceNvr')}</button>
    </div>
    {#if layoutSource === 'nvr'}
      <button
        type="button"
        class="btn btn-ghost text-xs px-2 py-1"
        onclick={onreloadlayout}
      >{t('dashboard.layoutReload')}</button>
    {/if}
    <span class="text-[11px] th-text-muted">{t('dashboard.layoutSourceHint')}</span>
  </div>

  {#if pendingCameraIds.length >= effectiveMax}
    <p class="mb-2 text-[11px] text-amber-500">{t('dashboard.selectionFull', { max: effectiveMax })}</p>
  {/if}

  <!-- Grouped, filtered camera list -->
  <div class="space-y-0.5 max-h-[50vh] overflow-y-auto mb-4">
    {#each pickerSections as sec (sec.name)}
      <div class="pt-1.5">
        <div class="flex items-center gap-2 px-2 py-1 sticky top-0 bg-[var(--bg-elevated)] z-[1]">
          <span class="text-[11px] font-semibold th-text-secondary tracking-wide">{sec.name || t('cameras.groupUngrouped')}</span>
          <span class="text-[11px] th-text-muted">{sec.cameras.length}</span>
          <div class="flex-1 border-t th-border opacity-50"></div>
          <button
            type="button"
            class="inline-flex items-center gap-0.5 text-[11px] hover:underline disabled:opacity-40 disabled:no-underline"
            style="color: var(--color-primary);"
            disabled={pendingCameraIds.length >= effectiveMax}
            onclick={() => addGroupToSelection(sec.name)}
            title={pendingCameraIds.length >= effectiveMax
              ? t('dashboard.selectionFull', { max: effectiveMax })
              : t('dashboard.addGroupHint')}
          >
            <Plus size={11} />
            {t('dashboard.addGroup')}
          </button>
        </div>
        {#each sec.cameras as camera (camera.id)}
          {@const online = isCameraOnline(camera)}
          <label class="flex items-center gap-2 px-2 py-1.5 rounded-md hover:bg-[var(--bg-tertiary)] cursor-pointer transition-colors">
            <input
              type="checkbox"
              checked={pendingCameraIds.includes(camera.id)}
              onchange={() => toggleCameraSelection(camera.id)}
              disabled={!pendingCameraIds.includes(camera.id) && pendingCameraIds.length >= effectiveMax}
              class="accent-[var(--color-primary)]"
            />
            <span class="w-1.5 h-1.5 rounded-full shrink-0 {online ? 'bg-emerald-500' : 'bg-gray-400'}"
              title={online ? t('cameras.statusRecording') : t('cameras.statusStopped')}></span>
            <span class="text-sm th-text-primary truncate">{camera.name || camera.id}</span>
            <span class="text-xs th-text-muted ml-auto shrink-0">{camera.protocol}</span>
          </label>
        {/each}
      </div>
    {:else}
      <p class="text-xs th-text-muted px-2 py-6 text-center">{t('dashboard.noMatch')}</p>
    {/each}
  </div>

  <!-- Saved wall combinations (max 3): one-click switch between named
       presets. Saving captures the pending selection + the current wall
       settings; loading hands the snapshot to the parent to apply. -->
  <div class="rounded-md border th-border px-3 py-2 mb-3">
    <div class="flex items-center gap-2 mb-2 flex-wrap">
      <span class="text-xs font-semibold th-text-primary">{t('dashboard.presetsTitle')}</span>
      <span class="text-[11px] th-text-muted">{wallPresets.length} / {MAX_WALL_PRESETS}</span>
      <div class="flex-1"></div>
      <input
        type="text"
        class="input py-1 text-xs w-36"
        placeholder={t('dashboard.presetNamePlaceholder')}
        bind:value={presetName}
        maxlength={32}
        onkeydown={(e) => { if (e.key === 'Enter') handleSavePreset(); }}
      />
      <button
        type="button"
        class="btn btn-ghost text-xs px-2 py-1 inline-flex items-center gap-1"
        onclick={handleSavePreset}
        title={t('dashboard.presetFull')}
      >
        <Save size={13} />
        {t('dashboard.presetSave')}
      </button>
    </div>
    {#if wallPresets.length === 0}
      <p class="text-[11px] th-text-muted">{t('dashboard.presetEmpty')}</p>
    {:else}
      <div class="flex flex-wrap gap-1.5">
        {#each wallPresets as preset (preset.id)}
          <span class="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-full bg-[var(--bg-tertiary)] text-xs">
            <button
              type="button"
              class="hover:underline"
              onclick={() => handleLoadPreset(preset)}
              title={t('dashboard.presetLoad')}
            >{preset.name}</button>
            <button
              type="button"
              class="p-0.5 rounded-full hover:bg-[var(--bg-elevated)] transition-colors th-text-muted"
              onclick={() => handleDeletePreset(preset)}
              aria-label={t('dashboard.presetDelete')}
              title={t('dashboard.presetDelete')}
            >
              <Trash2 size={12} />
            </button>
          </span>
        {/each}
      </div>
    {/if}
  </div>

  <div class="flex justify-end gap-2">
    <button
      class="btn btn-ghost text-sm px-3 py-1.5"
      onclick={ondismiss}
    >
      {t('common.dismiss')}
    </button>
    <button
      class="btn btn-primary text-sm px-3 py-1.5"
      onclick={onapply}
    >
      {t('dashboard.apply')} ({pendingCameraIds.length})
    </button>
  </div>
</div>

<style>
  /* In-page replacements for native <select>: embedded webviews render the
     native popup outside the page, where its click targets drift. These rules
     must live in THIS component (Svelte scopes styles per component, so the
     old copies in Surveillance.svelte never applied here). */
  .opt-chip {
    padding: 2px 8px;
    border: 1px solid var(--color-border, rgba(255, 255, 255, 0.14));
    border-radius: var(--radius-md, 6px);
    background: transparent;
    font-size: 11px;
    line-height: 1.4;
    cursor: pointer;
    transition: border-color var(--duration-fast, 120ms) ease;
  }
  .opt-chip:hover:not(:disabled) {
    border-color: var(--color-primary, #8b5cf6);
  }
  .opt-chip:disabled {
    opacity: 0.35;
    cursor: not-allowed;
  }
  .opt-chip-active {
    border-color: var(--color-primary, #8b5cf6);
    background: color-mix(in srgb, var(--color-primary, #8b5cf6) 14%, transparent);
    font-weight: 600;
  }
  .wall-tpl-chip {
    padding: 4px;
    border: 1px solid var(--color-border, rgba(255, 255, 255, 0.14));
    border-radius: var(--radius-md, 6px);
    background: transparent;
    cursor: pointer;
    line-height: 0;
    transition: border-color var(--duration-fast, 120ms) ease;
  }
  .wall-tpl-chip:hover:not(:disabled) {
    border-color: var(--color-primary, #8b5cf6);
  }
  .wall-tpl-chip:disabled {
    opacity: 0.35;
    cursor: not-allowed;
  }
  .wall-tpl-chip-active {
    border-color: var(--color-primary, #8b5cf6);
    box-shadow: 0 0 0 1px var(--color-primary, #8b5cf6);
  }
  .wall-tpl-preview {
    display: grid;
    grid-auto-flow: dense;
    grid-auto-rows: 6px;
    gap: 1px;
    width: 54px;
  }
  .wall-tpl-cell {
    background: var(--color-text-muted, rgba(150, 150, 150, 0.55));
    border-radius: 1px;
    min-width: 0;
  }
  .wall-tpl-featured {
    background: var(--color-primary, #8b5cf6);
  }
</style>
