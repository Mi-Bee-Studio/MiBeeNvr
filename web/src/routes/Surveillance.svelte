<script lang="ts">
  import { onMount, setContext } from 'svelte';
  import { getDashboardCameras, getAuthHeader, listProtocols, getCameraProtocols, DEFAULT_PROTOCOLS, buildProtocolsMap, normalizeProtocol, getProtocolCapabilities, getHealthCameras, listCameraGroups, getStreamingSettings, HLS_MAX_STREAMS_FALLBACK, API_BASE, getSurveillanceLayout, saveSurveillanceLayout } from '$lib/api';
  import type { Camera, ProtocolInfo, CameraProtocolsResponse } from '$lib/api';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { Loader2, AlertCircle, Video, VideoOff, X, Settings, ImageOff, CircleCheck, CirclePause, Search, Plus, GripVertical, Maximize, Minimize } from 'lucide-svelte';
  import PtzControl from '$lib/components/PtzControl.svelte';
  import CameraPickerPanel from '$lib/components/surveillance/CameraPickerPanel.svelte';
  import CameraPlayer from '$lib/components/CameraPlayer.svelte';
  import { formatDate } from '$lib/format';
  import { createSnapshotManager } from '$lib/snapshot';
  import { createPlayerOrchestrator, makeRegistration, type PlayerOrchestrator } from '$lib/player/orchestrator.svelte';
  import { probeCaps } from '$lib/player/capabilities-cache';
  import { isAudioCapable, type ProtocolsResponse } from '$lib/stream-selection';
  import { getCameraProtocolOverride, getMaxGridCameras, setMaxGridCameras, isPhotoWallEnabled, setPhotoWallEnabled, getWallRotationSecs, setWallRotationSecs, WALL_ROTATION_OPTIONS, MAX_GRID_CAMERAS_OPTIONS, MAX_GRID_CAMERAS_DEFAULT, getWallTemplateId, setWallTemplateId, getClassicLayout, setClassicLayout, isStrictSlotsEnabled, setStrictSlotsEnabled, type ClassicLayout } from '$lib/preferences';
  import { WALL_TEMPLATES, wallGeometry, getWallTemplate, tileQualityFor, wallRowEstimate, fillSelection, CLASSIC_GRID_SIZE, type WallTemplate } from '$lib/wall-layouts';
  import { getGridQuality, toggleGridQuality } from '$lib/stream-quality.svelte';
  import { computeWallFit, WALL_GAP_DEFAULT } from '$lib/wall-fit';
  import { isWallMode, setWallKiosk, isAppChromeHidden, isWallToolbarHidden, setWallFullscreen, isWallLowPower } from '$lib/wall-mode.svelte';
  import { isRouteSuspended } from '$lib/page-lifecycle.svelte';
  import type { WallPreset } from '$lib/wall-presets';
  import { listWallPresets } from '$lib/wall-presets';
  import {
    createLayoutSaver,
    getLayoutSource,
    loadLocalCameraIds,
    normalizeServerLayout,
    saveLocalCameraIds,
    setLayoutSource,
    writeLocalLayout,
    type LayoutSource,
    type SurveillanceLayout,
  } from '$lib/surveillance-layout';

  let cameras = $state<Camera[]>([]);
  let loading = $state(true);
  let error = $state('');
  let expandedCameraId = $state<string | null>(null);

  // --- Dedicated screen (wall / kiosk) mode ---
  // The viewport drives the fitted grid; it is read only in wall mode, so a
  // normal browser window keeps the existing responsive tiers untouched.
  let viewport = $state({ width: window.innerWidth, height: window.innerHeight });

  // Drag-and-drop reorder state. We use a handle-initiated drag so it
  // doesn't collide with click/dblclick-to-expand. draggedIndex marks the
  // cell being dragged; dragOverIndex marks the cell under the cursor (for
  // the drop-target highlight). Both null when no drag is in progress.
  let draggedIndex = $state<number | null>(null);
  let dragOverIndex = $state<number | null>(null);

  // Page Visibility — pause/resume all players when tab hidden/visible
  let tabVisible = $state(true);
  // Route keep-alive suspension (#perf D①): true while this page is mounted
  // but hidden behind another keep-alive page. Feeds both the orchestrator
  // (degrade/upgrade hold) and the players (stream release via tabVisible).
  let routeSuspended = $derived(isRouteSuspended('surveillance'));

  let ptzOpenIndex = $state(-1);

  let allCameras = $state<Camera[]>([]);
  let configOpen = $state(false);
  let selectedCameraIds = $state<string[]>([]);
  let pendingCameraIds = $state<string[]>([]);

  // --- Grid wall capacity (#1072) ---
  // The preview count is an explicit opt-in above the calibrated default of 4
  // (RPi-class reference machine). The server's HLS preview budget further
  // clamps what this browser may pick: tiles on the HLS degrade path — plus
  // LiveView, expand and mobile clients — share that global budget, and
  // overbooking it triggers LRU eviction churn.
  let maxGridCameras = $state(getMaxGridCameras());
  let photoWall = $state(isPhotoWallEnabled());
  // Classic-grid form + strict slots (#1455): how 2-4 tiles arrange and
  // whether the tier's geometry holds with placeholder tiles.
  let classicLayout = $state<ClassicLayout>(getClassicLayout());
  let strictSlots = $state(isStrictSlotsEnabled());
  let serverBudget = $state(HLS_MAX_STREAMS_FALLBACK);

  // Featured-tile rotation (#1072 P1): default off; hovering any featured
  // tile pauses it, and it never runs while the picker or expand view is up.
  let rotationSecs = $state(getWallRotationSecs());
  let rotationPaused = $state(false);

  // Photo-wall layout template (#1072): which anchor pattern the featured
  // 2×2 tiles use (top-left hero, corners, centered, dual, triple). The
  // geometry (columns + featured placements) is derived per camera count.
  let wallTemplateId = $state(getWallTemplateId());

  // Advance the carousel: the featured cameras move to the back, the next
  // ones take the 2×2 slots. Deliberately NOT persisted — rotation is a
  // view-layer cycle; the saved selection order stays what the user picked
  // (and what drag-and-drop reorders persist).
  function rotateFeatured() {
    if (cameras.length <= 1) return;
    cameras = [...cameras.slice(1), cameras[0]];
  }

  const gridCapacityOptions = $derived(
    MAX_GRID_CAMERAS_OPTIONS.filter((o) => o <= Math.max(serverBudget, CLASSIC_GRID_SIZE)),
  );
  const effectiveMax = $derived(
    Math.min(maxGridCameras, gridCapacityOptions[gridCapacityOptions.length - 1] ?? MAX_GRID_CAMERAS_DEFAULT),
  );
  // The photo-wall layout only exists above 4 tiles — at or below that the
  // classic grid (including the 1-big-2-small 3-tile form) is the better view.
  const photoWallActive = $derived(photoWall && cameras.length > 4 && !expandedCameraId);

  // Saved template might need more cameras than are currently selected
  // (e.g. triple wants ≥9); fall back to the plain hero in that case.
  const activeWallTemplate = $derived.by<WallTemplate>(() => {
    const tpl = getWallTemplate(wallTemplateId);
    return cameras.length >= tpl.minCameras ? tpl : WALL_TEMPLATES[0];
  });
  const wallGeom = $derived(
    photoWallActive ? wallGeometry(activeWallTemplate, cameras.length) : null,
  );
  // How many leading tiles are featured 2×2 — drives quality clamping and
  // the rotation hover-pause (uniform >4 grids keep the single featured tile).
  const featuredTileCount = $derived(photoWallActive ? activeWallTemplate.featured : 1);

  // Wall mode = kiosk (launcher) or browser fullscreen. The chrome auto-hides
  // on the wall; the fitted grid uses the whole screen and letterboxes itself
  // instead of stretching any tile.
  const wallModeActive = $derived(isWallMode());
  const chromeHidden = $derived(isAppChromeHidden('/surveillance'));
  const toolbarHidden = $derived(isWallToolbarHidden());
  // The picker needs the normal layout to be usable, so fitting pauses while
  // it is open.
  const wallFitActive = $derived(wallModeActive && !configOpen);
  const wallFit = $derived(
    computeWallFit({
      count: cameras.length,
      viewport,
      insetTop: chromeHidden ? 0 : 68,
      insetBottom: 8,
      insetX: 8,
      gap: WALL_GAP_DEFAULT,
      photoWall:
        photoWallActive && wallGeom
          ? {
              cols: wallGeom.cols,
              rows: wallRowEstimate(wallGeom.cols, activeWallTemplate.featured, cameras.length),
            }
          : null,
      expanded: expandedCameraId !== null,
    }),
  );
  // Per-tile throttling is opt-in (Settings → Surveillance wall → Low-power)
  // and only matters once the wall is denser than the classic four: below that
  // everything stays live (the calibrated default).
  const wallThrottle = $derived(wallFitActive && cameras.length > CLASSIC_GRID_SIZE && isWallLowPower());

  $effect(() => {
    if (rotationSecs <= 0 || !photoWallActive || rotationPaused || !tabVisible || routeSuspended || expandedCameraId || configOpen) return;
    const timer = setInterval(rotateFeatured, rotationSecs * 1000);
    return () => clearInterval(timer);
  });

  function changeGridCapacity(n: number) {
    const prev = maxGridCameras;
    maxGridCameras = n;
    setMaxGridCameras(n);
    // Raising the tier grows the grid with it. Lowering trims the selection
    // (the clamp effect below persists the trim), so without the symmetric
    // fill the tile count sticks at the old value after a round trip —
    // exactly "the preview count can't be changed" from the user's side.
    if (n > prev) fillGridTo(n);
    if (n <= 4) {
      photoWall = false;
      setPhotoWallEnabled(false);
    }
    if (pendingCameraIds.length > n) pendingCameraIds = pendingCameraIds.slice(0, n);
    // Mirror + (in NVR mode) persist the new capacity. The clamp effect below
    // queues another save if the trim shrinks the applied selection.
    persistLayout();
  }

  function togglePhotoWall() {
    photoWall = !photoWall;
    setPhotoWallEnabled(photoWall);
    persistLayout();
  }

  // Grow the applied grid up to a raised tier: pick from the full camera
  // list (online first, dead tiles excluded — fillSelection), persist the
  // new selection, and give the newcomers the same registration treatment
  // as the initial load (orchestrator chain now, protocol rankings async).
  function fillGridTo(n: number): void {
    const currentIds = cameras.map((c) => c.id);
    const nextIds = fillSelection(currentIds, allCameras, n);
    const addedIds = nextIds.filter((id) => !currentIds.includes(id));
    if (!addedIds.length) return;
    const byId = new Map(allCameras.map((c) => [c.id, c]));
    const added = addedIds.map((id) => byId.get(id)).filter((c): c is Camera => c !== undefined);
    if (!added.length) return;
    cameras = [...cameras, ...added];
    selectedCameraIds = cameras.map((c) => c.id);
    pendingCameraIds = [...selectedCameraIds];
    persistLayout();
    syncOrchestrator();
    void refreshCameraProtocols(addedIds);
  }

  // Whenever the effective cap shrinks (budget fetched late, capacity lowered,
  // or a saved selection larger than the cap), trim the applied grid from the
  // tail and persist. Dropped cameras release their orchestrator registration.
  $effect(() => {
    if (cameras.length > effectiveMax) {
      const dropped = cameras.slice(effectiveMax);
      cameras = cameras.slice(0, effectiveMax);
      selectedCameraIds = cameras.map((c) => c.id);
      if (pendingCameraIds.length > effectiveMax) pendingCameraIds = pendingCameraIds.slice(0, effectiveMax);
      persistLayout();
      for (const c of dropped) orchestrator.unregisterCamera(c.id);
    }
  });

  // Snapshot state
  let snapshotUrls = $state<Record<string, string>>({});
  let snapshotLoading = $state<Record<string, boolean>>({});
  let snapshotTransientErrors = $state<Record<string, boolean>>({});
  let healthScores = $state<Record<string, number>>({});

  // Snapshot manager — handles fetch, interval, and cleanup lifecycle
  const snapshotMgr = createSnapshotManager({
    intervalMs: 3000,
    getAuthHeader,
    onUrlUpdate: (id, url) => { snapshotUrls[id] = url; },
    onUrlRevoke: (id) => {
      if (snapshotUrls[id]) { URL.revokeObjectURL(snapshotUrls[id]); delete snapshotUrls[id]; }
    },
    onLoadingChange: (id, val) => { snapshotLoading[id] = val; },
    onErrorChange: (id, val) => {
      if (val) { snapshotTransientErrors[id] = true; } else { delete snapshotTransientErrors[id]; }
    },
    onUnsupported: (id) => { /* tracked internally by manager */ },
  });

  // Protocol capabilities for capability-based checks
  let protocolsMap = $state<Map<string, ProtocolInfo>>(buildProtocolsMap(DEFAULT_PROTOCOLS));

  // --- Layout persistence source (#1207) ---
  // The wall layout lives in this browser's cache by default. The optional NVR
  // source stores one global document in SQLite (GET/PUT /api/ui/layout) and
  // shares it across every browser; the local copy is always kept as a mirror
  // so switching back to "local" loses nothing. Saves are debounced and
  // last-write-wins (user-ruled 2026-11-29).
  let layoutSource = $state<LayoutSource>(getLayoutSource());
  let presetsVersion = $state(0);
  let layoutSaveErrorShown = false;
  const layoutSaver = createLayoutSaver({
    save: (doc) => saveSurveillanceLayout(doc),
    onError: (e) => {
      console.warn('Failed to save the layout to the NVR:', e);
      if (layoutSaveErrorShown) return;
      layoutSaveErrorShown = true;
      showToast(t('dashboard.layoutSaveFailed'), 'error');
    },
  });

  function currentLayout(): SurveillanceLayout {
    return {
      cameraIds: [...selectedCameraIds],
      maxGridCameras,
      photoWall,
      rotationSecs,
      wallTemplateId,
      presets: listWallPresets(),
      classicLayout,
      strictSlots,
    };
  }

  // Persist after every user edit: always into the browser mirror, and into
  // the NVR document when that source is active (debounced by the saver).
  function persistLayout(): void {
    const doc = currentLayout();
    writeLocalLayout(doc);
    if (layoutSource === 'nvr') layoutSaver.queue(doc);
  }

  // Wall-settings half of a document (capacity / photo wall / rotation /
  // template). Camera ids are applied separately because on mount the camera
  // list has not been fetched yet.
  function applyLayoutSettings(layout: SurveillanceLayout): void {
    maxGridCameras = layout.maxGridCameras;
    photoWall = layout.photoWall;
    rotationSecs = layout.rotationSecs;
    wallTemplateId = layout.wallTemplateId;
    classicLayout = layout.classicLayout;
    strictSlots = layout.strictSlots;
  }

  // Grid half of a document: map saved ids onto the live camera list (stale
  // ids from archived cameras are dropped, like the local path does), cap to
  // the document's capacity, then re-register with the orchestrator.
  function applyLayoutCameraIds(layout: SurveillanceLayout): void {
    const previousIds = [...selectedCameraIds];
    const available = new Map(allCameras.map((c) => [c.id, c]));
    const valid = layout.cameraIds
      .map((id) => available.get(id))
      .filter((c): c is Camera => c !== undefined)
      .slice(0, layout.maxGridCameras);
    // Every saved id may be stale — fall back to the default wall instead of
    // rendering an empty page.
    const initial = valid.length > 0
      ? valid
      : allCameras.slice(0, Math.min(4, layout.maxGridCameras));
    cameras = initial;
    selectedCameraIds = initial.map((c) => c.id);
    pendingCameraIds = [...selectedCameraIds];
    // Keep the mirror accurate after stale ids were filtered out.
    saveLocalCameraIds(selectedCameraIds);
    const newIds = new Set(selectedCameraIds);
    for (const id of previousIds) {
      if (!newIds.has(id)) orchestrator.unregisterCamera(id);
    }
    syncOrchestrator();
    void refreshCameraProtocols(selectedCameraIds);
  }

  // Replace the wall with a document loaded from the NVR, mirroring it into
  // the browser cache so switching back to "local" keeps it. A document that
  // references cameras this NVR no longer has is healed on the server too.
  function applyServerLayout(layout: SurveillanceLayout): void {
    writeLocalLayout(layout);
    applyLayoutSettings(layout);
    applyLayoutCameraIds(layout);
    presetsVersion += 1;
    const stale = layout.cameraIds.length !== selectedCameraIds.length
      || layout.cameraIds.some((id, i) => id !== selectedCameraIds[i]);
    if (stale) layoutSaver.queue(currentLayout());
  }

  // Re-read the shared NVR document. `seedIfEmpty` distinguishes the source
  // switch (an empty server is seeded from the current wall) from the manual
  // "reload" action (an empty server just reports that nothing is saved).
  async function reloadLayoutFromServer(seedIfEmpty: boolean): Promise<void> {
    try {
      const resp = await getSurveillanceLayout();
      const layout = resp.layout ? normalizeServerLayout(resp.layout) : null;
      if (layout) {
        applyServerLayout(layout);
        showToast(t('dashboard.layoutLoaded'), 'success');
        return;
      }
      if (seedIfEmpty) {
        const doc = currentLayout();
        writeLocalLayout(doc);
        await saveSurveillanceLayout(doc);
        showToast(t('dashboard.layoutSeeded'), 'success');
        return;
      }
      showToast(t('dashboard.layoutEmpty'), 'info');
    } catch (e) {
      console.warn('Failed to load the NVR layout:', e);
      layoutSaver.cancel();
      layoutSource = 'local';
      setLayoutSource('local');
      showToast(t('dashboard.layoutLoadFailed'), 'warning');
    }
  }

  // Switch between this browser's cache and the shared NVR document. The
  // browser mirror is always current, so going back to "local" never loses
  // anything; going to "nvr" loads the server copy (seeding it when empty).
  function changeLayoutSource(source: LayoutSource): void {
    if (source === layoutSource) return;
    layoutSource = source;
    setLayoutSource(source);
    if (source === 'local') {
      layoutSaver.cancel();
      showToast(t('dashboard.layoutSwitchedLocal'), 'info');
      return;
    }
    void reloadLayoutFromServer(true);
  }

  // Per-camera protocol responses from GET /api/cameras/{id}/protocols.
  // Keyed by camera id. Fetched in parallel on mount and whenever the grid
  // selection changes; null means "not yet fetched or fetch failed" (the
  // orchestrator's buildCandidateChain then falls back to the universal HLS
  // candidate). This is what lets the grid auto-select the best protocol PER
  // CAMERA instead of applying one global protocol to a mixed fleet.
  let cameraProtocols = $state<Map<string, CameraProtocolsResponse | null>>(new Map());

  // Player orchestrator — owns per-camera protocol chains, adaptive degrade/
  // upgrade decisions, and the reconnect coordinator (thundering-herd control).
  // Provided to CameraPlayer (and thus every player component) via context.
  // WasmPlayer is now lazy-loaded INSIDE CameraPlayer on first wasm mount, so
  // this route does not manage the chunk import.
  const orchestrator: PlayerOrchestrator = createPlayerOrchestrator();
  setContext('player-orchestrator', orchestrator);

  // Surface orchestrator mode changes (degrade/upgrade) as toasts so the user
  // understands why a camera's protocol just changed.
  const _orchUnsub = orchestrator.onModeChange((cameraId, _from, to, reason) => {
    const cam = allCameras.find((c) => c.id === cameraId);
    const name = cam?.name || cameraId;
    if (reason === 'upgrade-reverted') {
      showToast(t('surveillance.upgradeReverted', { camera: name, protocol: protocolLabel(to) }), 'warning');
    } else if (reason.startsWith('upgrade')) {
      showToast(t('surveillance.upgraded', { camera: name, protocol: protocolLabel(to) }), 'success');
    } else {
      showToast(t('surveillance.protocolFallback', { protocol: protocolLabel(to) }), 'info');
    }
  });

  function protocolLabel(mode: string): string {
    switch (mode) {
      case 'wasm': return 'WebCodecs';
      case 'webrtc': return 'WebRTC';
      case 'flv': return 'FLV';
      case 'hls': return 'HLS';
      case 'mjpeg': return 'MJPEG';
      default: return mode;
    }
  }

  let registryGroups = $state<string[]>([]);

  function applyCameraSelection() {
    selectedCameraIds = [...pendingCameraIds];
    persistLayout();
    const available = new Map(allCameras.map(c => [c.id, c]));
    const filtered = selectedCameraIds
      .map(id => available.get(id))
      .filter((c): c is Camera => c !== undefined);
    cameras = filtered;
    configOpen = false;
    // Unregister cameras that left the grid (clears their orchestrator timers/
    // cooldowns) and register the new set fresh. A camera demoted in a prior
    // session starts at the head of its chain again.
    const newIds = new Set(filtered.map((c) => c.id));
    for (const id of [...selectedCameraIds, ...pendingCameraIds]) {
      if (!newIds.has(id)) orchestrator.unregisterCamera(id);
    }
    syncOrchestrator();
    // Fetch per-camera protocol rankings for the newly selected cameras. This
    // is what drives auto-selection; runs in parallel and never blocks render.
    // (refreshCameraProtocols calls syncOrchestrator again once responses land.)
    void refreshCameraProtocols(filtered.map((c) => c.id));
  }

  // Load a saved wall combination: restore the camera selection AND the wall
  // settings captured with it, then apply exactly like a manual Apply (same
  // unregister/register + protocol refresh discipline). Settings are written
  // through their preference setters so localStorage stays consistent with
  // what the grid renders. Cameras that no longer exist are dropped.
  function loadWallPreset(preset: WallPreset) {
    const previousIds = [...selectedCameraIds];
    maxGridCameras = preset.maxGridCameras;
    setMaxGridCameras(maxGridCameras);
    photoWall = preset.photoWall;
    setPhotoWallEnabled(photoWall);
    rotationSecs = preset.rotationSecs;
    setWallRotationSecs(rotationSecs);
    wallTemplateId = preset.wallTemplateId;
    setWallTemplateId(wallTemplateId);

    // Compute the cap from the NEW capacity directly — `effectiveMax` is a
    // $derived that may not have recomputed within this same tick.
    const cap = Math.min(
      preset.maxGridCameras,
      Math.max(gridCapacityOptions[gridCapacityOptions.length - 1] ?? MAX_GRID_CAMERAS_DEFAULT, CLASSIC_GRID_SIZE),
    );
    const available = new Map(allCameras.map((c) => [c.id, c]));
    const validIds = preset.cameraIds
      .filter((id) => available.has(id))
      .slice(0, cap);
    pendingCameraIds = [...validIds];
    selectedCameraIds = [...validIds];
    persistLayout();
    cameras = validIds.map((id) => available.get(id)!);

    const newIds = new Set(validIds);
    for (const id of previousIds) {
      if (!newIds.has(id)) orchestrator.unregisterCamera(id);
    }
    syncOrchestrator();
    void refreshCameraProtocols(validIds);
  }

  function getStreamUrl(cameraId: string): string {
    return `${API_BASE}/cameras/${cameraId}/stream/index.m3u8`;
  }

  // Uniform column tiers (#1072): ≤4 keeps the classic two-column grid; above
  // that 3 columns up to 9 tiles and 4 columns beyond (lg+ only — narrow
  // screens stay single-column). #1455: at ≤4 the layout form picks the
  // arrangement — 'uniform' equal tiles (3 = one row of three), 'stack'
  // full-width rows; strict slots sizes the grid from the tier, not the
  // camera count, so the geometry holds while placeholder tiles fill the gap.
  function layoutTileCount(count: number): number {
    if (strictSlots && !photoWallActive && count > 0 && count < maxGridCameras && maxGridCameras <= CLASSIC_GRID_SIZE) {
      return maxGridCameras;
    }
    return count;
  }

  function getGridClass(count: number): string {
    const n = layoutTileCount(count);
    if (n <= 1) return 'grid-cols-1';
    if (n > 4) {
      if (n <= 9) return 'grid-cols-1 sm:grid-cols-2 lg:grid-cols-3';
      return 'grid-cols-1 sm:grid-cols-2 lg:grid-cols-4';
    }
    if (classicLayout === 'stack') return 'grid-cols-1';
    if (classicLayout === 'uniform' && n === 3) return 'grid-cols-3';
    return 'grid-cols-1 sm:grid-cols-2';
  }

  // Photo-wall layout (#1072): featured 2×2 tiles anchor at the template's
  // positions, the remaining 1×1 tiles dense-pack around them — every camera
  // count fills gaplessly. Column count comes from the template (runtime
  // value), so the grid is styled inline rather than via Tailwind tiers.
  function wallGridStyle(): string {
    if (wallFitActive) {
      const f = wallFit;
      return `position:absolute; left:${f.left}px; top:${f.top}px; width:${f.width}px; height:${f.height}px; grid-template-columns: repeat(${f.cols}, minmax(0, 1fr)); grid-template-rows: repeat(${f.rows}, minmax(0, 1fr)); gap:${WALL_GAP_DEFAULT}px;`;
    }
    if (!photoWallActive || !wallGeom) return '';
    return `grid-template-columns: repeat(${wallGeom.cols}, minmax(0, 1fr));`;
  }

  function getCellClass(camera: Camera, index: number, count: number): string {
    if (expandedCameraId) {
      if (camera.id !== expandedCameraId) return 'hidden';
      return wallFitActive ? '' : 'col-span-2 row-span-2';
    }
    // #1455: the featured 2x1 lead tile is the 'classic' form only; in
    // wall mode the fitted grid also collapses the 3-tile form to two cols.
    if ((classicLayout === 'classic' || !wallFitActive) && count === 3 && index === 0) {
      return 'col-span-2';
    }
    return '';
  }

  // Featured tiles get explicit grid lines from the template; every other
  // cell keeps only its height floor and lets dense auto-flow place it.
  function cellStyle(index: number, count: number): string {
    if (wallFitActive) {
      if (photoWallActive && wallGeom && index < wallGeom.featured) {
        const p = wallGeom.placements[index];
        return `grid-column: ${p.col} / span 2; grid-row: ${p.row} / span 2;`;
      }
      return '';
    }
    const minHeight = getCellMinHeight(count);
    if (photoWallActive && wallGeom && index < wallGeom.featured) {
      const p = wallGeom.placements[index];
      return `min-height: ${minHeight}; grid-column: ${p.col} / span 2; grid-row: ${p.row} / span 2;`;
    }
    return `min-height: ${minHeight};`;
  }

  // Cell height floor by layout row count: the classic grid holds two rows;
  // taller walls divide the viewport by their row count so tiles stay legible
  // and the page scrolls instead of shrinking cells text-thin. Each featured
  // 2×2 tile occupies 3 extra 1×1 cells of area.
  function getCellMinHeight(count: number): string {
    if (count <= 1) return 'calc(100vh - 140px)';
    if (photoWallActive) {
      const rows = wallRowEstimate(wallGeom?.cols ?? CLASSIC_GRID_SIZE, activeWallTemplate.featured, count);
      return `calc((100vh - 160px) / ${rows})`;
    }
    if (count <= 4) return 'calc((100vh - 160px) / 2)';
    if (count <= 9) return 'calc((100vh - 160px) / 3)';
    return `calc((100vh - 160px) / ${Math.ceil(count / 4)})`;
  }

  // HD clamp (#1072) — the rule lives in wall-layouts.tileQualityFor so it
  // is unit-tested alongside the templates; see its doc comment for the
  // rationale (featured tiles ride main, everything else stays sub above the
  // classic grid; cameras without a sub stream still fall back to main inside
  // CameraPlayer's effectiveQuality).
  function tileQuality(index: number): 'main' | 'sub' {
    return tileQualityFor(getGridQuality(), cameras.length, featuredTileCount, index);
  }

  function getStatusBadge(camera: Camera): { class: string; label: string; icon: any; text: string } {
    const status = camera.status?.toLowerCase() || '';
    if (status === 'recording' || status === 'active') {
      // Live-only cameras connect and stream for preview/relay but write no
      // segments — show "Live only" instead of "Recording" so the grid matches
      // CameraCard and users can tell preview-only cameras at a glance.
      if (camera.recording_enabled === false) {
        return { class: 'badge-info', label: '●', icon: CircleCheck, text: t('cameras.statusLive') };
      }
      return { class: 'badge-success', label: '●', icon: CircleCheck, text: t('cameras.statusRecording') };
    }
    if (status === 'error' || status === 'failed') {
      return { class: 'badge-error', label: '●', icon: AlertCircle, text: t('cameras.statusError') };
    }
    return { class: 'badge-neutral', label: '●', icon: CirclePause, text: t('cameras.statusStopped') };
  }

  function isHlsSupported(camera: Camera): boolean {
    return getProtocolCapabilities(camera.protocol, protocolsMap).hls;
  }

  // Register (or refresh) every selected camera with the orchestrator. Called
  // after caps are probed and after each /protocols fetch resolves. The
  // orchestrator rebuilds each camera's candidate chain and owns degrade/
  // upgrade from here on.
  function syncOrchestrator(): void {
    for (const cam of cameras) {
      const resp = (cameraProtocols.get(cam.id) ?? null) as ProtocolsResponse | null;
      orchestrator.registerCamera(
        makeRegistration(cam, resp, {
          override: getCameraProtocolOverride(cam.id),
          isHlsCapable: isHlsSupported(cam),
          isUnsupported: snapshotMgr.isUnsupported(cam.id),
        }),
      );
    }
  }

  // The per-camera mode for the grid dispatcher. Real-time modes come from the
  // orchestrator; when it reports none (empty chain), we fall to snapshot or
  // unsupported — exactly the legacy behavior, now driven by the orchestrator.
  function getCameraMode(camera: Camera): 'wasm' | 'webrtc' | 'flv' | 'hls' | 'mjpeg' | 'snapshot' | 'unsupported' {
    const mode = orchestrator.activeMode(camera.id);
    if (mode) return mode;
    return snapshotMgr.isUnsupported(camera.id) ? 'unsupported' : 'snapshot';
  }

  // Fetch per-camera protocol rankings for the given camera ids, in parallel,
  // and cache them. Best-effort: failures store null so the picker falls back
  // to the legacy global default rather than blocking the grid.
  async function refreshCameraProtocols(ids: string[]): Promise<void> {
    if (ids.length === 0) return;
    const results = await Promise.allSettled(ids.map((id) => getCameraProtocols(id)));
    const next = new Map(cameraProtocols);
    // Track which cameras returned an EMPTY protocol list — these are the
    // "device temporarily unreachable / recorder not started" cases that need a
    // backoff re-fetch (issue #112). Without re-fetch, the orchestrator would
    // keep the camera on snapshot forever even after the device recovers.
    const emptyIds: string[] = [];
    for (let i = 0; i < ids.length; i++) {
      const id = ids[i];
      const r = results[i];
      const value = r.status === 'fulfilled' ? r.value : null;
      next.set(id, value);
      // Only an explicitly-empty response (resp non-null but protocols empty)
      // triggers re-fetch. A null resp (fetch threw) is handled by the
      // orchestrator's !resp legacy-default path and re-fetches naturally on
      // the next camera-list poll.
      if (value && value.protocols.length === 0) {
        emptyIds.push(id);
      }
    }
    cameraProtocols = next;
    // Rebuild chains now that we have fresh backend rankings.
    syncOrchestrator();
    // Arm backoff re-fetch for cameras whose backend reported nothing available.
    // They render as snapshot in the meantime (no real-time player, no storm).
    for (const id of emptyIds) {
      scheduleEmptyProtocolsRecheck(id);
    }
  }

  // ─── Empty-protocols backoff re-fetch (issue #112) ─────────────────────────
  // When /protocols returns an empty list (device down / recorder starting),
  // re-fetch with exponential backoff so the camera recovers automatically once
  // the backend can serve it again. Per-camera timers; cleared on unmount or
  // when a non-empty response arrives. Mirrors the auto-retry cadence used by
  // the HLS error handler (5s/10s/20s/40s, max 4 attempts).
  const PROTOCOLS_RECHECK_DELAYS = [5000, 10000, 20000, 40000];
  let protocolsRecheckTimers: Record<string, ReturnType<typeof setTimeout>> = {};

  function scheduleEmptyProtocolsRecheck(cameraId: string, attempt = 0): void {
    // Clear any existing timer for this camera (idempotent re-arm).
    const existing = protocolsRecheckTimers[cameraId];
    if (existing) clearTimeout(existing);
    if (attempt >= PROTOCOLS_RECHECK_DELAYS.length) return; // exhausted
    const delay = PROTOCOLS_RECHECK_DELAYS[attempt];
    protocolsRecheckTimers[cameraId] = setTimeout(async () => {
      delete protocolsRecheckTimers[cameraId];
      try {
        const resp = await getCameraProtocols(cameraId);
        cameraProtocols = new Map(cameraProtocols).set(cameraId, resp);
        syncOrchestrator();
        // If still empty, schedule the next backoff tick. A non-empty response
        // means recovery — stop re-fetching for this camera.
        if (resp && resp.protocols.length === 0) {
          scheduleEmptyProtocolsRecheck(cameraId, attempt + 1);
        }
      } catch {
        // Fetch failed — treat like an empty response and keep backing off.
        cameraProtocols = new Map(cameraProtocols).set(cameraId, null);
        syncOrchestrator();
        scheduleEmptyProtocolsRecheck(cameraId, attempt + 1);
      }
    }, delay);
  }

  function clearProtocolsRechecks(): void {
    for (const id of Object.keys(protocolsRecheckTimers)) {
      clearTimeout(protocolsRecheckTimers[id]);
    }
    protocolsRecheckTimers = {};
  }

  // (WasmPlayer preloading is handled by CameraPlayer, which lazy-imports the
  // WebCodecs/AI chunk on first wasm mount. No preload effect needed here.)

  // --- Expand / shrink ---

  function expandToHls(cameraId: string) {
    expandedCameraId = cameraId;
  }

  function shrinkToGrid() {
    expandedCameraId = null;
  }

  // --- Drag-and-drop reorder ---

  // Swapping two cells = swapping their position in the `cameras` array
  // (render order) AND the `selectedCameraIds` array (persisted order).
  // Camera identity is camera.id, so no player/orchestrator state is touched.
  function reorderCameras(from: number, to: number) {
    if (from === to || from < 0 || to < 0 || from >= cameras.length || to >= cameras.length) return;
    const next = [...cameras];
    const [moved] = next.splice(from, 1);
    next.splice(to, 0, moved);
    cameras = next;
    // Keep selectedCameraIds in the same new order so persistence reflects it.
    selectedCameraIds = next.map((c) => c.id);
    persistLayout();
  }

  function handleDragStart(index: number, e: DragEvent) {
    draggedIndex = index;
    // Required by some browsers for the drag to actually start / carry data.
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move';
      // Firefox/Chrome need data set, or the drag is cancelled.
      e.dataTransfer.setData('text/plain', String(index));
    }
  }

  function handleDragOver(index: number, e: DragEvent) {
    if (draggedIndex === null) return;
    e.preventDefault(); // allow drop
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
    if (dragOverIndex !== index) dragOverIndex = index;
  }

  function handleDrop(index: number, e: DragEvent) {
    e.preventDefault();
    if (draggedIndex === null || draggedIndex === index) {
      draggedIndex = null;
      dragOverIndex = null;
      return;
    }
    reorderCameras(draggedIndex, index);
    draggedIndex = null;
    dragOverIndex = null;
  }

  function handleDragEnd() {
    draggedIndex = null;
    dragOverIndex = null;
  }


  function handleFullscreenChange() {
    setWallFullscreen(!!document.fullscreenElement);
    if (!document.fullscreenElement) {
      shrinkToGrid();
    }
  }

  // One button for the whole wall mode: enter = kiosk chrome hiding + browser
  // fullscreen; leave = exit fullscreen and drop the kiosk flag.
  async function toggleWallMode(): Promise<void> {
    if (isWallMode()) {
      if (document.fullscreenElement) {
        try { await document.exitFullscreen(); } catch { /* already gone */ }
      }
      setWallKiosk(false);
      return;
    }
    setWallKiosk(true);
    try { await document.documentElement.requestFullscreen(); } catch { /* kiosk-only still works */ }
  }
  function handleCellClick(camera: Camera, index: number) {
    if (expandedCameraId === camera.id) {
      shrinkToGrid();
      return;
    }
    // Any playable camera (including MJPEG) can be expanded to fullscreen cell.
    // Snapshot-only and unsupported cameras stay locked to the grid.
    const mode = getCameraMode(camera);
    if (mode !== 'snapshot' && mode !== 'unsupported') {
      expandToHls(camera.id);
    }
  }
  function handleCellDblClick(camera: Camera) {
    if (expandedCameraId === camera.id) {
      shrinkToGrid();
    }
  }


  function closePtz() {
    ptzOpenIndex = -1;
  }


  // --- Lifecycle ---

  onMount(async () => {
    // Server HLS preview budget clamps the wall options (#1072). Non-blocking:
    // until it lands the options stay at the safe default of 4; the clamp
    // effect above trims an oversized saved selection if the budget is lower.
    void (async () => {
      try {
        const s = await getStreamingSettings();
        serverBudget = s.hls?.max_streams ?? HLS_MAX_STREAMS_FALLBACK;
      } catch {
        /* older binary or transient failure — keep the safe default */
      }
    })();
    // Optional NVR-side layout source (#1207): fetch the shared document
    // before reading the browser mirror so the first render already uses it.
    // A failure means the endpoint is unavailable (older binary or network) —
    // fall back to the browser cache instead of stranding the wall on a
    // source that cannot be read.
    let serverLayout: SurveillanceLayout | null = null;
    let serverLayoutReachable = true;
    if (layoutSource === 'nvr') {
      try {
        const resp = await getSurveillanceLayout();
        serverLayout = resp.layout ? normalizeServerLayout(resp.layout) : null;
        if (serverLayout) {
          writeLocalLayout(serverLayout);
          applyLayoutSettings(serverLayout);
          presetsVersion += 1;
        }
      } catch (e) {
        console.warn('Failed to load the NVR layout; falling back to the browser cache:', e);
        serverLayoutReachable = false;
        setLayoutSource('local');
        layoutSource = 'local';
        showToast(t('dashboard.layoutLoadFailed'), 'warning');
      }
    }
    try {
      const fetched = await getDashboardCameras();
      // Audio-only devices (v43, encoding "audio") have no video stream — they
      // cannot render in a video grid and would occupy a slot with a permanent
      // error tile. Exclude them from the grid and its picker.
      const activeFetched = fetched.filter((c) => c.encoding !== 'audio');
      allCameras = activeFetched;
      const savedIds = loadLocalCameraIds();
      if (savedIds.length > 0) {
        const available = new Map(activeFetched.map(c => [c.id, c]));
        const filtered = savedIds
          .map(id => available.get(id))
          .filter((c): c is Camera => c !== undefined);
        // All saved ids may be stale (archived cameras) — self-heal to the
        // default wall rather than rendering an empty page.
        const initial = filtered.length > 0 ? filtered : activeFetched.slice(0, 4);
        selectedCameraIds = initial.map(c => c.id);
        cameras = initial;
      } else {
        cameras = activeFetched.slice(0, 4);
        selectedCameraIds = cameras.map(c => c.id);
      }
      pendingCameraIds = [...selectedCameraIds];
      // Keep the mirror accurate after stale camera ids were filtered out.
      saveLocalCameraIds(selectedCameraIds);
      // Probe device caps once (cached in sessionStorage) so the orchestrator
      // can build latency-optimal chains (WebCodecs/wasm lead when available).
      // This MUST happen before syncOrchestrator() reads the caps.
      await probeCaps();
      // Register the initial cameras with the orchestrator so the grid has a
      // real-time mode (or snapshot fallback) to render immediately, before the
      // per-camera /protocols responses arrive.
      syncOrchestrator();
      // Fetch per-camera protocol rankings so the grid can auto-select the best
      // protocol per camera. Non-blocking: cameras render immediately and
      // re-resolve once the responses arrive (refreshCameraProtocols calls
      // syncOrchestrator again with the fresh rankings).
      void refreshCameraProtocols(cameras.map((c) => c.id));

      // NVR source: seed an empty server document from the current wall, or
      // heal one that referenced cameras no longer present.
      if (layoutSource === 'nvr' && serverLayoutReachable) {
        const serverIds = serverLayout?.cameraIds ?? null;
        const healed = serverIds !== null && (
          serverIds.length !== selectedCameraIds.length ||
          serverIds.some((id, i) => id !== selectedCameraIds[i])
        );
        if (serverLayout === null) {
          layoutSaver.queue(currentLayout());
          showToast(t('dashboard.layoutSeeded'), 'info');
        } else if (healed) {
          layoutSaver.queue(currentLayout());
        }
      }
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      loading = false;
    }
    // Camera groups for the picker's grouped sections (best-effort).
    try {
      registryGroups = await listCameraGroups();
    } catch (e) { console.warn('Failed to load camera groups:', e); }
    // Fetch camera health scores (public, no auth)
    try {
      const healthData = await getHealthCameras();
      const scores: Record<string, number> = {};
      for (const [id, detail] of Object.entries(healthData)) {
        scores[id] = detail.score;
      }
      healthScores = scores;
    } catch (e) {
      console.warn('Failed to load camera health scores:', e);
    }
    // Load protocol capabilities — needed for isHlsSupported(); re-sync the
    // orchestrator once known so non-HLS-capable cameras get an empty chain.
    try {
      const list = await listProtocols();
      if (list && list.length > 0) {
        protocolsMap = buildProtocolsMap(list);
        syncOrchestrator();
      }
    } catch (e) {
      console.warn('Failed to load protocol capabilities:', e);
    }
    document.addEventListener('fullscreenchange', handleFullscreenChange);

    // The fitted wall follows the real viewport (TV overscan, rotation).
    const resizeHandler = () => { viewport = { width: window.innerWidth, height: window.innerHeight }; };
    window.addEventListener('resize', resizeHandler);
    resizeHandler();

    // Page Visibility API: the orchestrator learns about tab hides/shows via
    // the combined-visibility effect below (tab × route suspension, D①);
    // this handler only records the raw tab state.
    const visibilityHandler = () => {
      tabVisible = !document.hidden;
    };
    document.addEventListener('visibilitychange', visibilityHandler);

    // Intercept fetch to detect backend pressure (HTTP 503 → global cooldown).
    // The orchestrator owns the reconnect coordinator, so forward 503s to it.
    const originalFetch = window.fetch;
    window.fetch = async function (...args: Parameters<typeof fetch>): Promise<Response> {
      const response = await originalFetch.apply(this, args);
      if (response.status === 503) {
        orchestrator.coordinator.reportBackendPressure();
      }
      return response;
    };


    return () => {
      document.removeEventListener('fullscreenchange', handleFullscreenChange);
      document.removeEventListener('visibilitychange', visibilityHandler);
      window.removeEventListener('resize', resizeHandler);
      window.fetch = originalFetch;
      clearProtocolsRechecks();
      _orchUnsub();
      orchestrator.dispose();
    };
  });

  let prevVisibleIds: Set<string> = new Set();

  // Combined visibility → orchestrator: tab hidden OR route suspended (D①)
  // both hold adaptive degrade/upgrade; the players receive the same signal
  // via the tabVisible prop below and release their streams.
  $effect(() => {
    orchestrator.setTabVisible(tabVisible && !routeSuspended);
  });

  // React to camera list changes — init/teardown snapshot cameras.
  // Expansion-aware (#perf): while a tile is expanded the hidden cells are
  // suspended (players release their streams) — their snapshot polling
  // pauses too, by treating the effective set as {expanded tile} only.
  // Route-suspension-aware (D①): a hidden keep-alive page pauses snapshot
  // polling entirely (effective set = {}).
  // Cleanup return ensures intervals are cleared on component destroy
  $effect(() => {
    const _cameras = cameras;
    const _loading = loading;
    if (_loading || _cameras.length === 0) return;

    const effective = routeSuspended
      ? []
      : expandedCameraId !== null && _cameras.some(c => c.id === expandedCameraId)
        ? _cameras.filter(c => c.id === expandedCameraId)
        : _cameras;
    const visibleIds = new Set(effective.map(c => c.id));

    // Cleanup snapshot cameras that were removed
    for (const id of prevVisibleIds) {
      if (!visibleIds.has(id)) {
        snapshotMgr.stopRefresh(id);
      }
    }

    // Init snapshot cameras that were added
    for (const cam of effective) {
      if (prevVisibleIds.has(cam.id)) continue;

      const mode = getCameraMode(cam);
      if (mode === 'snapshot') {
        snapshotMgr.startRefresh(cam.id);
      }
    }

    prevVisibleIds = visibleIds;

    // Cleanup: stop all snapshot refreshes when effect re-runs or component unmounts
    return () => {
      snapshotMgr.stopAll();
    };
  });
</script>

<div class="min-h-screen th-bg-primary" style={wallFitActive ? 'padding-top:0; overflow:hidden;' : 'padding-top:68px;'}>
  <main
    class="mx-auto px-3 sm:px-4 lg:px-6 py-4 sm:py-6"
    style={wallFitActive ? 'max-width:none; width:100vw; height:100vh; padding:0; position:relative;' : 'max-width: 100%;'}
  >

    <!-- Header -->
    <div
      class="wall-toolbar flex items-center justify-between mb-4 sm:mb-6"
      class:wall-toolbar-overlay={wallModeActive}
      class:wall-toolbar-hidden={toolbarHidden}
    >
      <h1 class="text-lg sm:text-xl font-bold th-text-primary flex items-center gap-2" class:wall-title-hidden={wallModeActive}>
        <Video size={20} class="text-accent" />
        {t('surveillance.title')}
      </h1>
      <div class="flex items-center gap-1">
        <!-- Wall mode: hide the chrome, fit the grid to the screen and go
             fullscreen. One toggle for both directions. -->
        <button
          class="btn btn-ghost p-2"
          onclick={() => void toggleWallMode()}
          title={isWallMode() ? t('surveillance.wallModeExit') : t('surveillance.wallMode')}
          aria-pressed={isWallMode()}
        >
          {#if isWallMode()}<Minimize size={18} />{:else}<Maximize size={18} />{/if}
        </button>
        <!-- Grid preview quality (#513): sub tiles save decode/bandwidth;
             cameras without a sub stream silently stay on main. -->
        <button
          class="btn btn-ghost p-2 text-xs font-medium"
          onclick={toggleGridQuality}
          title={t('quality.tooltip')}
        >
          {#if getGridQuality() === 'sub'}
            {t('quality.sub')}
          {:else}
            {t('quality.main')}
          {/if}
        </button>
        <button
          class="btn btn-ghost p-2"
          onclick={() => { configOpen = !configOpen; pendingCameraIds = [...selectedCameraIds]; }}
          title={t('dashboard.configure')}
        >
          <Settings size={18} />
        </button>
      </div>
    </div>

    <!-- Camera configuration panel -->
    {#if configOpen}
      <CameraPickerPanel
        {allCameras}
        {registryGroups}
        {effectiveMax}
        {serverBudget}
        {gridCapacityOptions}
        bind:maxGridCameras
        bind:photoWall
        bind:rotationSecs
        bind:wallTemplateId
        bind:classicLayout
        bind:strictSlots
        bind:pendingCameraIds
        {layoutSource}
        {presetsVersion}
        onapply={applyCameraSelection}
        onchangecapacity={changeGridCapacity}
        onloadpreset={loadWallPreset}
        onlayoutchange={persistLayout}
        onchangesource={changeLayoutSource}
        onreloadlayout={() => void reloadLayoutFromServer(false)}
        ondismiss={() => (configOpen = false)}
      />
    {/if}

    <!-- Loading state -->
    {#if loading}
      <div class="flex justify-center items-center h-64">
        <div class="flex flex-col items-center gap-3">
          <div class="spinner spinner-lg"></div>
          <span class="text-sm th-text-secondary">{t('common.loading')}</span>
        </div>
      </div>
    {:else if error}
      <div class="card p-8 text-center">
        <div class="th-color-danger mb-4 flex justify-center"><AlertCircle size={48} /></div>
        <h3 class="text-lg font-medium th-text-primary mb-2">{t('common.error')}</h3>
        <p class="th-text-secondary mb-4">{error}</p>
      </div>
    {:else if cameras.length === 0}
      <!-- Empty state -->
      <div class="card p-8 sm:p-12 text-center">
        <div class="th-text-muted mb-4 flex justify-center"><VideoOff size={48} /></div>
        <h3 class="text-lg font-medium th-text-primary mb-2">{t('dashboard.noCameras')}</h3>
        <p class="th-text-secondary text-sm">{t('dashboard.noCamerasHint')}</p>
      </div>
    {:else}
      <!-- Camera grid -->
      <div
        class="grid gap-2 sm:gap-3 {photoWallActive ? '[grid-auto-flow:dense]' : getGridClass(cameras.length)}"
        style={wallGridStyle()}
        onexpand={(e: CustomEvent) => expandToHls(e.detail.cameraId)}
        onshrink={(e: CustomEvent) => shrinkToGrid()}
      >
        {#if !photoWallActive && strictSlots && cameras.length > 0 && layoutTileCount(cameras.length) > cameras.length}
          {#each Array.from({ length: layoutTileCount(cameras.length) - cameras.length }) as _, slot (slot)}
            <div
              class="relative rounded-lg border-2 border-dashed th-border flex flex-col items-center justify-center gap-2 text-center {getGridClass(cameras.length).includes('grid-cols-1') && classicLayout !== 'uniform' ? '' : ''}"
              style="min-height: {getCellMinHeight(layoutTileCount(cameras.length))};"
              aria-hidden="true"
            >
              <VideoOff size={20} class="th-text-muted" />
              <span class="text-xs th-text-muted px-2">{t('dashboard.emptySlot')}</span>
            </div>
          {/each}
        {/if}
        {#each cameras as camera, index (camera.id)}
{@const status = getStatusBadge(camera)}
          {@const mode = getCameraMode(camera)}
          {@const StatusIcon = status.icon}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <!-- svelte-ignore a11y_mouse_events_have_key_events -->
          <div
            class="relative bg-black rounded-lg overflow-hidden group camera-grid-cell {getCellClass(camera, index, cameras.length)} {dragOverIndex === index && draggedIndex !== null && draggedIndex !== index ? 'cell-drop-target' : ''} {draggedIndex === index ? 'cell-dragging' : ''}"
            class:cell-expanded={expandedCameraId === camera.id}
            style={cellStyle(index, cameras.length)}
            role="button"
            tabindex="0"
            aria-label="{camera.name || camera.id} — {status.text}"
            onclick={() => handleCellClick(camera, index)}
            onkeydown={(e: KeyboardEvent) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); handleCellClick(camera, index); } }}
            ondblclick={() => handleCellDblClick(camera)}
            onmouseenter={() => { if (photoWallActive && index < featuredTileCount) rotationPaused = true; }}
            onmouseleave={() => { if (rotationPaused) rotationPaused = false; }}
            draggable={cameras.length > 1 && !expandedCameraId ? 'true' : undefined}
            ondragstart={(e: DragEvent) => handleDragStart(index, e)}
            ondragover={(e: DragEvent) => handleDragOver(index, e)}
            ondrop={(e: DragEvent) => handleDrop(index, e)}
            ondragend={handleDragEnd}
          >
            {#if cameras.length > 1 && !expandedCameraId}
              <!-- Drag affordance: the whole tile is draggable, but nothing said so. -->
              <div
                class="pointer-events-none absolute left-1/2 top-2 z-10 -translate-x-1/2 rounded bg-black/40 p-0.5 text-white/80 opacity-0 transition-opacity group-hover:opacity-100"
                aria-hidden="true"
              >
                <GripVertical size={14} />
              </div>
            {/if}
            {#if mode === 'snapshot'}
              <!-- Snapshot thumbnail mode (HTTP_JPEG cameras) -->
              {#if snapshotLoading[camera.id] && !snapshotUrls[camera.id]}
                <!-- Initial loading -->
                <div class="absolute inset-0 flex items-center justify-center bg-black/40">
                  <div class="flex flex-col items-center gap-2">
                    <Loader2 size={24} class="text-white animate-spin" />
                    <span class="text-white/70 text-xs">{t('common.loading')}</span>
                  </div>
                </div>
              {:else if snapshotUrls[camera.id]}
                <!-- Snapshot image -->
                <img
                  src={snapshotUrls[camera.id]}
                  alt={camera.name || camera.id}
                  class="w-full h-full object-contain"
                />
                <!-- Transient error overlay (keeps last good image visible) -->
                {#if snapshotTransientErrors[camera.id]}
                  <div class="absolute inset-0 bg-black/30 flex items-center justify-center pointer-events-none">
                    <span class="text-white/50 text-xs">{t('dashboard.snapshotError')}</span>
                  </div>
                {/if}
              {:else if snapshotTransientErrors[camera.id]}
                <!-- Error with no previous image -->
                <div class="absolute inset-0 flex items-center justify-center">
                  <div class="flex flex-col items-center gap-2">
                    <ImageOff size={24} class="text-white/40" />
                    <span class="text-white/50 text-xs">{t('dashboard.snapshotError')}</span>
                  </div>
                </div>
              {/if}

              <!-- Camera name + status overlay -->
              <div class="absolute bottom-0 left-0 right-0 bg-gradient-to-t from-black/70 to-transparent px-3 py-2">
                <div class="flex items-center gap-2">
                  <span class="badge {status.class} text-[10px] px-1.5 py-0.5 flex items-center gap-1">

                    <StatusIcon size={10} />
                    {status.text}
                  </span>
                  <span class="text-white text-sm font-medium truncate">{camera.name || camera.id}</span>
                </div>
              </div>

            {:else if mode === 'unsupported'}
              <!-- Unsupported protocol (no snapshot, no real-time chain) -->
              <div class="absolute inset-0 flex items-center justify-center">
                <div class="flex flex-col items-center gap-2 text-center px-4">
                  <VideoOff size={24} class="text-white/40" />
                  <span class="text-white/50 text-xs">{t('live.notSupported')}</span>
                  <span class="text-white/30 text-[10px] font-mono">{camera.protocol}</span>
                </div>
              </div>
              <!-- Camera name overlay -->
              <div class="absolute bottom-0 left-0 right-0 bg-gradient-to-t from-black/70 to-transparent px-3 py-2">
                <div class="flex items-center gap-2">
                  <span class="badge badge-neutral text-[10px] px-1.5 py-0.5 flex items-center gap-1">
                    <CirclePause size={10} />
                    {t('live.notSupported')}
                  </span>
                  <span class="text-white text-sm font-medium truncate">{camera.name || camera.id}</span>
                </div>
              </div>
            {:else}
              <!-- Real-time mode (hls/webrtc/flv/wasm/mjpeg). CameraPlayer reads
                   the active mode from the orchestrator (context) and renders the
                   matching player, bridging its health back for adaptive degrade/
                   upgrade. The orchestrator owns all protocol-switching decisions. -->
              <CameraPlayer
                {camera}
                expanded={expandedCameraId === camera.id}
                tabVisible={tabVisible && !routeSuspended}
                suspended={expandedCameraId !== null && expandedCameraId !== camera.id}
                streamUrl={getStreamUrl(camera.id)}
                quality={tileQuality(index)}
                renderMaxDpr={wallThrottle ? 1 : 2}
                keyframeOnly={wallThrottle && expandedCameraId === null && index >= featuredTileCount}
                thumbnailIntervalMs={wallThrottle ? 3000 : 0}
                aiAllowed={!wallThrottle || expandedCameraId !== null}
                aiMinFrameSkip={wallThrottle ? 12 : 0}
              />
            {/if}

            <!-- Streaming protocol badge -->
            {#if mode !== 'unsupported' && mode !== 'snapshot'}
              {@const protocolLabel = mode === 'wasm' ? 'WebCodecs' : mode === 'webrtc' ? 'WebRTC' : mode === 'flv' ? 'FLV' : mode === 'hls' ? 'HLS' : mode === 'mjpeg' ? 'MJPEG' : 'JPEG'}
              {@const protocolColor = mode === 'wasm' ? 'bg-cyan-500/60' : mode === 'webrtc' ? 'bg-green-500/60' : mode === 'flv' ? 'bg-orange-500/60' : mode === 'hls' ? 'bg-blue-500/60' : mode === 'mjpeg' ? 'bg-amber-500/60' : 'bg-gray-500/60'}
              <span class="absolute top-2 right-2 z-10 {protocolColor} text-white text-[10px] font-medium px-2 py-0.5 rounded-full pointer-events-none select-none">
                {protocolLabel}
              </span>
            {/if}

            <!-- Health indicator dot + score -->
            {#if healthScores[camera.id] !== undefined}
              {@const hs = healthScores[camera.id]}
              {@const healthColor = hs >= 80 ? 'var(--color-success)' : hs >= 30 ? 'var(--color-warning)' : 'var(--color-danger)'}
              <span
                class="absolute top-2 left-2 z-10 flex items-center gap-1 bg-black/60 text-white text-[10px] font-medium px-1.5 py-0.5 rounded-full select-none"
                title={t('dashboard.healthScore', { score: hs })}
              >
                <span class="w-2 h-2 rounded-full flex-shrink-0" style="background-color: {healthColor}"></span>
                {hs}
              </span>
            {/if}

            <!-- PTZ Overlay for PTZ-capable cameras -->
            {#if ptzOpenIndex === index && getProtocolCapabilities(camera.protocol, protocolsMap).ptz}
              <div
                class="absolute top-2 left-2 z-10"
                onclick={(e: MouseEvent) => { e.stopPropagation(); }}
              >
                <div class="relative">
                  <button
                    class="absolute -top-1.5 -right-1.5 z-20 p-0.5 rounded-full bg-black/70 text-white/80 hover:text-white hover:bg-black/90 transition-all"
                    onclick={(e: MouseEvent) => { e.stopPropagation(); closePtz(); }}
                    aria-label={t('common.close')}
                  >
                    <X size={12} />
                  </button>
                  <PtzControl cameraId={camera.id} enabled={true} protocol={camera.protocol} />
                </div>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </main>
</div>

<style>
  /* Grid cell expand/shrink transitions */
  .camera-grid-cell {
    transition: opacity var(--duration-normal) var(--ease-out),
                transform var(--duration-normal) var(--ease-out);
  }

  /* Subtle hover lift on grid cells */
  .camera-grid-cell:not(.hidden):hover {
    opacity: 0.92;
  }

  /* Drop target highlight during drag — outline, not fill, so it stays visible
     over any video content. */
  .camera-grid-cell[draggable='true'] {
    cursor: grab;
  }
  .camera-grid-cell[draggable='true']:active {
    cursor: grabbing;
  }

  .camera-grid-cell.cell-drop-target {
    outline: 2px dashed var(--color-primary, #8b5cf6);
    outline-offset: -4px;
  }

  /* The cell being dragged-from fades so the user sees it "lift". Driven by
     draggedIndex state, not a CSS attribute selector, so it tracks the active
     drag reliably even though the drag source is the handle, not the cell. */
  .camera-grid-cell.cell-dragging {
    opacity: 0.5;
  }

  /* Fade-in + scale-up when a cell expands */
  .cell-expanded {
    animation: cell-expand var(--duration-normal) var(--ease-out);
  }

  @keyframes cell-expand {
    from {
      opacity: 0.3;
      transform: scale(0.96);
    }
    to {
      opacity: 1;
      transform: scale(1);
    }
  }

  /* --- Dedicated screen (wall / kiosk) mode --- */
  /* The toolbar floats over the wall instead of consuming height, and follows
     the same reveal/hide state as the app header. Bottom-right so it never
     fights the top-edge reveal strip. */
  .wall-toolbar-overlay {
    position: fixed;
    top: auto;
    right: 12px;
    bottom: 12px;
    z-index: 900;
    margin: 0;
    padding: 4px 6px;
    border-radius: 10px;
    background: rgba(0, 0, 0, 0.45);
    backdrop-filter: blur(6px);
    -webkit-backdrop-filter: blur(6px);
    transition: opacity 0.2s ease, transform 0.2s ease;
  }

  .wall-toolbar-overlay.wall-toolbar-hidden {
    opacity: 0;
    transform: translateY(8px);
    pointer-events: none;
  }

  .wall-title-hidden {
    display: none;
  }
</style>
