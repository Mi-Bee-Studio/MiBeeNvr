<script lang="ts">
  import { ptzMove, ptzStop, getPTZPresets, goToPTZPreset, getPatrol, patrolAction } from '$lib/api';
  import type { PTZPreset, PatrolInfo, PatrolAction } from '$lib/api';
  import { t } from '$lib/i18n';
  import { ChevronUp, ChevronDown, ChevronLeft, ChevronRight, ZoomIn, ZoomOut } from 'lucide-svelte';
  let { cameraId, enabled = false, protocol = '' }: { cameraId: string; enabled?: boolean; protocol?: string } = $props();

  let moving = $state<string | null>(null);
  let error = $state('');
  let errorTimer: ReturnType<typeof setTimeout> | null = null;

  // Move speed steps shared by every protocol: ONVIF uses the magnitude as
  // the velocity component, the backend maps it onto GB speed bytes
  // (magnitude*255) and Xiaomi motor speed (magnitude*10).
  const SPEED_STEPS = [0.25, 0.5, 1.0] as const;
  let speedLevel = $state(1);

  function reportPtzError(e: unknown) {
    // AbortError = our own rapid-tap cancel, not a failure.
    if (e instanceof DOMException && e.name === 'AbortError') return;
    const msg = e instanceof Error ? e.message : String(e);
    error = msg ? `PTZ: ${msg}` : 'PTZ command failed';
    if (errorTimer) clearTimeout(errorTimer);
    errorTimer = setTimeout(() => (error = ''), 4000);
  }
  let presets = $state<PTZPreset[]>([]);
  let selectedPreset = $state('');
  let goingToPreset = $state(false);
  // AbortController for the in-flight move request: if the user taps very
  // quickly (pointerdown → pointerup in <120ms), the move request may still be
  // in flight when stop is sent. Aborting the move prevents the camera from
  // receiving a late move AFTER stop (which would leave it turning forever).
  let moveAbort: AbortController | null = null;

  function onPointerDown(direction: string) {
    moving = direction;
    // Cancel any previous in-flight move/stop so rapid taps don't interleave.
    if (moveAbort) { moveAbort.abort(); }
    moveAbort = new AbortController();
    // Map direction to a continuous-move velocity vector. The backend routes
    // it per protocol: ONVIF native, GB28181 direction bits (speed ∝
    // magnitude), Xiaomi motor direction/speed.
    const s = SPEED_STEPS[speedLevel];
    let pan = 0, tilt = 0, zoom = 0;
    switch (direction) {
      case 'up':    tilt =  s; break;
      case 'down':  tilt = -s; break;
      case 'left':  pan  = -s; break;
      case 'right': pan  =  s; break;
      case 'zoom_in':  zoom =  s; break;
      case 'zoom_out': zoom = -s; break;
    }
    ptzMove(cameraId, { mode: 'continuous', pan, tilt, zoom }, moveAbort.signal).catch(reportPtzError);
  }

  function onPointerUp() {
    if (!moving) return;
    moving = null;
    // Abort the in-flight move so it can't arrive after stop.
    if (moveAbort) { moveAbort.abort(); moveAbort = null; }
    // A failed stop leaves the camera turning — surface it instead of
    // swallowing (rapid-tap AbortError is filtered inside reportPtzError).
    ptzStop(cameraId).catch(reportPtzError);
  }

  // Load presets when enabled (ONVIF only; Xiaomi has no preset support)
  $effect(() => {
    if (enabled && cameraId && protocol !== 'xiaomi') {
      loadPresets();
    }
  });

  async function loadPresets() {
    try {
      presets = await getPTZPresets(cameraId);
    } catch {
      presets = [];
    }
  }

  async function handleGoToPreset() {
    if (!selectedPreset) return;
    goingToPreset = true;
    try {
      await goToPTZPreset(cameraId, selectedPreset);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Preset goto failed';
    } finally {
      goingToPreset = false;
      selectedPreset = '';
    }
  }
  let isXiaomi = $derived(protocol === 'xiaomi');

  // Preset patrol (#1443): status + start/pause/resume/stop. ONVIF cameras
  // only (the engine drives ONVIF presets / the device's native tour).
  let patrolInfo = $state<PatrolInfo | null>(null);
  let patrolBusy = $state(false);
  const isOnvif = $derived(protocol === 'onvif');
  $effect(() => {
    if (enabled && cameraId && isOnvif) {
      loadPatrol();
    }
  });
  async function loadPatrol() {
    try {
      patrolInfo = await getPatrol(cameraId);
    } catch {
      patrolInfo = null;
    }
  }
  async function handlePatrol(action: PatrolAction) {
    patrolBusy = true;
    try {
      await patrolAction(cameraId, action);
      await loadPatrol();
    } catch (e) {
      reportPtzError(e);
    } finally {
      patrolBusy = false;
    }
  }
  const patrolState = $derived(patrolInfo?.status?.state ?? 'stopped');
  const patrolLabel = $derived(
    ({
      running: t('ptz.patrolRunning'),
      paused: t('ptz.patrolPaused'),
      paused_manual: t('ptz.patrolPausedManual'),
      idle: t('ptz.patrolIdle'),
      stopped: t('ptz.patrolStopped'),
    } as Record<string, string>)[patrolState] ?? t('ptz.patrolStopped'),
  );
  const patrolTier = $derived(patrolInfo?.status?.tier === 'native' ? t('ptz.patrolNative') : t('ptz.patrolNvr'));
</script>

<!-- Losing the window (alt-tab / mobile app switch) must stop an in-flight
     move — pointerup never fires in those cases and the camera would keep
     turning until the server-side ContinuousMove timeout. -->
<svelte:window onblur={onPointerUp} />

{#if enabled}
  <div class="ptz-panel">
    <div class="ptz-label">{t('ptz.control')}</div>

    {#if error}
      <div class="ptz-error">{error}</div>
    {/if}

    <!-- Direction pad: 3x3 grid -->
    <div class="ptz-grid">
      <div class="ptz-cell"></div>
      <button
        class="ptz-btn"
        class:ptz-btn-active={moving === 'up'}
        onpointerdown={() => onPointerDown('up')}
        onpointerup={onPointerUp}
        onpointerleave={onPointerUp}
        onpointercancel={onPointerUp}
        aria-label={t('ptz.up')}
      >
        <ChevronUp size={18} />
      </button>
      <div class="ptz-cell"></div>

      <button
        class="ptz-btn"
        class:ptz-btn-active={moving === 'left'}
        onpointerdown={() => onPointerDown('left')}
        onpointerup={onPointerUp}
        onpointerleave={onPointerUp}
        onpointercancel={onPointerUp}
        aria-label={t('ptz.left')}
      >
        <ChevronLeft size={18} />
      </button>
      <div class="ptz-center">
        {#if moving}
          <span class="ptz-dot"></span>
        {/if}
      </div>
      <button
        class="ptz-btn"
        class:ptz-btn-active={moving === 'right'}
        onpointerdown={() => onPointerDown('right')}
        onpointerup={onPointerUp}
        onpointerleave={onPointerUp}
        onpointercancel={onPointerUp}
        aria-label={t('ptz.right')}
      >
        <ChevronRight size={18} />
      </button>

      <div class="ptz-cell"></div>
      <button
        class="ptz-btn"
        class:ptz-btn-active={moving === 'down'}
        onpointerdown={() => onPointerDown('down')}
        onpointerup={onPointerUp}
        onpointerleave={onPointerUp}
        onpointercancel={onPointerUp}
        aria-label={t('ptz.down')}
      >
        <ChevronDown size={18} />
      </button>
      <div class="ptz-cell"></div>
    </div>

    <!-- Speed selector: magnitude maps per protocol on the backend -->
    <div class="ptz-speed-row" role="group" aria-label={t('ptz.speed')}>
      {#each [{ key: 'ptz.speedSlow', i: 0 }, { key: 'ptz.speedMedium', i: 1 }, { key: 'ptz.speedFast', i: 2 }] as step (step.i)}
        <button
          class="ptz-speed-btn"
          class:ptz-speed-active={speedLevel === step.i}
          onclick={() => (speedLevel = step.i)}
          aria-label={t(step.key)}
        >
          {t(step.key)}
        </button>
      {/each}
    </div>

    <!-- Zoom controls (ONVIF/GB only; Xiaomi PT cams have no optical zoom) -->
    {#if !isXiaomi}
    <div class="ptz-zoom-row">
      <button
        class="ptz-btn ptz-btn-zoom"
        class:ptz-btn-active={moving === 'zoom_in'}
        onpointerdown={() => onPointerDown('zoom_in')}
        onpointerup={onPointerUp}
        onpointerleave={onPointerUp}
        onpointercancel={onPointerUp}
        aria-label={t('ptz.zoomIn')}
      >
        <ZoomIn size={16} />
        <span class="ptz-btn-label">{t('ptz.zoomIn')}</span>
      </button>
      <button
        class="ptz-btn ptz-btn-zoom"
        class:ptz-btn-active={moving === 'zoom_out'}
        onpointerdown={() => onPointerDown('zoom_out')}
        onpointerup={onPointerUp}
        onpointerleave={onPointerUp}
        onpointercancel={onPointerUp}
        aria-label={t('ptz.zoomOut')}
      >
        <ZoomOut size={16} />
        <span class="ptz-btn-label">{t('ptz.zoomOut')}</span>
      </button>
    </div>
    {/if}
    <!-- Preset quick-access (ONVIF only) -->
    {#if !isXiaomi && presets.length > 0}
      <div class="ptz-presets">
        <select
          class="ptz-preset-select"
          bind:value={selectedPreset}
          onchange={handleGoToPreset}
          disabled={goingToPreset}
        >
          <option value="">{t('ptz.selectPreset')}</option>
          {#each presets as preset (preset.token)}
            <option value={preset.token}>{preset.name}</option>
          {/each}
        </select>
      </div>
    {/if}
    <!-- Preset patrol row (#1443, ONVIF only) -->
    {#if isOnvif && patrolInfo}
      <div class="ptz-patrol">
        <div class="ptz-patrol-head">
          <span class="ptz-patrol-label">{t('ptz.patrol')}</span>
          <span class="ptz-patrol-status" class:ptz-patrol-active={patrolState === 'running'}>
            {patrolLabel}{#if patrolState === 'running'}<span class="ptz-patrol-tier">· {patrolTier}</span>{/if}
          </span>
        </div>
        <div class="ptz-patrol-btns">
          {#if patrolState === 'stopped'}
            <button class="ptz-patrol-btn" disabled={patrolBusy} onclick={() => handlePatrol('start')}>{t('ptz.patrolStart')}</button>
          {:else}
            {#if patrolState === 'running' || patrolState === 'idle'}
              <button class="ptz-patrol-btn" disabled={patrolBusy} onclick={() => handlePatrol('pause')}>{t('ptz.patrolPause')}</button>
            {:else}
              <button class="ptz-patrol-btn" disabled={patrolBusy} onclick={() => handlePatrol('resume')}>{t('ptz.patrolResume')}</button>
            {/if}
            <button class="ptz-patrol-btn ptz-patrol-stop" disabled={patrolBusy} onclick={() => handlePatrol('stop')}>{t('ptz.patrolStop')}</button>
          {/if}
        </div>
      </div>
    {/if}
  </div>
{/if}

<style>
  .ptz-panel {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.5rem;
    padding: 0.75rem;
    background-color: var(--bg-elevated);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
  }

  .ptz-label {
    font-size: 0.75rem;
    font-weight: 500;
    color: var(--text-secondary);
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .ptz-error {
    font-size: 0.75rem;
    color: var(--color-danger);
    text-align: center;
    padding: 0.25rem 0.5rem;
    background-color: rgba(239, 68, 68, 0.1);
    border-radius: var(--radius-sm);
    width: 100%;
  }

  .ptz-grid {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 4px;
    width: fit-content;
  }

  .ptz-cell {
    width: 2.75rem;
    height: 2.75rem;
  }

  .ptz-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    min-width: 2.75rem;
    min-height: 2.75rem;
    width: 2.75rem;
    height: 2.75rem;
    border-radius: var(--radius-sm);
    background-color: var(--bg-tertiary);
    border: 1px solid var(--border);
    color: var(--text-secondary);
    cursor: pointer;
    transition: all var(--duration-fast) var(--ease-out);
    user-select: none;
    touch-action: none;
  }

  .ptz-btn:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
    border-color: var(--border-hover);
  }

  .ptz-btn-active {
    background-color: var(--color-primary);
    color: #ffffff;
    border-color: var(--color-primary);
  }

  .ptz-center {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 2.75rem;
    height: 2.75rem;
    border-radius: 50%;
    background-color: var(--bg-tertiary);
    border: 1px solid var(--border);
  }

  .ptz-dot {
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background-color: var(--color-primary);
    animation: pulse 0.8s ease-in-out infinite alternate;
  }

  @keyframes pulse {
    from { opacity: 0.5; }
    to { opacity: 1; }
  }

  .ptz-speed-row {
    display: flex;
    gap: 4px;
    width: 100%;
    justify-content: center;
  }

  .ptz-speed-btn {
    flex: 1;
    padding: 0.1875rem 0.375rem;
    border-radius: var(--radius-sm);
    background-color: var(--bg-tertiary);
    border: 1px solid var(--border);
    color: var(--text-secondary);
    font-size: 0.6875rem;
    cursor: pointer;
    transition: all var(--duration-fast) var(--ease-out);
    user-select: none;
  }

  .ptz-speed-btn:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
    border-color: var(--border-hover);
  }

  .ptz-speed-active {
    background-color: var(--color-primary);
    color: #ffffff;
    border-color: var(--color-primary);
  }

  .ptz-zoom-row {
    display: flex;
    gap: 0.5rem;
    width: 100%;
    justify-content: center;
  }

  .ptz-btn-zoom {
    width: auto;
    padding: 0 0.625rem;
    gap: 0.25rem;
  }

  .ptz-btn-label {
    font-size: 0.6875rem;
    font-weight: 500;
  }

  .ptz-presets {
    width: 100%;
    padding-top: 0.375rem;
    border-top: 1px solid var(--border);
  }

  .ptz-preset-select {
    width: 100%;
    padding: 0.375rem 0.5rem;
    background-color: var(--bg-tertiary);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    color: var(--text-secondary);
    font-size: 0.6875rem;
    cursor: pointer;
    transition: all var(--duration-fast) var(--ease-out);
    appearance: none;
    -webkit-appearance: none;
    background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 24 24' fill='none' stroke='%23737373' stroke-width='2'%3E%3Cpath d='m6 9 6 6 6-6'/%3E%3C/svg%3E");
    background-repeat: no-repeat;
    background-position: right 0.5rem center;
    padding-right: 1.5rem;
  }

  .ptz-preset-select:hover {
    border-color: var(--border-hover);
    color: var(--text-primary);
  }

  .ptz-preset-select:focus {
    outline: none;
    border-color: var(--color-primary);
    box-shadow: var(--focus-ring);
  }
  .ptz-patrol {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    width: 100%;
    padding-top: 0.25rem;
    border-top: 1px solid var(--border);
  }

  .ptz-patrol-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }

  .ptz-patrol-label {
    font-size: 0.7rem;
    color: var(--text-secondary);
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .ptz-patrol-status {
    font-size: 0.7rem;
    color: var(--text-secondary);
  }

  .ptz-patrol-active {
    color: var(--color-success, #22c55e);
    font-weight: 600;
  }

  .ptz-patrol-tier {
    color: var(--text-secondary);
    font-weight: 400;
  }

  .ptz-patrol-btns {
    display: flex;
    gap: 0.375rem;
  }

  .ptz-patrol-btn {
    flex: 1;
    padding: 0.3rem 0.4rem;
    font-size: 0.75rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-elevated);
    color: var(--text-primary);
    cursor: pointer;
  }

  .ptz-patrol-btn:hover:not(:disabled) {
    background: var(--bg-hover, var(--bg-elevated));
  }

  .ptz-patrol-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .ptz-patrol-stop {
    color: var(--color-danger);
  }
</style>
