<script lang="ts">
  import { t } from '$lib/i18n';
  import {
    discoverONVIFDevices,
    probeONVIFDevice,
    xiaomiAuth,
    xiaomiDevices,
    xiaomiCaptcha,
    xiaomiVerify,
    xiaomiQRStart,
    xiaomiQRPoll,
    xiaomiQRImageUrl,
    createCamera,
    xiaomiSync,
    checkVendor
  } from '$lib/api';
  import type { DiscoveredDevice, XiaomiDevice, XiaomiAuthResponse, Camera } from '$lib/api';
  import { onDestroy } from 'svelte';
  import { RefreshCw, WifiOff, Clock, AlertTriangle, Search } from 'lucide-svelte';
  import { showToast } from '$lib/toast.svelte';
  import { friendlyError } from '$lib/errors';
  import { normalizeOnvifEndpoint } from '$lib/onvif-endpoint';

  interface Props {
    protocol: string;
    cameras: Camera[];
    // Refreshes the parent's camera list. Awaited after an add, so the
    // device's button stays disabled until the list shows the new camera.
    oncameraadded?: () => void | Promise<void>;
    // QR login status-read interval (ms). A seam for tests; the default
    // matches the server-side session lifetime.
    qrPollIntervalMs?: number;
  }

  let { protocol, cameras, oncameraadded, qrPollIntervalMs = 2000 }: Props = $props();

  // ONVIF state
  let scanning = $state(false);
  let scanDone = $state(false);
  let scanError = $state<{category: string; message: string} | null>(null);
  let discoveredDevices = $state<DiscoveredDevice[]>([]);
  let addingDeviceId = $state<string | null>(null);
  let onvifUsername = $state('');
  let onvifPassword = $state('');

  // Manual probe state
  let manualHost = $state('');
  let manualPort = $state(80);
  let probing = $state(false);
  let probedDevice = $state<DiscoveredDevice | null>(null);
  let probeError = $state('');

  // Xiaomi state
  let xiaomiExpanded = $state(false);
  let xiaomiUsername = $state('');
  let xiaomiPassword = $state('');
  let xiaomiLoading = $state(false);
  let xiaomiError = $state('');
  let xiaomiDeviceList = $state<XiaomiDevice[]>([]);
  let xiaomiLoggedIn = $state(false);
  let xiaomiAddingDid = $state<string | null>(null);
  let xiaomiCaptchaImage = $state('');
  let xiaomiCaptchaSessionId = $state('');
  let xiaomiCaptchaCode = $state('');
  let xiaomiVerifySessionId = $state('');
  let xiaomiVerifyTicket = $state('');
  let xiaomiVerifyTarget = $state('');
  let xiaomiVerifyType = $state<'phone' | 'email' | ''>('');
  // QR-code login: scan with the Mi Home app — no password typed here.
  let xiaomiLoginMode = $state<'password' | 'qr'>('password');
  let xiaomiQRSessionId = $state('');
  let xiaomiQRState = $state<'idle' | 'waiting' | 'scanned' | 'expired'>('idle');
  let xiaomiQRDeadline = 0;

  onDestroy(() => {
    // Drop the session id so a still-running poll loop stops on its next check.
    xiaomiQRSessionId = '';
  });

  async function handleXiaomiQRStart() {
    xiaomiError = '';
    xiaomiLoading = true;
    try {
      const res = await xiaomiQRStart();
      xiaomiQRSessionId = res.session_id;
      xiaomiQRState = 'waiting';
      xiaomiQRDeadline = Date.now() + res.expires_in * 1000;
      void pollXiaomiQR(res.session_id);
    } catch (e: any) {
      xiaomiError = friendlyError(e, 'xiaomi.authFailed');
    } finally {
      xiaomiLoading = false;
    }
  }

  // The server keeps the hold on Xiaomi for the whole session; this only
  // reads its outcome, so a short interval of short requests is enough.
  async function pollXiaomiQR(sessionId: string) {
    while (sessionId === xiaomiQRSessionId && (xiaomiQRState === 'waiting' || xiaomiQRState === 'scanned')) {
      await new Promise((r) => setTimeout(r, qrPollIntervalMs));
      if (sessionId !== xiaomiQRSessionId) return; // refreshed or dismissed meanwhile
      if (Date.now() > xiaomiQRDeadline) {
        xiaomiQRState = 'expired';
        return;
      }
      try {
        const res = await xiaomiQRPoll(sessionId);
        if (sessionId !== xiaomiQRSessionId) return;
        if (res.status === 'success') {
          xiaomiQRState = 'idle';
          xiaomiLoggedIn = true;
          const devRes = await xiaomiDevices();
          xiaomiDeviceList = devRes.devices;
          return;
        }
        if (res.status === 'expired') {
          xiaomiQRState = 'expired';
          return;
        }
        if (res.status === 'scanned') xiaomiQRState = 'scanned';
      } catch {
        // Transient error — the next round asks again.
      }
    }
  }

  function handleXiaomiQRReset() {
    xiaomiQRSessionId = '';
    xiaomiQRState = 'idle';
  }
  let syncing = $state(false);

  // TUTK vendor check dialog
  let tutkWarningDevice = $state<XiaomiDevice | null>(null);

  // Expose scan state for parent
  export function isScanning(): boolean {
    return scanning;
  }

  export async function startDiscovery() {
    if (protocol === 'onvif') {
      await scanONVIF();
    } else if (protocol === 'xiaomi') {
      xiaomiExpanded = true;
      // Probe auth status
      try {
        const res = await xiaomiDevices();
        if (res.devices && res.devices.length > 0) {
          xiaomiLoggedIn = true;
          xiaomiDeviceList = res.devices;
        }
      } catch (e) { console.warn('Xiaomi not authenticated:', e); }
    }
  }

  export function dismiss() {
    scanning = false;
    scanDone = false;
    scanError = null;
    discoveredDevices = [];
    xiaomiExpanded = false;
  }

  // The hosts one of the user's rtsp/http cameras already streams from, with
  // that camera's name. A discovered device there is, most of the time, a
  // device already added by hand under another protocol — the list only
  // hides devices enrolled as ONVIF, so this is what tells the two apart.
  const streamCameraHosts = $derived.by(() => {
    const hosts = new Map<string, string>();
    for (const c of cameras) {
      if (c.protocol !== 'rtsp' && c.protocol !== 'http') continue;
      try {
        const host = new URL(c.url).hostname;
        if (host && !hosts.has(host)) hosts.set(host, c.name);
      } catch { /* not an absolute URL */ }
    }
    return hosts;
  });

  // The name of the rtsp/http camera streaming from the device at endpoint.
  function streamCameraAt(endpoint: string): string {
    try {
      return streamCameraHosts.get(new URL(endpoint).hostname) ?? '';
    } catch {
      return '';
    }
  }

  async function scanONVIF() {
    scanning = true;
    scanError = null;
    discoveredDevices = [];
    scanDone = false;
    try {
      const result = await discoverONVIFDevices(5);
      // Compared in canonical form: the backend stores an endpoint without its
      // default port, while devices advertise theirs either way.
      const existingEndpoints = new Set(
        cameras.filter(c => c.protocol === 'onvif' && c.url).map(c => normalizeOnvifEndpoint(c.url))
      );
      discoveredDevices = result.devices.filter(d => {
        const ep = d.endpoint || (d.xaddrs.length > 0 ? d.xaddrs[0] : '');
        return !existingEndpoints.has(normalizeOnvifEndpoint(ep));
      });
      if (result.error) {
        scanError = { category: result.error.category, message: result.error.message };
      }
    } catch (e) {
      scanError = { category: 'NETWORK', message: e instanceof Error ? e.message : String(e) };
    } finally {
      scanning = false;
      scanDone = true;
    }
  }

  async function probeManualDevice() {
    if (!manualHost.trim()) return;
    probing = true;
    probeError = '';
    probedDevice = null;
    try {
      const { device, reason } = await probeONVIFDevice(manualHost.trim(), manualPort);
      if (device) {
        probedDevice = device;
      } else {
        probeError = reason === 'no_onvif_response' ? t('onvif.probeNoResponse') : t('onvif.probeFailed');
      }
    } catch (e) {
      probeError = e instanceof Error ? e.message : String(e);
    } finally {
      probing = false;
    }
  }

  async function addDiscoveredDevice(device: DiscoveredDevice) {
    addingDeviceId = device.uuid;
    try {
      await createCamera({
        name: device.name || t('onvif.deviceName'),
        protocol: 'onvif',
        url: device.endpoint || (device.xaddrs.length > 0 ? device.xaddrs[0] : ''),
        enabled: true,
        username: onvifUsername || undefined,
        password: onvifPassword || undefined,
        // Carry the discovery-enriched metadata through to the persisted camera.
        // Previously these were displayed in the list then discarded on add.
        brand: device.manufacturer || undefined,
        model: device.model || undefined,
        serial_number: device.serial || undefined,
        // Send the ONVIF serial as stable_id so IP self-healing (re-acquire by
        // serial after IP change) is active immediately — no waiting for the
        // async ensureStableID goroutine that runs after the recorder connects.
        stable_id: device.serial || undefined,
      });
      showToast(t('cameras.cameraAdded'), 'success');
      discoveredDevices = discoveredDevices.filter(d => d.uuid !== device.uuid);
      await refreshCameras();
    } catch (e) { console.warn('Failed to add ONVIF device:', e); showToast(friendlyError(e, 'cameras.failedAdd'), 'error'); } finally {
      addingDeviceId = null;
    }
  }

  // The parent refreshes its list; an add button stays disabled until that
  // lands, so a device cannot be submitted twice while the list still shows
  // it as not added. A failed refresh is not a failed add.
  async function refreshCameras() {
    try {
      await oncameraadded?.();
    } catch (e) { console.warn('Camera list refresh failed after add:', e); }
  }

  // Add ALL discovered devices in sequence, reusing the panel's credentials.
  // Avoids the click-per-device tedium when setting up several cameras at once.
  // Each device gets its own error handling so one failure doesn't abort the rest.
  let addingAll = $state(false);
  async function addAllDiscovered() {
    if (addingAll || addingDeviceId !== null || discoveredDevices.length === 0) return;
    addingAll = true;
    let added = 0;
    let failed = 0;
    for (const device of [...discoveredDevices]) {
      addingDeviceId = device.uuid;
      try {
        await createCamera({
          name: device.name || t('onvif.deviceName'),
          protocol: 'onvif',
          url: device.endpoint || (device.xaddrs.length > 0 ? device.xaddrs[0] : ''),
          enabled: true,
          username: onvifUsername || undefined,
          password: onvifPassword || undefined,
          brand: device.manufacturer || undefined,
          model: device.model || undefined,
          serial_number: device.serial || undefined,
          stable_id: device.serial || undefined,
        });
        discoveredDevices = discoveredDevices.filter(d => d.uuid !== device.uuid);
        added++;
      } catch (e) {
        console.warn('Failed to add ONVIF device:', device.uuid, e);
        failed++;
      } finally {
        addingDeviceId = null;
      }
    }
    if (added > 0) await refreshCameras();
    if (added > 0 && failed === 0) {
      showToast(t('onvif.addAllSuccess', { count: added }), 'success');
    } else if (added > 0 && failed > 0) {
      showToast(t('onvif.addAllPartial', { added, failed }), 'warning');
    } else if (failed > 0) {
      showToast(t('onvif.addAllFailed'), 'error');
    }
    addingAll = false;
  }

  // Xiaomi handlers
  async function handleXiaomiLogin() {
    handleXiaomiQRReset();
    xiaomiLoading = true;
    xiaomiError = '';
    xiaomiCaptchaImage = '';
    xiaomiCaptchaSessionId = '';
    xiaomiVerifySessionId = '';
    xiaomiVerifyTarget = '';
    xiaomiVerifyType = '';
    try {
      const result = await xiaomiAuth(xiaomiUsername, xiaomiPassword);
      await handleAuthResult(result);
    } catch (e: any) {
      xiaomiError = friendlyError(e, 'xiaomi.authFailed');
    } finally {
      xiaomiLoading = false;
    }
  }

  async function handleAuthResult(result: XiaomiAuthResponse) {
    if (result.status === 'verification_required') {
      if (result.captcha && result.session_id) {
        xiaomiCaptchaImage = result.captcha.startsWith('data:') ? result.captcha : `data:image/jpeg;base64,${result.captcha}`;
        xiaomiCaptchaSessionId = result.session_id;
        xiaomiCaptchaCode = '';
      } else if (result.verify_phone && result.session_id) {
        xiaomiVerifySessionId = result.session_id;
        xiaomiVerifyTarget = result.verify_phone;
        xiaomiVerifyType = 'phone';
        xiaomiVerifyTicket = '';
      } else if (result.verify_email && result.session_id) {
        xiaomiVerifySessionId = result.session_id;
        xiaomiVerifyTarget = result.verify_email;
        xiaomiVerifyType = 'email';
        xiaomiVerifyTicket = '';
      } else {
        xiaomiError = t('xiaomi.verificationRequired');
      }
      return;
    }
    xiaomiCaptchaImage = '';
    xiaomiCaptchaSessionId = '';
    xiaomiVerifySessionId = '';
    xiaomiVerifyTarget = '';
    xiaomiVerifyType = '';
    xiaomiLoggedIn = true;
    const devRes = await xiaomiDevices();
    xiaomiDeviceList = devRes.devices;
  }

  async function handleXiaomiCaptcha() {
    if (!xiaomiCaptchaSessionId || !xiaomiCaptchaCode.trim()) return;
    xiaomiLoading = true;
    xiaomiError = '';
    try {
      const result = await xiaomiCaptcha(xiaomiCaptchaSessionId, xiaomiCaptchaCode.trim());
      await handleAuthResult(result);
    } catch (e: any) {
      xiaomiError = friendlyError(e, 'xiaomi.authFailed');
      xiaomiCaptchaCode = '';
    } finally {
      xiaomiLoading = false;
    }
  }

  async function handleXiaomiVerify() {
    if (!xiaomiVerifySessionId || !xiaomiVerifyTicket.trim()) return;
    xiaomiLoading = true;
    xiaomiError = '';
    try {
      const result = await xiaomiVerify(xiaomiVerifySessionId, xiaomiVerifyTicket.trim());
      await handleAuthResult(result);
    } catch (e: any) {
      xiaomiError = friendlyError(e, 'xiaomi.authFailed');
      xiaomiVerifyTicket = '';
    } finally {
      xiaomiLoading = false;
    }
  }

  function isXiaomiDeviceAdded(did: string): boolean {
    return cameras.some(c => c.protocol === 'xiaomi' && c.url === `xiaomi://${did}`);
  }

  async function addXiaomiDevice(device: XiaomiDevice, skipVendorCheck = false) {
    xiaomiAddingDid = device.did;
    try {
      // Check vendor compatibility before adding
      if (!skipVendorCheck) {
        try {
          const result = await checkVendor(device.did);
          if (!result.compatible) {
            tutkWarningDevice = device;
            xiaomiAddingDid = null;
            return;
          }
        } catch (e) {
          // Network error — don't block camera creation
          console.warn('Vendor check failed, proceeding anyway:', e);
        }
      }

      await createCamera({
        name: device.name,
        protocol: 'xiaomi',
        // encoding intentionally omitted: Xiaomi recorders detect the codec
        // from the live stream (H.264 vs H.265) and ignore any stored value,
        // so sending 'h264' here was misleading. The backend resolves and
        // surfaces the real codec via the /protocols probe (#166).
        url: `xiaomi://${device.did}`,
        enabled: true,
      });
      showToast(t('cameras.cameraAdded'), 'success');
      await refreshCameras();
    } catch (e) { console.warn('Failed to add Xiaomi device:', e); showToast(friendlyError(e, 'cameras.failedAdd'), 'error'); } finally {
      xiaomiAddingDid = null;
    }
  }

  function handleTutkContinueAnyway() {
    if (tutkWarningDevice) {
      const device = tutkWarningDevice;
      tutkWarningDevice = null;
      addXiaomiDevice(device, true);
    }
  }

  function handleTutkCancel() {
    tutkWarningDevice = null;
  }

  async function refreshXiaomiDevices() {
    try {
      const res = await xiaomiDevices();
      xiaomiDeviceList = res.devices || [];
      xiaomiLoggedIn = true;
    } catch (e) { console.warn('Failed to refresh Xiaomi devices:', e); xiaomiLoggedIn = false; xiaomiDeviceList = []; }
  }

  async function handleSyncCloud() {
    syncing = true;
    try {
      const result = await xiaomiSync();
      showToast(t('cameras.syncedCameras').replace('{count}', String(result.synced)), 'success');
      await refreshXiaomiDevices();
    } catch (e: any) {
      showToast(friendlyError(e, 'cameras.syncFailed'), 'error');
    } finally {
      syncing = false;
    }
  }

  // Error display config derived from error category
  let scanErrorDisplay = $derived.by(() => {
    if (!scanError) return null;
    const cat = scanError.category;
    switch (cat) {
      case 'TIMEOUT':
        return { color: 'text-amber-400', bg: 'bg-amber-500/10', border: 'border-amber-500/30', icon: Clock };
      case 'NO_DEVICES':
        return { color: 'text-blue-400', bg: 'bg-blue-500/10', border: 'border-blue-500/30', icon: Search };
      case 'NETWORK':
        return { color: 'text-red-400', bg: 'bg-red-500/10', border: 'border-red-500/30', icon: WifiOff };
      default:
        return { color: 'text-red-400', bg: 'bg-red-500/10', border: 'border-red-500/30', icon: AlertTriangle };
    }
  });

  // Determine visibility
  let visible = $derived(protocol === 'onvif' ? (scanning || scanDone) : xiaomiExpanded);

  // Auto-start discovery when mounted or protocol changes
  $effect(() => {
    if (protocol) {
      startDiscovery();
    }
  });
</script>

{#if visible}
  {#if protocol === 'onvif'}
    <!-- ONVIF Discovery Panel -->
    <div class="card p-6 border th-border">
      <div class="flex items-center justify-between mb-4">
        <h3 class="text-lg font-semibold th-text-primary">
          {t('onvif.discover')}
        </h3>
        <button
          type="button"
          class="th-text-muted hover:th-text-primary text-lg leading-none transition-colors"
          onclick={dismiss}
          title={t('common.dismiss')}
        >&times;</button>
      </div>

      <!-- ONVIF Credentials -->
      <div class="grid grid-cols-1 sm:grid-cols-3 gap-3 mb-4 items-end">
        <div>
          <label class="input-label text-xs" for="onvif-username">{t('onvif.username')}</label>
          <input type="text" class="input py-1 text-sm" bind:value={onvifUsername} placeholder="admin" />
        </div>
        <div>
          <label class="input-label text-xs" for="onvif-password">{t('onvif.password')}</label>
          <input type="password" class="input py-1 text-sm" bind:value={onvifPassword} placeholder="******" />
        </div>
        <div class="flex items-center">
          <span class="text-xs th-text-muted">{t('onvif.credentialsHint')}</span>
        </div>
      </div>
      {#if scanning}
        <div class="flex items-center gap-3 th-text-secondary py-4">
          <span class="spinner"></span>
          <span>{t('onvif.discovering')}</span>
        </div>
      {:else if scanError && scanErrorDisplay}
        {@const ErrorIcon = scanErrorDisplay.icon}
        <div class="rounded-md border p-4 {scanErrorDisplay.bg} {scanErrorDisplay.border}">
          <div class="flex items-start gap-3">
            <div class="{scanErrorDisplay.color} mt-0.5">
              <ErrorIcon size={18} />
            </div>
            <div class="flex-1 min-w-0">
              <p class="text-sm font-medium {scanErrorDisplay.color}">{t(`discovery.errors.${scanError.category.toLowerCase()}.title`)}</p>
              <p class="text-xs mt-1 th-text-muted">{t(`discovery.errors.${scanError.category.toLowerCase()}.suggestion`)}</p>
            </div>
          </div>
        </div>
      {:else if discoveredDevices.length === 0}
        <p class="th-text-secondary text-sm py-2">{t('onvif.noDevices')}</p>
      {:else}
        <div class="space-y-3">
          {#if discoveredDevices.length > 1}
            <div class="flex justify-end">
              <button
                onclick={addAllDiscovered}
                class="btn btn-ghost btn-sm text-xs"
                disabled={addingAll || addingDeviceId !== null}
              >
                {#if addingAll}
                  <span class="spinner w-3 h-3 mr-1"></span>
                {/if}
                {t('onvif.addAll', { count: discoveredDevices.length })}
              </button>
            </div>
          {/if}
          {#each discoveredDevices as device (device.uuid)}
            {@const addedAs = streamCameraAt(device.endpoint || (device.xaddrs.length > 0 ? device.xaddrs[0] : ''))}
            <div class="flex items-center justify-between p-4 rounded-md th-bg-hover border th-border">
              <div class="min-w-0 flex-1 mr-4">
                <div class="font-medium th-text-primary truncate">
                  {device.name || device.manufacturer || t('onvif.deviceName')}
                  {#if device.model}
                    <span class="text-sm font-normal th-text-secondary ml-1">{device.model}</span>
                  {/if}
                </div>
                <div class="text-sm th-text-secondary truncate">{device.endpoint}</div>
                <div class="flex items-center gap-2 mt-0.5 flex-wrap">
                  {#if device.manufacturer}
                    <span class="text-xs th-text-muted">{device.manufacturer}</span>
                  {/if}
                  {#if device.hardware}
                    <span class="text-xs th-text-muted">{device.hardware}</span>
                  {/if}
                  {#if device.firmware}
                    <span class="text-xs px-1.5 py-0.5 rounded th-bg-tertiary">{device.firmware}</span>
                  {/if}
                  {#if device.serial}
                    <span class="text-xs th-text-muted font-mono" title={t('onvif.serialNumber')}>{device.serial}</span>
                  {/if}
                  {#if addedAs}
                    <span class="text-xs px-1.5 py-0.5 rounded th-bg-tertiary">{t('onvif.alreadyAddedAsStream', { name: addedAs })}</span>
                  {/if}
                </div>
              </div>
              <button
                onclick={() => addDiscoveredDevice(device)}
                class="btn btn-primary btn-sm shrink-0"
                disabled={addingAll || addingDeviceId === device.uuid}
              >
                {#if addingDeviceId === device.uuid}
                  <span class="spinner mr-1"></span>
                {/if}
                {t('onvif.addCamera')}
              </button>
            </div>
          {/each}
        </div>
      {/if}

      <!-- Manual Probe Section -->
      {#if !scanning && (scanDone || probedDevice)}
        <div class="mt-4 pt-4 border-t th-border">
          <div class="flex items-center gap-2 mb-3">
            <Search size={16} class="th-text-secondary" />
            <h4 class="text-sm font-semibold th-text-primary">{t('onvif.manualProbe')}</h4>
          </div>
          <p class="text-xs th-text-muted mb-3">{t('onvif.manualProbeHint')}</p>
          <div class="flex gap-2 items-end">
            <div class="flex-1">
              <label class="input-label text-xs" for="onvif-host">{t('onvif.host')}</label>
              <input
                type="text"
                class="input py-1 text-sm"
                bind:value={manualHost}
                placeholder="192.168.1.100"
              />
            </div>
            <div class="w-24">
              <label class="input-label text-xs" for="onvif-port">{t('onvif.port')}</label>
              <input
                type="number"
                class="input py-1 text-sm"
                bind:value={manualPort}
                placeholder="80"
                min="1"
                max="65535"
              />
            </div>
            <button
              type="button"
              class="btn btn-primary btn-sm shrink-0"
              onclick={probeManualDevice}
              disabled={probing || !manualHost.trim()}
            >
              {#if probing}
                <span class="spinner mr-1"></span>
              {/if}
              {probing ? t('onvif.probing') : t('onvif.manualProbe')}
            </button>
          </div>

          {#if probeError}
            <p class="text-sm mt-2 th-color-danger">{t('onvif.probeFailed')}: {probeError}</p>
          {/if}

          {#if probedDevice}
            {@const addedAs = streamCameraAt(probedDevice.endpoint || (probedDevice.xaddrs.length > 0 ? probedDevice.xaddrs[0] : ''))}
            <div class="mt-3 flex items-center justify-between p-4 rounded-md th-bg-hover border th-border">
              <div class="min-w-0 flex-1 mr-4">
                <div class="font-medium th-text-primary truncate">
                  {probedDevice.name || probedDevice.manufacturer || t('onvif.deviceName')}
                  {#if probedDevice.model}
                    <span class="text-sm font-normal th-text-secondary ml-1">{probedDevice.model}</span>
                  {/if}
                </div>
                <div class="text-sm th-text-secondary truncate">{probedDevice.endpoint}</div>
                <div class="flex items-center gap-2 mt-0.5 flex-wrap">
                  {#if probedDevice.manufacturer}
                    <span class="text-xs th-text-muted">{probedDevice.manufacturer}</span>
                  {/if}
                  {#if probedDevice.hardware}
                    <span class="text-xs th-text-muted">{probedDevice.hardware}</span>
                  {/if}
                  {#if probedDevice.firmware}
                    <span class="text-xs px-1.5 py-0.5 rounded th-bg-tertiary">{probedDevice.firmware}</span>
                  {/if}
                  {#if addedAs}
                    <span class="text-xs px-1.5 py-0.5 rounded th-bg-tertiary">{t('onvif.alreadyAddedAsStream', { name: addedAs })}</span>
                  {/if}
                </div>
              </div>
              <button
                onclick={() => {
                  addDiscoveredDevice(probedDevice);
                  probedDevice = null;
                }}
                class="btn btn-primary btn-sm shrink-0"
                disabled={addingAll || addingDeviceId === probedDevice.uuid}
              >
                {#if addingDeviceId === probedDevice.uuid}
                  <span class="spinner mr-1"></span>
                {/if}
                {t('onvif.addCamera')}
              </button>
            </div>
          {/if}
        </div>
      {/if}

      {#if !scanning && scanDone}
        <div class="mt-4 flex justify-end">
          <button onclick={scanONVIF} class="btn btn-ghost btn-sm">
            {t('onvif.discover')}
          </button>
        </div>
      {/if}
    </div>
  {:else if protocol === 'xiaomi'}
    <!-- Xiaomi Discovery Panel -->
    <div class="card p-6 border th-border">
      <div class="flex items-center justify-between mb-4">
        <h3 class="text-lg font-semibold th-text-primary">{t('xiaomi.title')}</h3>
        <button
          type="button"
          class="th-text-muted hover:th-text-primary text-lg leading-none transition-colors"
          onclick={dismiss}
          title={t('common.dismiss')}
        >&times;</button>
      </div>

      {#if !xiaomiLoggedIn}
        <!-- Login mode: password or Mi Home QR scan -->
        <div class="flex gap-2 mb-3">
          <button
            type="button"
            class="btn btn-sm {xiaomiLoginMode === 'password' ? 'btn-primary' : 'btn-ghost'}"
            onclick={() => { xiaomiLoginMode = 'password'; handleXiaomiQRReset(); }}
          >{t('xiaomi.loginPassword')}</button>
          <button
            type="button"
            class="btn btn-sm {xiaomiLoginMode === 'qr' ? 'btn-primary' : 'btn-ghost'}"
            onclick={() => { xiaomiLoginMode = 'qr'; }}
          >{t('xiaomi.loginQR')}</button>
        </div>

        {#if xiaomiLoginMode === 'qr'}
          <!-- QR scan login -->
          <div class="space-y-3">
            {#if xiaomiQRState === 'idle'}
              <p class="text-sm th-text-secondary">{t('xiaomi.qrHint')}</p>
              {#if xiaomiError}
                <p class="th-color-danger text-sm">{xiaomiError}</p>
              {/if}
              <button type="button" class="btn btn-primary btn-sm" disabled={xiaomiLoading} onclick={handleXiaomiQRStart}>
                {#if xiaomiLoading}
                  <span class="spinner mr-1"></span>
                {/if}
                {t('xiaomi.qrShow')}
              </button>
            {:else if xiaomiQRState === 'waiting' || xiaomiQRState === 'scanned'}
              <div class="flex flex-col items-center gap-3 py-2" data-qr-state={xiaomiQRState}>
                <!-- Same-origin proxy: the Xiaomi QR URL is blocked by CSP img-src 'self'. -->
                <img src={xiaomiQRImageUrl(xiaomiQRSessionId)} alt={t('xiaomi.qrHint')} class="w-44 h-44 rounded-md border th-border bg-white" />
                <p class="text-sm th-text-secondary flex items-center gap-2">
                  {#if xiaomiQRState === 'waiting'}<span class="spinner"></span>{/if}
                  {xiaomiQRState === 'scanned' ? t('xiaomi.qrScanned') : t('xiaomi.qrWaiting')}
                </p>
                <button type="button" class="btn btn-ghost btn-sm" onclick={handleXiaomiQRReset}>{t('xiaomi.qrCancel')}</button>
              </div>
            {:else}
              <!-- expired -->
              <p class="text-sm th-text-secondary">{t('xiaomi.qrExpired')}</p>
              <button type="button" class="btn btn-primary btn-sm" onclick={handleXiaomiQRStart}>{t('xiaomi.qrRefresh')}</button>
            {/if}
          </div>
        {:else}
          <!-- Login form -->
          <form onsubmit={(e) => { e.preventDefault(); handleXiaomiLogin(); }} class="space-y-3">
            <p class="text-sm th-text-secondary">{t('xiaomi.signInHint')}</p>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label class="input-label text-xs" for="xiaomi-account">{t('xiaomi.account')}</label>
                <input type="text" class="input py-1 text-sm" bind:value={xiaomiUsername} placeholder={t('xiaomi.accountPlaceholder')} required />
              </div>
              <div>
                <label class="input-label text-xs" for="xiaomi-password">{t('xiaomi.password')}</label>
                <input type="password" class="input py-1 text-sm" bind:value={xiaomiPassword} placeholder="******" required />
              </div>
            </div>
            {#if xiaomiError}
              <p class="th-color-danger text-sm">{xiaomiError}</p>
            {/if}
            <button type="submit" class="btn btn-primary btn-sm" disabled={xiaomiLoading}>
              {#if xiaomiLoading}
                <span class="spinner mr-1"></span>
              {/if}
              {xiaomiLoading ? t('xiaomi.signingIn') : t('xiaomi.signIn')}
            </button>
          </form>
        {/if}

        <!-- Captcha form -->
        {#if xiaomiCaptchaImage}
          <div class="mt-4 p-4 rounded-md border th-border bg-[rgba(0,0,0,0.05)]">
            <p class="text-sm font-medium th-text-primary mb-3">{t('xiaomi.captchaTitle')}</p>
            <div class="flex items-start gap-4">
              <img src={xiaomiCaptchaImage} alt="Captcha" class="border th-border rounded h-12" />
              <div class="flex-1 space-y-2">
                <input
                  type="text"
                  class="input py-1 text-sm"
                  bind:value={xiaomiCaptchaCode}
                  placeholder={t('xiaomi.captchaPlaceholder')}
                  disabled={xiaomiLoading}
                />
                <button
                  type="button"
                  onclick={handleXiaomiCaptcha}
                  class="btn btn-primary btn-sm"
                  disabled={xiaomiLoading || !xiaomiCaptchaCode.trim()}
                >
                  {#if xiaomiLoading}
                    <span class="spinner mr-1"></span>
                  {/if}
                  {t('xiaomi.submitCaptcha')}
                </button>
              </div>
            </div>
          </div>
        {/if}

        <!-- Verify form -->
        {#if xiaomiVerifyType}
          <div class="mt-4 p-4 rounded-md border th-border bg-[rgba(0,0,0,0.05)]">
            <p class="text-sm font-medium th-text-primary mb-1">{t('xiaomi.verifyTitle')}</p>
            <p class="text-xs th-text-secondary mb-3">
              {#if xiaomiVerifyType === 'phone'}
                {t('xiaomi.verifyPhoneHint').replace('{phone}', xiaomiVerifyTarget)}
              {:else}
                {t('xiaomi.verifyEmailHint').replace('{email}', xiaomiVerifyTarget)}
              {/if}
            </p>
            <div class="flex gap-3">
              <input
                type="text"
                class="input py-1 text-sm flex-1"
                bind:value={xiaomiVerifyTicket}
                placeholder={t('xiaomi.verifyCodePlaceholder')}
                disabled={xiaomiLoading}
              />
              <button
                type="button"
                onclick={handleXiaomiVerify}
                class="btn btn-primary btn-sm"
                disabled={xiaomiLoading || !xiaomiVerifyTicket.trim()}
              >
                {#if xiaomiLoading}
                  <span class="spinner mr-1"></span>
                {/if}
                {t('xiaomi.submitVerify')}
              </button>
            </div>
          </div>
        {/if}
      {:else}
        <!-- Device list -->
        <div class="flex items-center justify-between mb-3">
          <span class="text-sm th-text-secondary">{t('xiaomi.devicesFound').replace('{count}', String(xiaomiDeviceList.length))}</span>
          <button class="btn btn-ghost btn-sm" onclick={refreshXiaomiDevices}>{t('xiaomi.refresh')}</button>
        </div>
        <button onclick={handleSyncCloud} class="btn btn-ghost btn-sm mb-3" disabled={syncing}>
          <RefreshCw size={14} class={syncing ? 'animate-spin' : ''} />
          {t('cameras.syncCloud')}
        </button>
        {#if xiaomiDeviceList.length === 0}
          <p class="th-text-secondary text-sm py-2">{t('xiaomi.noDevices')}</p>
        {:else}
          <div class="space-y-3">
            {#each xiaomiDeviceList as device (device.did)}
              <div class="flex items-center justify-between p-4 rounded-md th-bg-hover border th-border">
                <div class="min-w-0 flex-1 mr-4">
                  <div class="font-medium th-text-primary truncate">{device.name}</div>
                  <div class="text-sm th-text-secondary truncate">{device.model} · {device.localip}</div>
                  <div class="text-xs mt-0.5 {device.isOnline ? 'th-color-success' : 'th-text-muted'}">
                    {device.isOnline ? t('xiaomi.online') : t('xiaomi.offline')}
                  </div>
                </div>
                {#if isXiaomiDeviceAdded(device.did)}
                  <button
                    type="button"
                    class="btn btn-sm shrink-0 opacity-50 cursor-not-allowed"
                    disabled
                  >
                    {t('xiaomi.added')}
                  </button>
                {:else}
                  <button
                    onclick={() => addXiaomiDevice(device)}
                    class="btn btn-primary btn-sm shrink-0"
                    disabled={addingAll || xiaomiAddingDid === device.did}
                  >
                    {#if xiaomiAddingDid === device.did}
                      <span class="spinner mr-1"></span>
                    {/if}
                    {t('onvif.addCamera')}
                  </button>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
        <div class="mt-4 flex justify-end">
          <button class="btn btn-ghost btn-sm" onclick={() => { xiaomiLoggedIn = false; xiaomiDeviceList = []; xiaomiError = ''; }}>{t('xiaomi.signOut')}</button>
        </div>
      {/if}
    </div>
  {/if}

  <!-- TUTK Vendor Warning Dialog -->
  {#if tutkWarningDevice}
    <div
      class="fixed inset-0 z-50 flex items-center justify-center"
      role="presentation"
      onmousedown={(e) => { if (e.target === e.currentTarget) handleTutkCancel(); }}
    >
      <div class="fixed inset-0 bg-black/60 backdrop-blur-sm" aria-hidden="true"></div>
      <div
        role="dialog"
        tabindex="-1"
        aria-modal="true"
        class="relative card p-6 border th-border max-w-md w-full mx-4"
        onmousedown={(e) => e.stopPropagation()}
      >
        <div class="flex items-start gap-4">
          <div class="flex-shrink-0 mt-0.5">
            <AlertTriangle size={20} class="th-color-danger" />
          </div>
          <div class="flex-1 min-w-0">
            <h3 class="text-lg font-semibold th-text-primary mb-2">
              {t('cameras.tutkInterceptTitle')}
            </h3>
            <p class="text-sm th-text-secondary">
              {t('cameras.tutkInterceptMessage', { name: tutkWarningDevice.name })}
            </p>
          </div>
        </div>
        <div class="flex items-center justify-end gap-3 mt-6">
          <button
            class="btn btn-ghost"
            onclick={handleTutkCancel}
          >
            {t('common.cancel')}
          </button>
          <button
            class="btn btn-primary"
            onclick={handleTutkContinueAnyway}
          >
            {t('cameras.continueAnyway')}
          </button>
        </div>
      </div>
    </div>
  {/if}
{/if}
