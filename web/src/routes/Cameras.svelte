<script lang="ts">
  import { onMount } from 'svelte';
  import { listCameras, deleteCamera, startCamera, stopCamera, updateCamera, xiaomiDevices, listProtocols, DEFAULT_PROTOCOLS, buildProtocolsMap, getHealthStatus, getTranscodingStatus, getTranscodingSettings, getTranscodingCheck, getCameraRecordingStats, rediscoverCamera, activateCamera, appendAuthToken, ApiRequestError, API_BASE, listCameraGroups, createCameraGroup, renameCameraGroup, deleteCameraGroup, setCameraGroupsOrder, batchCameras, getCameraBatchJob, getUnusedCameraCleanupCandidates, cleanupUnusedCameras, getMe } from '$lib/api';
  import type { Camera, XiaomiDevice, ProtocolInfo, CameraHealth, HealthStatusResponse, CameraBatchJob } from '$lib/api';
  import { t } from '$lib/i18n';
  import { showToast } from '$lib/toast.svelte';
  import { friendlyError } from '$lib/errors';
  import { cameraAddedNotice, type CameraAddedEvent } from '$lib/camera-added-event';
  import { loadWeakCredentials } from '$lib/credprobe.svelte';
  import { AlertCircle, Camera as CameraIcon, Archive as ArchiveIcon, Plus, ExternalLink, Loader2, Pencil, ChevronRight, ChevronDown, Trash2, LayoutGrid, List, Folder, FolderOpen, ChevronsUp, ChevronsDown, Search, X, Eye, EyeOff } from 'lucide-svelte';
  import { formatFileSize } from '$lib/format';
  import { createPoll } from '$lib/poll';
  import AddDeviceFlow from '$lib/components/AddDeviceFlow.svelte';
  import CameraForm from '$lib/components/CameraForm.svelte';
  import CameraCard from '$lib/components/CameraCard.svelte';
  import CameraListRow from '$lib/components/CameraListRow.svelte';
  import { countDeviceTypes, matchesDeviceTypeFilter, type DeviceTypeFilter } from '$lib/device-type-filter';
  import { getCamerasViewMode, setCamerasViewMode, type CamerasViewMode } from '$lib/cameras-view';
  import { loadCollapsedGroups, saveCollapsedGroups, toggleCollapsedGroup, collapseAllGroups, expandAllGroups, areAllGroupsCollapsed } from '$lib/group-collapse';
  import { matchesCameraSearch } from '$lib/camera-search';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import ArchiveConfirmDialog from '$lib/components/ArchiveConfirmDialog.svelte';
  import OnboardingOverlay from '$lib/components/OnboardingOverlay.svelte';
  import Tab from '$lib/components/Tab.svelte';
  import ArchivesTab from '$lib/components/cameras/ArchivesTab.svelte';
  import { startBackfill, getUntranscodedRecordingCount } from '$lib/api/transcoding';

  let cameras = $state<Camera[]>([]);
  let loading = $state(true);
  let error = $state('');
  let activeTab = $state('active');
  let archiveConfirm = $state<Camera | null>(null);
  let archiveLoading = $state(false);
  let archiveConfirmCount = $state<number>(0);
  let archiveConfirmSize = $state<number>(0);
  let archiveConfirmStatsLoading = $state(false);
  let healthData = $state<Record<string, CameraHealth>>({});
  // Archives tab child (refresh after archiving a camera).
  let archivesTab: { refresh: () => Promise<void> } | null = null;
  // Archive count for the tab badge — owned by ArchivesTab, reported via callback
  // so there is a single listArchives() fetch and the badge stays fresh after
  // the child deletes an archive group.
  let archiveCount = $state(0);

  // Form state
  let showForm = $state(false);
  let editingCamera = $state<Camera | null>(null);

  // Confirmation dialog state
  let confirmAction = $state<{ camera: Camera; action: 'stop' | 'restart' } | null>(null);

  // Backfill dialog state
  let backfillInfo = $state<{ cameraId: string; count: number; targetCodec: string; resolve: (value: boolean) => void } | null>(null);
  let backfillLoading = $state(false);

  // Xiaomi
  let xiaomiDeviceList = $state<XiaomiDevice[]>([]);

  // Protocol info
  let protocols = $state<ProtocolInfo[]>(DEFAULT_PROTOCOLS);
  let protocolsMap = $state<Map<string, ProtocolInfo>>(buildProtocolsMap(DEFAULT_PROTOCOLS));

  // Global transcoding state
  let globalTranscodingEnabled = $state(false);
  let h265Available = $state(true);

  // Device type filter (v46): groups are the single organization axis
  // (sections + registry + drag-to-regroup); the only orthogonal cut is
  // device TYPE - video cameras, thermal channels, audio pickups. Rendered as
  // a compact segmented control, hidden entirely when the deployment has
  // neither pickups nor thermal channels, so a plain install keeps its
  // pre-audio look.
  let typeFilter = $state<DeviceTypeFilter>('all');
  let searchQuery = $state('');
  let hideOffline = $state(false);
  const deviceCounts = $derived(countDeviceTypes(cameras));
  const audioCount = $derived(deviceCounts.audio);
  const thermalCount = $derived(deviceCounts.thermal);
  const cameraCount = $derived(deviceCounts.camera);
  function isOfflineCamera(c: Camera): boolean {
    const st = (c.status || '').toLowerCase();
    return st === 'stopped' || st === 'error';
  }
  const filteredCameras = $derived(
    cameras.filter((c) => matchesDeviceTypeFilter(c, typeFilter) && (!hideOffline || !isOfflineCamera(c))),
  );
  const searchedCameras = $derived(
    searchQuery.trim() ? filteredCameras.filter((c) => matchesCameraSearch(c, searchQuery)) : filteredCameras,
  );

  // Card/list toggle (user request 2026-11-30): cards keep the rich status
  // tiles; the list renders dense rows for scanning a large fleet. Preference
  // is per-browser (localStorage) and defaults to the existing card layout.
  let viewMode = $state<CamerasViewMode>(getCamerasViewMode());
  function changeViewMode(mode: CamerasViewMode): void {
    viewMode = mode;
    setCamerasViewMode(mode);
  }

  // Device grouping (v37/v46): groups are plain labels on each device
  // (assigned via drag & drop, the form, or a page-level create); an EMPTY
  // group lives in the server-side registry until a device joins it. Collapse
  // state persists in localStorage. With no group at all, rendering falls
  // back to the legacy flat grid.
  let collapsedGroups = $state<Set<string>>(loadCollapsedGroups());
  let registryGroups = $state<string[]>([]);
  // New-group dialog
  let showNewGroup = $state(false);
  let newGroupName = $state('');
  // Inline header rename
  let renamingGroup = $state<string | null>(null);
  let renameValue = $state('');
  // Delete-group confirmation
  let deleteGroupConfirm = $state<string | null>(null);
  // Drag & drop: which section a device is currently dragged over ('' = ungrouped).
  let dragOverGroup = $state<string | null>(null);
  // Batch selection (#1225): per-card checkboxes + toolbar; execution is a
  // server-side job polled here so a slow camera never blocks the UI.
  let selectedIds = $state<Set<string>>(new Set());
  let batchAction = $state('recording_off');
  let batchConfirm = $state(false);
  let batchRunning = $state(false);
  let batchProgress = $state('');
  const selectedCount = $derived(selectedIds.size);

  // Manual one-click permanent cleanup of never-activated, recording-less
  // cameras (admin-only). No automatic scheduling; the user confirms first.
  let cleanupPreview = $state<{ count: number } | null>(null);
  let cleanupConfirm = $state(false);
  let cleanupRunning = $state(false);
  let isAdmin = $state(false);

  async function refreshCleanupCandidates(): Promise<void> {
    if (!isAdmin) { cleanupPreview = null; return; }
    try {
      cleanupPreview = await getUnusedCameraCleanupCandidates();
    } catch (e) {
      console.warn('Failed to load unused-camera cleanup candidates:', e);
    }
  }

  async function openCleanupConfirm(): Promise<void> {
    try {
      const preview = await getUnusedCameraCleanupCandidates();
      cleanupPreview = preview;
      if (preview.count === 0) {
        showToast(t('cameras.cleanupUnused.none'), 'info');
        return;
      }
      cleanupConfirm = true;
    } catch (e) {
      showToast(friendlyError(e, 'cameras.cleanupUnused.failed'), 'error');
    }
  }

  async function confirmCleanupUnused(): Promise<void> {
    cleanupRunning = true;
    try {
      const res = await cleanupUnusedCameras();
      cleanupConfirm = false;
      if (res.failed > 0) {
        showToast(t('cameras.cleanupUnused.partial', {
          deleted: String(res.deleted),
          failed: String(res.failed),
        }), 'warning');
      } else {
        showToast(t('cameras.cleanupUnused.done', { count: String(res.deleted) }), 'success');
      }
      await Promise.all([loadCameras(), archivesTab?.refresh(), refreshCleanupCandidates()]);
    } catch (e) {
      showToast(friendlyError(e, 'cameras.cleanupUnused.failed'), 'error');
    } finally {
      cleanupRunning = false;
    }
  }

  function setCollapsedGroups(next: Set<string>): void {
    collapsedGroups = next;
    saveCollapsedGroups(next);
  }

  function toggleGroupCollapse(name: string): void {
    setCollapsedGroups(toggleCollapsedGroup(collapsedGroups, name));
  }

  // Single collapse/expand-all toggle (user request 2026-11-30). Only named
  // groups are collapsed; the ungrouped bucket stays visible.
  function toggleAllSections(): void {
    if (allGroupsCollapsed) setCollapsedGroups(expandAllGroups());
    else setCollapsedGroups(collapseAllGroups(groupedSections.map((s) => s.name)));
  }

  async function loadGroups(): Promise<void> {
    try {
      registryGroups = await listCameraGroups();
    } catch (e) {
      console.warn('Failed to load camera groups:', e);
    }
  }

  // Ordered union of registry + device-derived labels — drives section
  // rendering (and the form datalist). The registry carries the user's
  // drag-to-reorder positions; derived-only labels append zh-sorted at the end.
  const knownGroups = $derived.by(() => {
    const ordered = [...registryGroups];
    const seen = new Set(ordered);
    const derived = [...new Set(cameras.map(c => (c.group || '').trim()).filter(Boolean))]
      .sort((a, b) => a.localeCompare(b, 'zh'));
    for (const g of derived) {
      if (!seen.has(g)) {
        ordered.push(g);
        seen.add(g);
      }
    }
    return ordered;
  });
  const hasGroups = $derived(knownGroups.length > 0);

  // Sectioned view over the TYPE-FILTERED list: named groups first (registry
  // order), ungrouped bucket last. A group whose members are all filtered out
  // is skipped — filtering never leaves empty scaffolding behind (except when
  // no filter is active, where a registered-but-empty group still shows as a
  // drop target).
  const groupedSections = $derived.by(() => {
    const map = new Map<string, Camera[]>();
    for (const c of searchedCameras) {
      const g = (c.group || '').trim();
      if (!map.has(g)) map.set(g, []);
      map.get(g)!.push(c);
    }
    const filtering = typeFilter !== 'all' || searchQuery.trim() !== '';
    const sections: { name: string; cameras: Camera[] }[] = [];
    for (const name of knownGroups) {
      const members = map.get(name) ?? [];
      if (filtering && members.length === 0) continue;
      sections.push({ name, cameras: members });
    }
    const ungrouped = map.get('');
    if (ungrouped && ungrouped.length > 0) sections.push({ name: '', cameras: ungrouped });
    return sections;
  });

  // Drives the single collapse/expand toggle: true when every named section is
  // collapsed (the ungrouped bucket does not count).
  const allGroupsCollapsed = $derived(
    areAllGroupsCollapsed(groupedSections.map((s) => s.name), collapsedGroups)
  );

  function autofocus(el: HTMLInputElement): void {
    el.focus();
    el.select();
  }

  async function createGroup(): Promise<void> {
    const name = newGroupName.trim();
    if (!name) {
      showToast(t('cameras.groupNameEmpty'), 'error');
      return;
    }
    try {
      await createCameraGroup(name);
      showToast(t('cameras.groupCreatedToast'), 'success');
      showNewGroup = false;
      newGroupName = '';
      await loadGroups();
    } catch (e) {
      showToast(friendlyError(e, 'cameras.groupCreateFailed'), 'error');
    }
  }

  function startRename(name: string): void {
    renamingGroup = name;
    renameValue = name;
  }

  async function commitRename(): Promise<void> {
    const oldName = renamingGroup;
    if (!oldName) return;
    const newName = renameValue.trim();
    renamingGroup = null;
    if (!newName || newName === oldName) return;
    try {
      await renameCameraGroup(oldName, newName);
      showToast(t('cameras.groupRenamedToast'), 'success');
      // Keep the collapse state under the new name.
      if (collapsedGroups.has(oldName)) {
        setCollapsedGroups(new Set([...collapsedGroups].map(g => (g === oldName ? newName : g))));
      }
      await Promise.all([loadGroups(), loadCameras()]);
    } catch (e) {
      showToast(friendlyError(e, 'cameras.groupRenameFailed'), 'error');
    }
  }

  async function confirmDeleteGroup(): Promise<void> {
    const name = deleteGroupConfirm;
    if (!name) return;
    deleteGroupConfirm = null;
    try {
      await deleteCameraGroup(name);
      const next = new Set(collapsedGroups);
      next.delete(name);
      setCollapsedGroups(next);
      showToast(t('cameras.groupDeletedToast'), 'success');
      await Promise.all([loadGroups(), loadCameras()]);
    } catch (e) {
      showToast(friendlyError(e, 'cameras.groupDeleteFailed'), 'error');
    }
  }

  // Drag & drop — section drop handlers. Foreign drags (file drops etc.) are
  // ignored by checking the custom MIME type.
  function onSectionDragOver(e: DragEvent, group: string): void {
    if (!e.dataTransfer) return;
    if (!(e.dataTransfer.types || []).includes('application/x-mibee-camera')) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    dragOverGroup = group;
  }

  function onSectionDragLeave(e: DragEvent, group: string): void {
    const related = e.relatedTarget as Node | null;
    const current = e.currentTarget as Node | null;
    if (related && current && current.contains(related)) return;
    if (dragOverGroup === group) dragOverGroup = null;
  }

  async function onSectionDrop(e: DragEvent, group: string): Promise<void> {
    e.preventDefault();
    dragOverGroup = null;
    const id = e.dataTransfer?.getData('application/x-mibee-camera');
    if (!id) return;
    await moveCameraToGroup(id, group);
  }

  async function moveCameraToGroup(id: string, group: string): Promise<void> {
    const cam = cameras.find(c => c.id === id);
    if (!cam) return;
    const prev = (cam.group || '').trim();
    if (prev === group) return;
    // Optimistic move; revert on failure.
    cameras = cameras.map(c => (c.id === id ? { ...c, group } : c));
    try {
      await updateCamera(id, { group });
      showToast(t('cameras.groupMovedToast', {
        camera: cam.name,
        group: group || t('cameras.groupUngrouped'),
      }), 'success');
    } catch (e) {
      cameras = cameras.map(c => (c.id === id ? { ...c, group: prev } : c));
      showToast(friendlyError(e, 'cameras.groupMoveFailed'), 'error');
    }
  }

  // Group reorder (v38): drag a group header onto another header = insert
  // BEFORE it; onto the ungrouped header = move to last. Distinct MIME type
  // from the device drag so the two drop handlers never cross-fire.
  let reorderDragOver = $state<string | null>(null);

  function onHeaderDragStart(e: DragEvent, group: string): void {
    if (!e.dataTransfer) return;
    e.dataTransfer.setData('application/x-mibee-group', group);
    e.dataTransfer.effectAllowed = 'move';
  }

  function onHeaderDragOver(e: DragEvent, target: string): void {
    if (!e.dataTransfer) return;
    if (!(e.dataTransfer.types || []).includes('application/x-mibee-group')) return;
    const dragged = e.dataTransfer.getData('application/x-mibee-group');
    if (dragged === target) return; // no-op slot
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    reorderDragOver = target;
  }

  function onHeaderDragLeave(e: DragEvent, target: string): void {
    const related = e.relatedTarget as Node | null;
    const current = e.currentTarget as Node | null;
    if (related && current && current.contains(related)) return;
    if (reorderDragOver === target) reorderDragOver = null;
  }

  async function onHeaderDrop(e: DragEvent, target: string): Promise<void> {
    e.preventDefault();
    e.stopPropagation(); // don't let the section's device-drop handler run
    reorderDragOver = null;
    const dragged = e.dataTransfer?.getData('application/x-mibee-group');
    if (!dragged || dragged === target) return;
    await reorderGroup(dragged, target);
  }

  async function reorderGroup(dragged: string, target: string): Promise<void> {
    const names = knownGroups.slice();
    const from = names.indexOf(dragged);
    if (from < 0) return;
    names.splice(from, 1);
    if (target === '') {
      names.push(dragged); // dropped on 未分组 → last named slot
    } else {
      const to = names.indexOf(target);
      if (to < 0) names.push(dragged);
      else names.splice(to, 0, dragged);
    }
    if (names.every((n, i) => n === knownGroups[i])) return; // no change
    // Optimistic reorder; reload from server truth on completion/failure.
    registryGroups = names;
    try {
      await setCameraGroupsOrder(names);
    } catch (e) {
      showToast(friendlyError(e, 'cameras.groupReorderFailed'), 'error');
    }
    await loadGroups();
  }

  // Add-device flow (#1348-adjacent P1): the header menu opens the guided flow.
  let showAddMenu = $state(false);
  let addFlowInitialMode = $state<'mode' | 'scan' | 'manual'>('mode');

  let discoverableProtocols = $derived(protocols.filter(p => p.capabilities.discovery));

  // Onboarding state
  let showOnboarding = $state(false);

  let tabItems = $derived([
    { id: 'active', label: t('cameras.tab.active'), icon: CameraIcon, count: cameras.length },
    { id: 'archived', label: t('cameras.tab.archived'), icon: ArchiveIcon, count: archiveCount },
  ]);

  async function openArchiveConfirm(camera: Camera) {
    archiveConfirm = camera;
    archiveConfirmCount = 0;
    archiveConfirmSize = 0;
    archiveConfirmStatsLoading = true;
    try {
      const res = await getCameraRecordingStats(camera.id);
      archiveConfirmCount = res.recording_count || 0;
      archiveConfirmSize = res.total_size || 0;
    } catch (e) {
      console.warn('Failed to load archive stats:', e);
    } finally {
      archiveConfirmStatsLoading = false;
    }
  }

  function toggleSelected(id: string): void {
    const next = new Set(selectedIds);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    selectedIds = next;
  }

  function clearSelection(): void {
    selectedIds = new Set();
    batchProgress = '';
  }

  function selectAllVisible(): void {
    selectedIds = new Set(groupedSections.flatMap((g) => g.cameras.map((c) => c.id)));
  }

  async function executeBatch(): Promise<void> {
    if (batchRunning || selectedIds.size === 0) return;
    batchRunning = true;
    batchProgress = '';
    try {
      const res = await batchCameras(batchAction, [...selectedIds]);
      batchProgress = t('cameras.batch.started', { n: res.accepted.length });
      if (res.rejected.length > 0) {
        showToast(t('cameras.batch.rejected', { n: res.rejected.length }), 'warning');
      }
      if (res.accepted.length > 0) {
        let job: CameraBatchJob | null = null;
        const deadline = Date.now() + 120_000;
        while (Date.now() < deadline) {
          job = await getCameraBatchJob(res.job_id);
          batchProgress = t('cameras.batch.progress', { done: job.done, total: job.total });
          if (job.complete) break;
          await new Promise((r) => setTimeout(r, 800));
        }
        const failed = job?.items.filter((i) => i.status === 'failed').length ?? 0;
        const skipped = job?.items.filter((i) => i.status === 'skipped').length ?? 0;
        const ok = (job?.total ?? 0) - failed - skipped;
        showToast(t('cameras.batch.done', { ok, failed, skipped }), failed > 0 ? 'warning' : 'success');
      }
      clearSelection();
      await loadCameras();
    } catch (e) {
      showToast(String(e), 'error');
    } finally {
      batchRunning = false;
    }
  }

  function confirmBatch(): void {
    if (batchAction === 'archive') {
      batchConfirm = true;
      return;
    }
    void executeBatch();
  }

  async function loadCameras() {
    loading = true;
    error = '';
    try {
      cameras = await listCameras();
      const tutkCameras = cameras.filter(c => c.error_type === 'tutk_incompatible');
      if (tutkCameras.length === 1) {
        showToast(tutkCameras[0].name + ': ' + t('cameras.tutkIncompatible'), 'warning');
      } else if (tutkCameras.length > 1) {
        showToast(tutkCameras.length + ' ' + t('cameras.tutkToastTitle'), 'warning');
      }
    } catch (e) {
      error = friendlyError(e, 'cameras.failedLoad');
    } finally {
      loading = false;
      if (!loading && cameras.length === 0 && !sessionStorage.getItem('mibee_nvr_onboarding_dismissed')) {
        showOnboarding = true;
      }
    }
    loadHealth();
  }

  async function loadHealth() {
    try {
      const res = await getHealthStatus();
      healthData = res;
    } catch (e) {
      console.warn('Failed to load health:', e);
    }
  }

  function openAddForm(mode: 'mode' | 'scan' | 'manual' = 'mode') {
    editingCamera = null;
    addFlowInitialMode = mode;
    showForm = true;
  }

  function openEditForm(camera: Camera) {
    // Same affordance as the card: clicking edit again closes the inline form.
    editingCamera = editingCamera?.id === camera.id ? null : camera;
  }

  function handleFormSave() {
    showForm = false;
    editingCamera = null;
    showOnboarding = false;
    loadCameras();
  }

  function handleFormCancel() {
    showForm = false;
    editingCamera = null;
  }

  async function handleBackfillNeeded(info: { cameraId: string; count: number; targetCodec: string }): Promise<boolean> {
    return new Promise<boolean>((resolve) => {
      backfillInfo = { ...info, resolve };
    });
  }

  async function handleBackfillConfirm() {
    if (!backfillInfo) return;
    backfillLoading = true;
    try {
      const result = await startBackfill(backfillInfo.cameraId);
      showToast(t('transcoding.backfill.success', { count: String(result.enqueued) }), 'success');
      backfillInfo.resolve(true);
      backfillInfo = null;
    } catch (e) {
      console.warn('Backfill failed:', e);
      showToast(t('transcoding.backfill.error'), 'error');
    } finally {
      backfillLoading = false;
    }
  }

  function handleBackfillCancel() {
    if (!backfillInfo) return;
    backfillInfo.resolve(false);
    backfillInfo = null;
  }

  async function executeConfirmAction() {
    if (!confirmAction) return;
    const { camera, action } = confirmAction;
    confirmAction = null;
    switch (action) {
      case 'stop':
        try {
          await stopCamera(camera.id);
          showToast(t('cameras.stopped'), 'success');
          await loadCameras();
        } catch (e: any) { showToast(friendlyError(e, 'cameras.failedStop'), 'error'); }
        break;
      case 'restart':
        try {
          await stopCamera(camera.id);
          await startCamera(camera.id);
          showToast(t('cameras.cameraUpdated'), 'success');
          await loadCameras();
        } catch (e: any) { showToast(friendlyError(e, 'cameras.failedStart'), 'error'); }
        break;
    }
  }

  async function handleStartCamera(camera: Camera) {
    try {
      await startCamera(camera.id);
      showToast(t('cameras.started'), 'success');
      await loadCameras();
    } catch (e: any) {
      showToast(friendlyError(e, 'cameras.failedStart'), 'error');
    }
  }

  async function handleStopCamera(camera: Camera) {
    confirmAction = { camera, action: 'stop' };
  }

  async function handleRestartCamera(camera: Camera) {
    confirmAction = { camera, action: 'restart' };
  }

  // Track which cameras are currently being re-located (the scan can take ~30s).
  let rediscovering = $state<Set<string>>(new Set());

  async function handleRediscoverCamera(camera: Camera) {
    if (rediscovering.has(camera.id)) return;
    rediscovering = new Set([...rediscovering, camera.id]);
    showToast(t('cameras.action.rediscoverScanning'), 'info');
    try {
      const res = await rediscoverCamera(camera.id);
      if (res.found) {
        showToast(t('cameras.action.rediscoverFound'), 'success');
      } else {
        showToast(t('cameras.action.rediscoverNotFound'), 'warning');
      }
      await loadCameras();
    } catch (e: any) {
      showToast(friendlyError(e, 'cameras.action.rediscoverFailed'), 'error');
    } finally {
      const next = new Set(rediscovering);
      next.delete(camera.id);
      rediscovering = next;
    }
  }

  // Activate a pending_activation camera (auto-discovered, credentials unknown)
  // by supplying ONVIF credentials. The CameraCard dialog collects them and
  // calls this via the onactivate prop.
  async function handleActivateCamera(camera: Camera, credentials: { username: string; password: string }) {
    try {
      await activateCamera(camera.id, credentials);
      showToast(t('cameras.activateSuccess'), 'success');
      await loadCameras();
    } catch (e: any) {
      // The recorder auto-restored (e.g. on NVR restart) and raced with this
      // request — the camera is already in the desired state, so treat it as
      // success rather than a scary red error. Backend returns 409 with
      // code CAMERA_ALREADY_RUNNING (mirrors the /start endpoint).
      if (e instanceof ApiRequestError && e.code === 'CAMERA_ALREADY_RUNNING') {
        showToast(t('errors.CAMERA_ALREADY_RUNNING'), 'info');
        await loadCameras();
        return; // don't re-throw: close the dialog, status is already aligned
      }
      showToast(friendlyError(e, 'cameras.activateFailed'), 'error');
      throw e; // re-throw so CameraCard keeps the dialog open on failure
    }
  }


  async function handleSaveName(camera: Camera, name: string) {
    try {
      await updateCamera(camera.id, { name });
      showToast(t('cameras.nameUpdated'), 'success');
      await loadCameras();
    } catch (e) {
      console.warn('Failed to update camera name:', e);
      showToast(t('cameras.failedUpdate'), 'error');
    }
  }


  onMount(async () => {
    void loadWeakCredentials();
    loadCameras();
    loadHealth();
    loadGroups();
    try {
      const me = await getMe();
      isAdmin = me.role === 'admin';
      void refreshCleanupCandidates();
    } catch {
      isAdmin = false;
    }
    try {
      const list = await listProtocols();
      if (list && list.length > 0) {
        protocols = list;
        protocolsMap = buildProtocolsMap(list);
      }
    } catch (e) { console.warn('Failed to load protocols:', e); }
    try {
      const res = await xiaomiDevices();
      if (res.devices && res.devices.length > 0) {
        xiaomiDeviceList = res.devices;
      }
    } catch (e) { console.warn('Xiaomi not authenticated:', e); }
    try {
      const ts = await getTranscodingSettings();
      globalTranscodingEnabled = ts.enabled;
      // Check hardware H.265 capability
      if (ts.enabled) {
        try {
          const check = await getTranscodingCheck();
          h265Available = check.h265_encoder_type !== 'software';
        } catch (e) { h265Available = false; }
      }
    } catch (e) { /* Transcoding may not be available */ }

    // #1219: one scheduler for visibility/backoff; the list itself is also
    // refreshed by the camera.* SSE subscription below, so this is a fallback.
    const healthPoll = createPoll(loadHealth, { interval: 120_000, immediate: false });
    healthPoll.start();
    return () => healthPoll.stop();
  });

  // Live auto-discover notifications: when the backend's auto-discover service
  // adds a camera, it publishes a 'camera.added' SSE event. Refresh the list and
  // toast so the user sees the new camera immediately (mirrors Hikvision NVR
  // plug-and-play feedback). What the event is — an engine's add, the user's
  // own, an IP update of an existing camera — decides the toast
  // (cameraAddedNotice). The EventSource uses named events (the backend
  // emits event: camera.added), so we addEventListener rather than onmessage.
  $effect(() => {
    let es: EventSource | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout>;
    function connect() {
      es = new EventSource(appendAuthToken(`${API_BASE}/events?filter=camera.`));
      // Status changes arrive on the bus; update the row without waiting for
      // the fallback poll (#1219).
      es.addEventListener('camera.status', () => { void loadCameras(); });
      es.addEventListener('camera.added', (e: MessageEvent) => {
        try {
          const d = JSON.parse(e.data) as CameraAddedEvent;
          void loadCameras();
          void refreshCleanupCandidates();
          const notice = cameraAddedNotice(d);
          if (notice.tone !== 'none') {
            showToast(t(notice.key, { name: d.name ?? '' }), notice.tone);
          }
        } catch { /* ignore malformed event */ }
      });
      es.onerror = () => {
        es?.close();
        es = null;
        // Reconnect after a delay (the events endpoint may have been briefly
        // unavailable, e.g. during a redeploy).
        reconnectTimer = setTimeout(connect, 5000);
      };
    }
    connect();
    return () => {
      es?.close();
      clearTimeout(reconnectTimer);
    };
  });
</script>

<div class="min-h-screen th-bg-primary pt-[68px]">
  <main class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
    <!-- Page Header -->
    <div class="flex flex-col gap-4 mb-6">
      <div class="flex flex-col sm:flex-row sm:items-start justify-between gap-3">
        <div>
          <h2 class="text-2xl font-bold th-text-primary">{t('cameras.title')}</h2>
          <p class="mt-1 text-sm th-text-secondary">
            {t('cameras.headerStats', { active: cameras.length, archived: archiveCount })}
          </p>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <!-- Card/list view toggle (2026-11-30) -->
          <div class="type-seg" role="group" aria-label={t('cameras.viewAria')}>
            <button type="button" class="type-seg-btn {viewMode === 'card' ? 'type-seg-btn--active' : ''}"
              aria-pressed={viewMode === 'card'} title={t('cameras.viewCard')} aria-label={t('cameras.viewCard')}
              onclick={() => changeViewMode('card')}>
              <LayoutGrid size={16} />
            </button>
            <button type="button" class="type-seg-btn {viewMode === 'list' ? 'type-seg-btn--active' : ''}"
              aria-pressed={viewMode === 'list'} title={t('cameras.viewList')} aria-label={t('cameras.viewList')}
              onclick={() => changeViewMode('list')}>
              <List size={16} />
            </button>
          </div>
          <button
            type="button"
            class="btn btn-ghost p-2"
            aria-pressed={hideOffline}
            title={hideOffline ? t('dashboard.showAll') : t('cameras.hideOffline')}
            aria-label={hideOffline ? t('dashboard.showAll') : t('cameras.hideOffline')}
            onclick={() => (hideOffline = !hideOffline)}
          >
            {#if hideOffline}<EyeOff size={16} />{:else}<Eye size={16} />{/if}
          </button>
          {#if hasGroups}
            <!-- Single toggle: collapse all / expand all (user request 2026-11-30) -->
            <button type="button" class="btn btn-ghost p-2"
              title={allGroupsCollapsed ? t('cameras.expandAllGroups') : t('cameras.collapseAllGroups')}
              aria-label={allGroupsCollapsed ? t('cameras.expandAllGroups') : t('cameras.collapseAllGroups')}
              aria-pressed={allGroupsCollapsed}
              onclick={toggleAllSections}>
              {#if allGroupsCollapsed}
                <ChevronsUp size={16} />
              {:else}
                <ChevronsDown size={16} />
              {/if}
            </button>
          {/if}
          {#if isAdmin}
            <!-- Manual permanent cleanup of never-activated, recording-less cameras -->
            <button
              type="button"
              class="btn btn-ghost btn-sm th-color-danger"
              disabled={!cleanupPreview?.count || cleanupRunning}
              title={t('cameras.cleanupUnused.hint')}
              aria-label={t('cameras.cleanupUnused.button', { count: String(cleanupPreview?.count ?? 0) })}
              onclick={openCleanupConfirm}
            >
              {#if cleanupRunning}<Loader2 size={14} class="animate-spin" />{:else}<Trash2 size={14} />{/if}
              {t('cameras.cleanupUnused.button', { count: String(cleanupPreview?.count ?? 0) })}
            </button>
          {/if}
          <!-- One primary action: discovery, manual add and group creation live here -->
          <div class="relative">
            <button
              type="button"
              class="btn btn-primary"
              aria-haspopup="menu"
              aria-expanded={showAddMenu}
              onclick={() => (showAddMenu = !showAddMenu)}
            >
              <Plus size={16} />
              {t('cameras.addCamera')}
              <ChevronDown size={14} />
            </button>
            {#if showAddMenu}
              <div class="fixed inset-0 z-10" onclick={() => (showAddMenu = false)} aria-hidden="true"></div>
              <div class="absolute right-0 top-full mt-1 z-20 card border th-border rounded-lg shadow-lg py-1 min-w-[210px]" role="menu">
                {#if discoverableProtocols.length > 0}
                  <button
                    type="button"
                    role="menuitem"
                    class="w-full flex items-center gap-2 text-left px-4 py-2 text-sm th-text-primary hover:th-bg-hover transition-colors"
                    onclick={() => {
                      showAddMenu = false;
                      openAddForm('scan');
                    }}
                  >
                    <Search size={15} />
                    {t('discovery.scanDevices')}
                  </button>
                {/if}
                <button
                  type="button"
                  role="menuitem"
                  class="w-full flex items-center gap-2 text-left px-4 py-2 text-sm th-text-primary hover:th-bg-hover transition-colors"
                  onclick={() => {
                    showAddMenu = false;
                    openAddForm('manual');
                  }}
                >
                  <Plus size={15} />
                  {t('cameras.addManually')}
                </button>
                <div class="my-1 border-t th-border"></div>
                <button
                  type="button"
                  role="menuitem"
                  class="w-full flex items-center gap-2 text-left px-4 py-2 text-sm th-text-primary hover:th-bg-hover transition-colors"
                  onclick={() => {
                    showAddMenu = false;
                    showNewGroup = true;
                  }}
                >
                  <Folder size={15} />
                  {t('cameras.createGroup')}
                </button>
              </div>
            {/if}
          </div>
        </div>
      </div>
      {#if activeTab === 'active'}
      <div class="relative w-full sm:max-w-md">
        <Search size={16} class="absolute left-3 top-1/2 -translate-y-1/2 th-text-muted pointer-events-none" />
        <input
          type="text"
          class="input pl-9 pr-9"
          placeholder={t('cameras.searchPlaceholder')}
          aria-label={t('cameras.searchPlaceholder')}
          bind:value={searchQuery}
        />
        {#if searchQuery}
          <button
            type="button"
            class="absolute right-2 top-1/2 -translate-y-1/2 p-1 rounded th-text-muted hover:th-text-primary"
            aria-label={t('cameras.searchClear')}
            onclick={() => (searchQuery = '')}
          >
            <X size={14} />
          </button>
        {/if}
      </div>
      {/if}
    </div>

    <!-- Tab Bar -->
    <Tab tabs={tabItems} {activeTab} onchange={(id) => activeTab = id} />

    <!-- Batch toolbar (#1225) -->
    {#if selectedCount > 0}
      <div class="card border th-border p-3 mt-4 flex flex-wrap items-center gap-2">
        <span class="text-sm font-medium">{t('cameras.batch.selected', { n: selectedCount })}</span>
        <select class="input input-sm" bind:value={batchAction} disabled={batchRunning}>
          <option value="enable">{t('cameras.batch.actionEnable')}</option>
          <option value="disable">{t('cameras.batch.actionDisable')}</option>
          <option value="recording_on">{t('cameras.batch.actionRecordingOn')}</option>
          <option value="recording_off">{t('cameras.batch.actionRecordingOff')}</option>
          <option value="archive">{t('cameras.batch.actionArchive')}</option>
        </select>
        <button class="btn btn-ghost btn-sm" onclick={selectAllVisible} disabled={batchRunning}>
          {t('cameras.batch.selectAll')}
        </button>
        <button class="btn btn-ghost btn-sm" onclick={clearSelection} disabled={batchRunning}>
          {t('cameras.batch.clear')}
        </button>
        <button class="btn btn-primary btn-sm" onclick={confirmBatch} disabled={batchRunning}>
          {batchRunning ? t('cameras.batch.running') : t('cameras.batch.run')}
        </button>
        {#if batchProgress}<span class="text-xs th-text-muted">{batchProgress}</span>{/if}
      </div>
    {/if}

    <!-- Error -->
    {#if error}
      <div class="card border th-border-danger p-8 text-center mt-6">
        <div class="flex justify-center mb-4 th-color-danger">
          <AlertCircle size={48} />
        </div>
        <h3 class="text-lg font-medium th-text-primary mb-2">{t('common.error')}</h3>
        <p class="th-text-secondary mb-4">{error}</p>
        <button onclick={loadCameras} class="btn btn-primary btn-sm">{t('common.retry')}</button>
      </div>
    {/if}

    <!-- Loading -->
    {#if loading}
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4 mt-6">
        {#each Array(6) as _}
          <div class="card border th-border p-4 space-y-3 animate-pulse">
            <div class="flex items-center justify-between">
              <div class="h-4 w-28 th-bg-tertiary rounded"></div>
              <div class="h-5 w-16 th-bg-tertiary rounded-full"></div>
            </div>
            <div class="h-3 w-20 th-bg-tertiary rounded"></div>
            <div class="h-3 w-full th-bg-tertiary rounded"></div>
            <div class="border-t th-border pt-3 flex justify-between">
              <div class="h-6 w-10 th-bg-tertiary rounded-full"></div>
              <div class="flex gap-1">
                <div class="h-6 w-6 th-bg-tertiary rounded"></div>
                <div class="h-6 w-6 th-bg-tertiary rounded"></div>
              </div>
            </div>
          </div>
        {/each}
      </div>
    {:else}
      <!-- Active Tab -->
      {#if activeTab === 'active'}

        <!-- Guided add flow (only for a new camera; edit stays inline) -->
        {#if showForm && !editingCamera}
          <AddDeviceFlow
            {protocols}
            {protocolsMap}
            {cameras}
            {xiaomiDeviceList}
            {globalTranscodingEnabled}
            {h265Available}
            groupSuggestions={knownGroups}
            initialMode={addFlowInitialMode}
            onclose={handleFormCancel}
            onsaved={loadCameras}
          />
        {/if}

        <!-- Confirmation Dialog (stop/restart) -->
        {#if confirmAction}
          <ConfirmDialog
            title={confirmAction.action === 'stop' ? t('cameras.stopTitle') : t('cameras.restartTitle')}
            message={confirmAction.action === 'stop'
              ? t('cameras.stopMessage', { name: confirmAction.camera.name })
              : t('cameras.restartMessage', { name: confirmAction.camera.name })}
            confirmText={t('common.confirm')}
            onconfirm={executeConfirmAction}
            oncancel={() => confirmAction = null}
            variant="primary"
          />
        {/if}

        <!-- Camera Grid -->
        {#if cameras.length === 0}
          <div class="card border th-border p-12 text-center mt-6">
            <div class="flex justify-center mb-4 th-text-muted">
              <CameraIcon size={48} />
            </div>
            <h3 class="text-lg font-medium th-text-primary mb-2">{t('cameras.noCameras')}</h3>
            <p class="text-sm th-text-muted mb-4">{t('cameras.noCamerasHint')}</p>
            <button onclick={() => openAddForm()} class="btn btn-primary btn-sm">+ {t('cameras.addCamera')}</button>
          </div>
        {:else}
          <!-- Device type filter (v46, thermal added 2026-11-30): groups organize
               devices into sections; this only cuts by type (camera / thermal /
               audio pickup). Hidden when the deployment has neither pickups nor
               thermal channels. -->
          {#if audioCount > 0 || thermalCount > 0}
            <div class="type-seg mt-4" role="tablist" aria-label={t('cameras.filterAria')}>
              <button type="button" role="tab" aria-selected={typeFilter === 'all'}
                class="type-seg-btn {typeFilter === 'all' ? 'type-seg-btn--active' : ''}"
                onclick={() => (typeFilter = 'all')}>
                {t('cameras.filter.all')}<span class="type-seg-count">{cameras.length}</span>
              </button>
              <button type="button" role="tab" aria-selected={typeFilter === 'camera'}
                class="type-seg-btn {typeFilter === 'camera' ? 'type-seg-btn--active' : ''}"
                onclick={() => (typeFilter = 'camera')}>
                {t('cameras.filter.cameras')}<span class="type-seg-count">{cameraCount}</span>
              </button>
              {#if thermalCount > 0}
                <button type="button" role="tab" aria-selected={typeFilter === 'thermal'}
                  class="type-seg-btn {typeFilter === 'thermal' ? 'type-seg-btn--active' : ''}"
                  onclick={() => (typeFilter = 'thermal')}>
                  {t('cameras.filter.thermal')}<span class="type-seg-count">{thermalCount}</span>
                </button>
              {/if}
              {#if audioCount > 0}
                <button type="button" role="tab" aria-selected={typeFilter === 'audio'}
                  class="type-seg-btn {typeFilter === 'audio' ? 'type-seg-btn--active' : ''}"
                  onclick={() => (typeFilter = 'audio')}>
                  {t('cameras.filter.audio')}<span class="type-seg-count">{audioCount}</span>
                </button>
              {/if}
            </div>
          {/if}
          {#if filteredCameras.length === 0}
            <div class="card border th-border p-8 text-center mt-4 text-sm th-text-muted">
              <p>{t('cameras.filter.empty')}</p>
              {#if hideOffline || typeFilter !== 'all'}
                <button type="button" class="btn btn-ghost btn-sm mt-3" onclick={() => { hideOffline = false; typeFilter = 'all'; }}>
                  {t('dashboard.showAll')}
                </button>
              {/if}
            </div>
          {:else if searchedCameras.length === 0}
            <div class="card border th-border p-8 text-center mt-4 text-sm th-text-muted">
              <p>{t('cameras.searchEmpty')}</p>
              <button type="button" class="btn btn-ghost btn-sm mt-3" onclick={() => (searchQuery = '')}>
                {t('cameras.searchClear')}
              </button>
            </div>
          {:else}
            <!-- Grouped device grid (v37/v46): named group sections with
                 collapsible headers (inline rename + delete), drag & drop
                 between sections, ungrouped bucket last — over the
                 type-filtered list. When no group exists at all, hasGroups
                 is false and this renders the flat grid. -->
            {#each groupedSections as grp (grp.name)}
              {@const collapsed = collapsedGroups.has(grp.name)}
              <div
                class="camera-group-section {hasGroups && dragOverGroup === grp.name ? 'camera-group-section--drop' : ''}"
                role="group"
                aria-label={grp.name || t('cameras.groupUngrouped')}
                ondragover={hasGroups ? (e) => onSectionDragOver(e, grp.name) : undefined}
                ondragleave={hasGroups ? (e) => onSectionDragLeave(e, grp.name) : undefined}
                ondrop={hasGroups ? (e) => onSectionDrop(e, grp.name) : undefined}
              >
                {#if hasGroups}
                  {#if renamingGroup === grp.name}
                    <div class="mt-6 camera-group-header rounded-lg px-3 py-2 flex items-center gap-2">
                      <input
                        type="text"
                        class="input h-8 max-w-[260px] text-sm"
                        bind:value={renameValue}
                        use:autofocus
                        onkeydown={(e) => {
                          if (e.key === 'Enter') commitRename();
                          else if (e.key === 'Escape') renamingGroup = null;
                        }}
                        onblur={() => { if (renamingGroup === grp.name) commitRename(); }}
                        placeholder={t('cameras.groupNamePlaceholder')}
                      />
                      <button class="btn btn-primary btn-sm" onclick={commitRename}>{t('cameras.save')}</button>
                      <button class="btn btn-secondary btn-sm" onclick={() => { renamingGroup = null; }}>{t('common.cancel')}</button>
                    </div>
                  {:else}
                    <div
                      class="mt-6 camera-group-header rounded-lg px-3 py-2 flex items-center gap-2 select-none {reorderDragOver === grp.name ? 'camera-group-header--insert' : ''}"
                      ondragover={hasGroups ? (e) => onHeaderDragOver(e, grp.name) : undefined}
                      ondragleave={hasGroups ? (e) => onHeaderDragLeave(e, grp.name) : undefined}
                      ondrop={hasGroups ? (e) => onHeaderDrop(e, grp.name) : undefined}
                    >
                      <button type="button"
                        class="flex items-center gap-2 flex-1 min-w-0 text-left {grp.name ? 'cursor-grab active:cursor-grabbing' : ''}"
                        title={grp.name ? t('cameras.groupReorderHint') : undefined}
                        draggable={grp.name ? 'true' : undefined}
                        ondragstart={grp.name ? (e) => onHeaderDragStart(e, grp.name) : undefined}
                        onclick={() => toggleGroupCollapse(grp.name)}
                        aria-expanded={!collapsed}>
                        {#if collapsed}
                          <ChevronRight size={16} class="th-text-secondary shrink-0" />
                        {:else}
                          <ChevronDown size={16} class="th-text-secondary shrink-0" />
                        {/if}
                        {#if collapsed}
                          <Folder size={16} class="camera-group-icon shrink-0" />
                        {:else}
                          <FolderOpen size={16} class="camera-group-icon shrink-0" />
                        {/if}
                        <span class="camera-group-title truncate">
                          {grp.name || t('cameras.groupUngrouped')}
                        </span>
                        <span class="camera-group-count shrink-0">{grp.cameras.length}</span>
                      </button>
                      {#if grp.name}
                        <button type="button" class="btn btn-ghost btn-sm shrink-0 p-1.5"
                          title={t('cameras.renameGroup')} aria-label={t('cameras.renameGroup')}
                          onclick={() => startRename(grp.name)}>
                          <Pencil size={14} />
                        </button>
                        <button type="button" class="btn btn-ghost btn-sm shrink-0 p-1.5 th-color-danger"
                          title={t('cameras.deleteGroup')} aria-label={t('cameras.deleteGroup')}
                          onclick={() => { deleteGroupConfirm = grp.name; }}>
                          <Trash2 size={14} />
                        </button>
                      {/if}
                    </div>
                  {/if}
                {/if}
                {#if !hasGroups || !collapsed}
                  {#if hasGroups && grp.cameras.length === 0}
                    <!-- Empty group (registered but no member yet): drop hint -->
                    <div class="mt-3 border-2 border-dashed th-border rounded-lg p-8 text-center text-sm th-text-muted">
                      {t('cameras.groupDropHint')}
                    </div>
                  {:else if viewMode === 'list'}
                    <div class="space-y-2 {hasGroups ? 'camera-group-members mt-2' : 'mt-6'}">
                      {#each grp.cameras as camera (camera.id)}
                        <CameraListRow
                          {camera}
                          health={healthData[camera.id]}
                          selectable={true}
                          selected={selectedIds.has(camera.id)}
                          onselect={toggleSelected}
                          onsaveName={handleSaveName}
                          onedit={openEditForm}
                          ondelete={openArchiveConfirm}
                          onstart={handleStartCamera}
                          onstop={handleStopCamera}
                          onrestart={handleRestartCamera}
                          onrediscover={handleRediscoverCamera}
                          onactivate={handleActivateCamera}
                        />
                        <!-- Inline Edit Form for this camera -->
                        {#if editingCamera && editingCamera.id === camera.id}
                          <div class="animate-slide-down relative">
                            <button
                              type="button"
                              class="btn btn-ghost absolute right-3 top-3 z-10 p-1"
                              onclick={handleFormCancel}
                              aria-label={t('common.close')}
                              title={t('common.close')}
                            >
                              <X size={16} />
                            </button>
                            <CameraForm
                              {editingCamera}
                              {protocols}
                              {protocolsMap}
                              {xiaomiDeviceList}
                              globalTranscodingEnabled={globalTranscodingEnabled}
                              h265Available={h265Available}
                              groupSuggestions={knownGroups}
                              onsave={handleFormSave}
                              oncancel={handleFormCancel}
                              onbackfillneeded={handleBackfillNeeded}
                            />
                          </div>
                        {/if}
                      {/each}
                    </div>
                  {:else}
                    <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4 {hasGroups ? 'camera-group-members mt-2' : 'mt-6'}">
                      {#each grp.cameras as camera (camera.id)}
                        <div class="relative">
                        <CameraCard
                          {camera}
                          {protocolsMap}
                          health={healthData[camera.id]}
                          groupDraggable={true}
                          selectable={true}
                          selected={selectedIds.has(camera.id)}
                          onselect={toggleSelected}
                          onedit={openEditForm}
                          ondelete={openArchiveConfirm}
                          onstart={handleStartCamera}
                          onstop={handleStopCamera}
                          onrestart={handleRestartCamera}
                          onrediscover={handleRediscoverCamera}
                          onactivate={handleActivateCamera}
                          onsaveName={handleSaveName}
                        />
                        </div>
                        <!-- Inline Edit Form for this camera -->
                        {#if editingCamera && editingCamera.id === camera.id}
                          <div class="col-span-1 sm:col-span-2 lg:col-span-3 animate-slide-down relative">
                            <button
                              type="button"
                              class="btn btn-ghost absolute right-3 top-3 z-10 p-1"
                              onclick={handleFormCancel}
                              aria-label={t('common.close')}
                              title={t('common.close')}
                            >
                              <X size={16} />
                            </button>
                            <CameraForm
                              {editingCamera}
                              {protocols}
                              {protocolsMap}
                              {xiaomiDeviceList}
                              globalTranscodingEnabled={globalTranscodingEnabled}
                              h265Available={h265Available}
                              groupSuggestions={knownGroups}
                              onsave={handleFormSave}
                              oncancel={handleFormCancel}
                              onbackfillneeded={handleBackfillNeeded}
                            />
                          </div>
                        {/if}
                      {/each}
                    </div>
                  {/if}
                {/if}
              </div>
            {/each}
          {/if}
        {/if}
      {:else}
      {/if}
    {/if}

    <!-- Archived Tab (own component; content gated on `active` so the
         cleanup-progress poll survives tab switches). -->
    <ArchivesTab bind:this={archivesTab} active={activeTab === 'archived'} oncount={(n) => archiveCount = n} />
  </main>

  <!-- Archive Confirm Dialog -->
  {#if archiveConfirm}
    <ArchiveConfirmDialog
      cameraName={archiveConfirm.name}
      recordingCount={archiveConfirmCount}
      totalSize={archiveConfirmStatsLoading ? '...' : formatFileSize(archiveConfirmSize)}
      loading={archiveLoading}
      onconfirm={async () => {
        archiveLoading = true;
        try {
          await deleteCamera(archiveConfirm!.id);
          showToast(t('cameras.cameraArchived'), 'success');
          archiveConfirm = null;
          await Promise.all([loadCameras(), archivesTab?.refresh()]);
        } catch (e) {
          showToast(t('cameras.failedArchive'), 'error');
        } finally {
          archiveLoading = false;
        }
      }}
      oncancel={() => { if (!archiveLoading) archiveConfirm = null; }}
    />
  {/if}

  <!-- Backfill Confirm Dialog -->
  {#if backfillInfo}
    <ConfirmDialog
      title={t('transcoding.backfill.confirm_title', { camera: editingCamera?.name || '' })}
      message={t('transcoding.backfill.confirm_message', {
        count: String(backfillInfo.count),
        codec: backfillInfo.targetCodec.toUpperCase(),
      })}
      confirmText={t('transcoding.backfill.confirm_button')}
      cancelText={t('recordings.cancel')}
      onconfirm={handleBackfillConfirm}
      oncancel={handleBackfillCancel}
      variant="primary"
      loading={backfillLoading}
    />
  {/if}

  <!-- Onboarding overlay for first-time users -->
  {#if showOnboarding && cameras.length === 0}
    <OnboardingOverlay
      onaddcamera={() => { showOnboarding = false; openAddForm(); }}
      oncomplete={() => { showOnboarding = false; window.location.hash = '#/recordings'; }}
      onskip={() => { showOnboarding = false; }}
    />
  {/if}

  <!-- New-group dialog (v37 restored) -->
  {#if showNewGroup}
    <div class="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-50" role="dialog" aria-modal="true">
      <div class="card max-w-sm w-full p-6">
        <h3 class="text-lg font-semibold th-text-primary mb-4">{t('cameras.createGroup')}</h3>
        <input
          type="text"
          class="input mb-5"
          bind:value={newGroupName}
          use:autofocus
          placeholder={t('cameras.groupNamePlaceholder')}
          onkeydown={(e) => {
            if (e.key === 'Enter') createGroup();
            else if (e.key === 'Escape') showNewGroup = false;
          }}
        />
        <div class="flex justify-end gap-2">
          <button class="btn btn-secondary btn-sm" onclick={() => { showNewGroup = false; }}>{t('common.cancel')}</button>
          <button class="btn btn-primary btn-sm" onclick={createGroup}>{t('cameras.createGroup')}</button>
        </div>
      </div>
    </div>
  {/if}

  <!-- Manual permanent cleanup confirmation (never activated + no recordings) -->
  {#if cleanupConfirm}
    <ConfirmDialog
      title={t('cameras.cleanupUnused.title')}
      message={t('cameras.cleanupUnused.message', { count: String(cleanupPreview?.count ?? 0) })}
      confirmText={t('cameras.cleanupUnused.confirm', { count: String(cleanupPreview?.count ?? 0) })}
      cancelText={t('common.cancel')}
      onconfirm={confirmCleanupUnused}
      oncancel={() => { if (!cleanupRunning) cleanupConfirm = false; }}
      variant="danger"
      loading={cleanupRunning}
    />
  {/if}

  <!-- Delete-group confirmation (v37 restored) -->
  {#if deleteGroupConfirm}
    {@const groupCameraCount = cameras.filter(c => (c.group || '').trim() === deleteGroupConfirm).length}
    <ConfirmDialog
      title={t('cameras.deleteGroupTitle')}
      message={t('cameras.deleteGroupMessage', {
        name: deleteGroupConfirm,
        count: String(groupCameraCount),
      })}
      confirmText={t('common.confirm')}
      cancelText={t('common.cancel')}
      onconfirm={confirmDeleteGroup}
      oncancel={() => { deleteGroupConfirm = null; }}
      variant="danger"
    />
  {/if}
</div>

<style>
  /* Device type segmented filter (device management, v46) */
  .type-seg {
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--border, #262626);
    border-radius: 0.5rem;
    overflow: hidden;
    font-size: 0.75rem;
    line-height: 1rem;
  }
  .type-seg-btn {
    display: inline-flex;
    align-items: center;
    gap: 0.375rem;
    padding: 0.375rem 0.75rem;
    border: none;
    color: var(--text-secondary, #a1a1a1);
    background: transparent;
    cursor: pointer;
    transition: all 120ms ease-out;
  }
  .type-seg-btn + .type-seg-btn {
    border-left: 1px solid var(--border, #262626);
  }
  .type-seg-btn:hover,
  .type-seg-btn--active {
    color: var(--color-primary, #7c3aed);
    background: color-mix(in srgb, var(--color-primary, #7c3aed) 12%, transparent);
  }
  .type-seg-count {
    font-size: 0.6875rem;
    opacity: 0.7;
  }

  /* Group sections (v37 restored): drop-target highlight while a device drag
     hovers a section, and the insertion line while a group header is dragged
     over another header. */
  .camera-group-section {
    border-radius: 0.5rem;
  }
  /* Group vs. member hierarchy (user request 2026-11-30): the section header is
     a primary-tinted bar with a folder icon; members sit inside an indented
     rail so a glance separates "group" from "camera". */
  .camera-group-header {
    background: color-mix(in srgb, var(--color-primary, #7c3aed) 8%, var(--bg-elevated, #1a1a1a));
    border: 1px solid color-mix(in srgb, var(--color-primary, #7c3aed) 24%, var(--border, #262626));
    border-left: 3px solid var(--color-primary, #7c3aed);
  }
  .camera-group-icon {
    color: var(--color-primary, #7c3aed);
  }
  .camera-group-title {
    font-weight: 600;
    color: var(--text-primary);
    letter-spacing: 0.01em;
  }
  .camera-group-count {
    min-width: 1.5rem;
    text-align: center;
    padding: 0.0625rem 0.5rem;
    border-radius: 9999px;
    font-size: 0.6875rem;
    font-weight: 600;
    color: var(--color-primary, #7c3aed);
    background: color-mix(in srgb, var(--color-primary, #7c3aed) 14%, transparent);
  }
  .camera-group-members {
    margin-left: 0.5rem;
    padding-left: 0.75rem;
    border-left: 2px solid color-mix(in srgb, var(--color-primary, #7c3aed) 22%, transparent);
  }
  .camera-group-section--drop {
    background-color: color-mix(in srgb, var(--color-primary, #7c3aed) 8%, transparent);
    outline: 2px dashed var(--color-primary, #7c3aed);
    outline-offset: 2px;
  }
  .camera-group-header--insert {
    box-shadow: 0 -2px 0 0 var(--color-primary, #7c3aed);
  }
</style>
