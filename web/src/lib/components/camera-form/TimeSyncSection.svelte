<script lang="ts">
  // Time sync (#time-sync): per-camera auto opt-in + live clock status with
  // manual corrections. Extracted verbatim from CameraForm.svelte — the
  // parent keeps formAutoTimeSync (payload) as a bindable and passes the
  // editing camera's id for the status endpoints.
  import { t } from '$lib/i18n';
  import { fmtSkew } from '$lib/camera-form-helpers';
  import { getCameraTime, syncCameraTime, pointCameraAtNVR } from '$lib/api';
  import { friendlyError } from '$lib/errors';
  import type { CameraTimeStatus } from '$lib/api';

  interface Props {
    cameraId: string;
    formAutoTimeSync: boolean;
  }

  let { cameraId, formAutoTimeSync = $bindable(true) }: Props = $props();

  let timeStatus = $state<CameraTimeStatus | null>(null);
  let timeBusy = $state(false);
  let timeMsg = $state('');

  // --- Time sync actions (#time-sync) ---
  async function refreshTimeStatus(): Promise<void> {
    timeBusy = true;
    timeMsg = '';
    try {
      timeStatus = await getCameraTime(cameraId);
    } catch (e) {
      timeMsg = friendlyError(e);
    } finally {
      timeBusy = false;
    }
  }

  async function syncTimeNow(): Promise<void> {
    timeBusy = true;
    timeMsg = '';
    try {
      const res = await syncCameraTime(cameraId);
      if (res.changed) {
        timeMsg = t('cameras.timeSyncSynced', { values: { s: res.after_seconds.toFixed(1) } });
      } else {
        timeMsg = t('cameras.timeSyncNoChange');
      }
      await refreshTimeStatus();
    } catch (e) {
      timeMsg = friendlyError(e);
    } finally {
      timeBusy = false;
    }
  }

  async function useNVRAsNTP(): Promise<void> {
    timeBusy = true;
    timeMsg = '';
    try {
      const res = await pointCameraAtNVR(cameraId);
      timeMsg = t('cameras.timeSyncNTPDone', { values: { server: res.server || 'NVR' } });
      await refreshTimeStatus();
    } catch (e) {
      timeMsg = friendlyError(e);
    } finally {
      timeBusy = false;
    }
  }
</script>

<details class="group rounded-lg border th-border-default">
  <summary class="flex cursor-pointer select-none items-center gap-2 px-3 py-2 text-sm font-medium">
    {t('cameras.timeSyncTitle')}
    {#if timeStatus?.available}
      <span class="text-xs th-text-muted">{t('cameras.timeSyncSkew')}: {fmtSkew(timeStatus.skew_seconds)}</span>
    {/if}
  </summary>
  <div class="space-y-2 px-3 pb-3">
    {#if !cameraId.startsWith('gb-')}
      <!-- auto_time_sync is an ONVIF-loop opt-in; GB cameras are not in the loop -->
      <div class="flex items-center gap-2">
        <input id="cam-auto-time-sync" type="checkbox" class="checkbox" bind:checked={formAutoTimeSync} />
        <label for="cam-auto-time-sync" class="input-label cursor-pointer">
          {t('cameras.timeSyncAuto')}
        </label>
      </div>
      <p class="text-xs th-text-muted">{t('cameras.timeSyncAutoHint')}</p>
    {/if}

    {#if timeStatus}
      {#if timeStatus.gb_camera}
        <!-- GB camera: the clock is device-managed (GB spec has no platform
             time control). Honest observation surface instead of an error. -->
        <div class="text-sm space-y-1">
          <p class="text-amber-500">{t('cameras.timeSyncGBTitle')}</p>
          <p class="text-xs th-text-muted">{t('cameras.timeSyncGBHint')}</p>
          <div class="text-xs th-text-muted flex flex-wrap gap-x-4 gap-y-1">
            <span>{t('cameras.timeSyncGBJumps', { values: { n: String(timeStatus.rtp_clock_jumps ?? 0) } })}</span>
            <span>{timeStatus.sntp_enabled ? t('cameras.timeSyncSNTPOn') : t('cameras.timeSyncSNTPOff')}</span>
          </div>
          {#if (timeStatus.rtp_clock_jumps ?? 0) > 10}
            <p class="text-xs text-amber-500">{t('cameras.timeSyncGBJumpsHigh')}</p>
          {/if}
        </div>
      {:else if timeStatus.available}
        <div class="text-sm th-text-muted flex flex-wrap gap-x-4 gap-y-1">
          <span>{t('cameras.timeSyncSkew')}: <span class="font-mono">{fmtSkew(timeStatus.skew_seconds ?? 0)}</span></span>
          {#if timeStatus.datetime_type}
            <span>{t('cameras.timeSyncMode')}: {timeStatus.datetime_type}</span>
          {/if}
          {#if timeStatus.timezone}
            <span>{t('cameras.timeSyncZone')}: {timeStatus.timezone}</span>
          {/if}
          <span>{timeStatus.sntp_enabled ? t('cameras.timeSyncSNTPOn') : t('cameras.timeSyncSNTPOff')}</span>
        </div>
      {:else}
        <p class="text-sm text-amber-500">{t('cameras.timeSyncUnavailable')}{timeStatus.error ? ` (${timeStatus.error})` : ''}</p>
      {/if}
      {#if !timeStatus.gb_camera && !timeStatus.credentials}
        <p class="text-xs th-text-muted">{t('cameras.timeSyncNoCreds')}</p>
      {/if}
    {/if}
    {#if timeMsg}
      <p class="text-sm th-text-muted">{timeMsg}</p>
    {/if}
    {#if !timeStatus?.gb_camera}
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-sm" disabled={timeBusy} onclick={refreshTimeStatus}>
        {t('cameras.timeSyncRefresh')}
      </button>
      <button type="button" class="btn btn-sm" disabled={timeBusy} onclick={syncTimeNow}>
        {t('cameras.timeSyncNow')}
      </button>
      <button type="button" class="btn btn-sm" disabled={timeBusy} onclick={useNVRAsNTP}>
        {t('cameras.timeSyncNTP')}
      </button>
    </div>
    {:else}
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-sm" disabled={timeBusy} onclick={refreshTimeStatus}>
        {t('cameras.timeSyncRefresh')}
      </button>
    </div>
    {/if}
  </div>
</details>
