<script lang="ts">
  import { onMount } from 'svelte';
  import { isAuthenticated, isLocalBypass, healthCheck, tryGatewaySession } from '$lib/api';
  import { t } from '$lib/i18n';
  import { WifiOff } from 'lucide-svelte';
  import { CHUNK_RELOAD_KEY, loadWithTimeout, shouldReloadForChunkError } from '$lib/route-load-error';
  // Route loader map — lazy loaded on demand
  const routeLoaders = {
    login: () => import('./routes/Login.svelte'),
    setup: () => import('./routes/Setup.svelte'),
    recordings: () => import('./routes/Recordings.svelte'),
    'recording-detail': () => import('./routes/RecordingDetail.svelte'),
    // Unified viewer: the same RecordingDetail hosts both playback modes — a
    // timelapse-merge URL just initializes it in merge mode (with the anchor
    // recording embedded when one exists inside the merge window).
    'timelapse-merge': () => import('./routes/RecordingDetail.svelte'),
    cameras: () => import('./routes/Cameras.svelte'),
    'cameras-detail': () => import('./routes/Cameras.svelte'),
    live: () => import('./routes/LiveView.svelte'),
    surveillance: () => import('./routes/Surveillance.svelte'),
    settings: () => import('./routes/Settings.svelte'),
    dashboard: () => import('./routes/Dashboard.svelte'),
    'transcoding-history': () => import('./routes/TranscodingHistory.svelte'),
  };
  import Header from '$lib/components/Header.svelte';
  import SetupWizard from '$lib/components/SetupWizard.svelte';
  import ErrorBoundary from '$lib/components/ErrorBoundary.svelte';
  import { KEEPALIVE_ROUTES, setActiveKeepAliveRoute } from '$lib/page-lifecycle.svelte';
  import { initRum } from '$lib/rum';

  // Network status
  let isOffline = $state(false);
  let showOfflineBanner = $state(false);
  let showOnlineBanner = $state(false);
  let onlineBannerTimer: ReturnType<typeof setTimeout> | null = null;

  function handleOffline() {
    isOffline = true;
    showOfflineBanner = true;
    showOnlineBanner = false;
    if (onlineBannerTimer) clearTimeout(onlineBannerTimer);
  }

  function handleOnline() {
    isOffline = false;
    showOfflineBanner = false;
    showOnlineBanner = true;
    if (onlineBannerTimer) clearTimeout(onlineBannerTimer);
    onlineBannerTimer = setTimeout(() => { showOnlineBanner = false; }, 3000);
  }

  // SW 503 detection — when the Service Worker returns offline responses
  function handleApiOffline() {
    if (navigator.onLine) {
      // Browser thinks we're online but API is unreachable — show banner briefly
      showOfflineBanner = true;
      if (onlineBannerTimer) clearTimeout(onlineBannerTimer);
      onlineBannerTimer = setTimeout(() => { showOfflineBanner = false; }, 5000);
    } else {
      handleOffline();
    }
  }

  // Unified-gateway plain-text auth rejection (200 + "invalid token"). NEVER
  // clearToken here: behind the fnOS gateway, if this SPA is running at all
  // the desktop session was alive at entry — later plain-text rejections are
  // per-request bounces under burst load (observed live 2026-09-20: sibling
  // requests succeed in the same millisecond; readJson already retried once).
  // Demoting to the login wall on them flipped Login↔Shell every ~15ms
  // (234 requests in 12s measured), feeding the very gateway pressure that
  // produces the bounce. One guarded reload re-enters through desktop SSO; a
  // truly dead session is stopped by the gateway at the entry HTML, before
  // this code ever runs, and the stored token expires on its own TTL anyway.
  function handleGatewayAuth() {
    // Pure 30s window across reloads. Do NOT compare against
    // performance.timeOrigin to "un-poison" a timestamp the previous document
    // wrote at unload — after a guarded reload the stored timestamp always
    // predates the new origin too, so that variant reloads on every event
    // forever (verified live: 4.3s reload cycle, page never settles). A stale
    // poisoned key costs at most one boot with the banner until the window
    // expires; a reload loop costs the page entirely.
    const KEY = 'nvr_gw_auth_reload_at';
    const last = Number(sessionStorage.getItem(KEY) || 0);
    if (Date.now() - last > 30_000) {
      sessionStorage.setItem(KEY, String(Date.now()));
      window.location.reload();
    }
  }

  async function checkSetupRequired() {
    // Local-bypass browsers (the desktop install default: loopback listener +
    // auth.local_bypass) never pass through the login route, so treating them
    // as "already authenticated" here used to strand a fresh install on a
    // raw "setup required" API error instead of the first-run wizard.
    if (isAuthenticated() && !isLocalBypass()) return;
    try {
      const health = await healthCheck();
      if (health.setup_required && (currentRoute === 'login' || isLocalBypass())) {
        window.location.hash = '#/setup';
      }
    } catch {
      // Health check failed — ignore, user stays on login page
    }
  }

  // Backgrounded-window expiry recovery: the 2h session token only renews
  // on live requests, so a window hidden past its TTL (fnOS desktop app
  // minimized overnight) wakes up unauthenticated and the route guard would
  // dump the user at the login wall despite the gateway session being alive.
  // On wake, silently re-run the gateway SSO bootstrap. No-op when already
  // authenticated or after an explicit logout (flag inside tryGatewaySession).
  function handleVisibilityWake() {
    if (document.visibilityState !== 'visible' || isAuthenticated()) return;
    void tryGatewaySession().then((ok) => {
      if (ok && currentRoute === 'login') window.location.hash = '#/surveillance';
    });
  }


  // Parse hash-based routes (hoisted — function declarations are available before this line)
function parseRoute(hash: string) {
    let path = hash.slice(1); // Remove #

    // Strip query parameters from hash for routing
    const qIdx = path.indexOf('?');
    if (qIdx !== -1) {
        path = path.slice(0, qIdx);
    }

    if (!path || path === '/') {
      return isAuthenticated() ? { route: 'surveillance', params: {} } : { route: 'login', params: {} };
    }

    const segments = path.split('/').filter(Boolean);

    if (segments[0] === 'login') {
      return { route: 'login', params: {} };
    }

    if (segments[0] === 'setup') {
      return { route: 'setup', params: {} };
    }

    // All routes below require authentication
    if (!isAuthenticated()) {
      return { route: 'login', params: {} };
    }

    if (segments[0] === 'recordings') {
      if (segments[1]) {
        return { route: 'recording-detail', params: { id: segments[1] } };
      }
      return { route: 'recordings', params: {} };
    }

    if (segments[0] === 'timelapse-merge') {
      if (segments[1]) {
        return { route: 'timelapse-merge', params: { id: segments[1] } };
      }
      // No id → redirect to recordings list.
      return { route: 'recordings', params: {} };
    }

    if (segments[0] === 'cameras') {
      if (segments[1]) {
        return { route: 'cameras-detail', params: { id: segments[1] } };
      }
      return { route: 'cameras', params: {} };
    }

    if (segments[0] === 'live') {
      if (segments[1]) {
        return { route: 'live', params: { id: segments[1] } };
      }
      return { route: 'cameras', params: {} };
    }


    if (segments[0] === 'status') {
      window.location.replace('#/dashboard/health');
      return parseRoute('#/dashboard/health');
    }
    if (segments[0] === 'stats') {
      window.location.replace('#/dashboard');
      return parseRoute('#/dashboard');
    }

    if (segments[0] === 'settings') {
      return { route: 'settings', params: {} };
    }

    if (segments[0] === 'transcoding-history') {
      return { route: 'transcoding-history', params: {} };
    }

    if (segments[0] === 'ai-events') {
      // AI Events is a dashboard sub-page now (dashboard/ai tab).
      window.location.replace('#/dashboard/ai');
      return parseRoute('#/dashboard/ai');
    }

    if (segments[0] === 'dashboard') {
      // 'flow' tab no longer exists — the per-camera flow tree lives in the
      // health tab's expanded camera cards now.
      const tab = segments[1] === 'health' || segments[1] === 'flow'
        ? 'health'
        : segments[1] === 'transcoding'
          ? 'transcoding'
          : segments[1] === 'ai'
            ? 'ai'
            : 'storage';
      return { route: 'dashboard', params: { tab } };
    }
    // Legacy standalone flow route → health tab.
    if (segments[0] === 'flow') {
      return { route: 'dashboard', params: { tab: 'health' } };
    }
    if (segments[0] === 'surveillance') {
      return { route: 'surveillance', params: {} };
    }

    // Default to login for unknown routes
    return { route: 'login', params: {} };
  }

  // Current route — initialize from hash synchronously to prevent
  // Login component from redirecting to recordings before onMount runs
  // Redirect legacy routes
  if (typeof window !== 'undefined') {
    if (window.location.hash === '#/health' || window.location.hash.startsWith('#/health/')) {
      window.location.replace('#/dashboard/health');
    } else if (window.location.hash === '#/stats' || window.location.hash.startsWith('#/stats/')) {
      window.location.replace('#/dashboard');
    } else if (window.location.hash === '#/status' || window.location.hash.startsWith('#/status/')) {
      window.location.replace('#/dashboard/health');
    } else if (window.location.hash === '#/ai-events' || window.location.hash.startsWith('#/ai-events')) {
      window.location.replace('#/dashboard/ai');
    } else if (window.location.hash === '#/timelapse' || window.location.hash.startsWith('#/timelapse/')) {
      window.location.replace('#/recordings');
    }
  }

  const initialRoute = typeof window !== 'undefined' ? parseRoute(window.location.hash) : { route: 'login', params: {} };
  let currentRoute = $state(initialRoute.route);
  let params: Record<string, string> = $state(initialRoute.params);

  // Route keep-alive (#perf D①): the heavy cross-navigation trio stays
  // mounted once visited — hidden with display:none instead of destroyed —
  // so back-and-forth navigation skips the teardown + skeleton + refetch
  // stall. The pages pause their polling and release their streams via the
  // page-lifecycle suspension signal; auth transition to login/setup still
  // unmounts everything (the trio renders inside the authenticated branch).
  let visitedKeepAlive: Record<string, boolean> = $state({});
  $effect(() => {
    if (KEEPALIVE_ROUTES.includes(currentRoute)) visitedKeepAlive[currentRoute] = true;
    setActiveKeepAliveRoute(currentRoute);
  });

  // Lazy route chunk failures (2026-11-30): a tab opened before a deploy holds
  // chunk URLs the new binary no longer serves, so the first visit to a
  // not-yet-loaded route rejects. Without {:catch} Svelte rethrows and leaves
  // the skeleton forever. Reload once (guarded) to pick up the fresh index,
  // and surface a retry panel if that is suppressed.
  let routeLoadError = $state('');
  type RouteName = keyof typeof routeLoaders;
  function loadRoute(name: RouteName) {
    return loadWithTimeout(routeLoaders[name]()).catch((err: unknown) => {
      routeLoadError = err instanceof Error ? err.message : String(err);
      console.warn('Route chunk failed to load:', err);
      try {
        const last = Number(sessionStorage.getItem(CHUNK_RELOAD_KEY) || '0');
        if (shouldReloadForChunkError(last, Date.now())) {
          sessionStorage.setItem(CHUNK_RELOAD_KEY, String(Date.now()));
          location.reload();
        }
      } catch {
        /* sessionStorage unavailable — the retry panel still works */
      }
      throw err;
    });
  }


  function updateRoute() {
    const hash = window.location.hash;
    // Redirect legacy routes
    if (hash === '#/health' || hash.startsWith('#/health/')) {
      window.location.replace('#/dashboard/health');
      return;
    }
    if (hash === '#/stats' || hash.startsWith('#/stats/')) {
      window.location.replace('#/dashboard');
      return;
    }
    if (hash === '#/status' || hash.startsWith('#/status/')) {
      window.location.replace('#/dashboard/health');
      return;
    }
    if (hash === '#/ai-events' || hash.startsWith('#/ai-events')) {
      window.location.replace('#/dashboard/ai');
      return;
    }
    if (hash === '#/timelapse' || hash.startsWith('#/timelapse/')) {
      window.location.replace('#/recordings');
      return;
    }
    const { route, params: routeParams } = parseRoute(hash);
    currentRoute = route;
    params = routeParams;

    // When auth guard redirects to login, sync the hash so that
    // post-login hash change actually triggers hashchange.
    // Without this, if hash was already #/recordings when auth expired,
    // setting hash to #/recordings after login won't fire hashchange.
    if (route === 'login' && hash !== '#/login' && hash !== '' && hash !== '#') {
      window.location.hash = '#/login';
      return;
    }
  }

  // Listen for hash changes + network status
  onMount(() => {
    initRum();
    updateRoute();
    checkSetupRequired();
    window.addEventListener('hashchange', updateRoute);
    document.addEventListener('visibilitychange', handleVisibilityWake);

    // Network detection
    isOffline = !navigator.onLine;
    if (isOffline) showOfflineBanner = true;
    window.addEventListener('offline', handleOffline);
    window.addEventListener('online', handleOnline);
    window.addEventListener('nvr-api-offline', handleApiOffline);
    window.addEventListener('nvr-gateway-auth', handleGatewayAuth);

    return () => {
      window.removeEventListener('hashchange', updateRoute);
      document.removeEventListener('visibilitychange', handleVisibilityWake);
      window.removeEventListener('offline', handleOffline);
      window.removeEventListener('online', handleOnline);
      window.removeEventListener('nvr-api-offline', handleApiOffline);
      window.removeEventListener('nvr-gateway-auth', handleGatewayAuth);
      window.removeEventListener('online', handleOnline);
      if (onlineBannerTimer) clearTimeout(onlineBannerTimer);
    };
  });

  function getRouteProps(route: string) {
    switch (route) {
      case 'recording-detail': return { recordingId: params.id };
      case 'timelapse-merge': return { mergeId: params.id };
      case 'live': return { cameraId: params.id };
      case 'dashboard': return { initialTab: params.tab || 'storage' };
      default: return {};
    }
  }
</script>

<!-- Offline banner -->
{#if showOfflineBanner}
  <div class="offline-banner" role="alert" aria-live="assertive">
    <WifiOff size={16} />
    <span>{t('network.offline')}</span>
  </div>
{/if}

<!-- Online restored banner -->
{#if showOnlineBanner}
  <div class="online-banner" role="status" aria-live="polite">
    <span>{t('network.online')}</span>
  </div>
{/if}

{#if currentRoute === 'login' || currentRoute === 'setup'}
  {#await loadRoute(currentRoute as RouteName)}
    <div class="skeleton skeleton--page"></div>
  {:then module}
    <module.default />
  {:catch}
    <div class="route-load-error" role="alert">
      <p class="route-load-error-title">{t('common.routeLoadFailed')}</p>
      <p class="route-load-error-detail">{routeLoadError}</p>
      <button class="btn btn-primary btn-sm" onclick={() => location.reload()}>{t('common.retry')}</button>
    </div>
  {/await}
{:else}
  <ErrorBoundary name="app-shell">
    <Header showBack={currentRoute === 'recording-detail' || currentRoute === 'timelapse-merge' || currentRoute === 'live'} />

<SetupWizard />
  <!-- Compute route props OUTSIDE the {#await} block so they update reactively
       when params change (even if currentRoute name stays the same, e.g.
       navigating from recording A to recording B). Inside {#await}, expressions
       only re-evaluate when the awaited promise re-resolves. -->
  {@const routeProps = getRouteProps(currentRoute)}
  <!-- recording-detail is intentionally NOT keyed by the id: RecordingDetail
       reacts to recordingId prop changes in place (seamless segment switching
       across recordings, #321). Every other id-based route (timelapse-merge,
       live, cameras-detail) loads its id once in onMount and relies on the
       remount for id changes — keep the id in their key. -->
  {#if !KEEPALIVE_ROUTES.includes(currentRoute)}
    {#key currentRoute + '|' + (currentRoute === 'recording-detail' ? '' : params.id || '')}
    {#await loadRoute(currentRoute as RouteName)}
      <div class="skeleton skeleton--page"></div>
    {:then module}
      <module.default {...routeProps} />
    {:catch}
      <div class="route-load-error" role="alert">
        <p class="route-load-error-title">{t('common.routeLoadFailed')}</p>
        <p class="route-load-error-detail">{routeLoadError}</p>
        <button class="btn btn-primary btn-sm" onclick={() => location.reload()}>{t('common.retry')}</button>
      </div>
    {/await}
    {/key}
  {/if}
  <!-- Keep-alive trio: mounted once visited, hidden (not destroyed) when
       inactive. Each keeps its own {#await} — after the first load the
       module import resolves from cache, so revisits swap instantly. -->
  {#each KEEPALIVE_ROUTES as kr (kr)}
    {#if visitedKeepAlive[kr]}
      <div style={kr === currentRoute ? '' : 'display:none'}>
        {#await loadRoute(kr as RouteName)}
          <div class="skeleton skeleton--page"></div>
        {:then module}
          <module.default {...getRouteProps(kr)} />
        {:catch}
          <div class="route-load-error" role="alert">
            <p class="route-load-error-title">{t('common.routeLoadFailed')}</p>
            <p class="route-load-error-detail">{routeLoadError}</p>
            <button class="btn btn-primary btn-sm" onclick={() => location.reload()}>{t('common.retry')}</button>
          </div>
        {/await}
      </div>
    {/if}
  {/each}
  </ErrorBoundary>
{/if}

<style>
  .offline-banner {
    position: fixed;
    top: 0;
    left: 0;
    right: 0;
    z-index: 1800;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    padding: 0.625rem 1rem;
    background: var(--color-danger);
    color: #ffffff;
    font-size: 0.875rem;
    font-weight: 500;
    animation: slide-down 0.25s var(--ease-out);
    box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3);
  }

  .online-banner {
    position: fixed;
    top: 0;
    left: 0;
    right: 0;
    z-index: 1800;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    padding: 0.625rem 1rem;
    background: var(--color-success);
    color: #ffffff;
    font-size: 0.875rem;
    font-weight: 500;
    animation: slide-down 0.25s var(--ease-out);
    box-shadow: 0 2px 8px rgba(0, 0, 0, 0.2);
  }

  @keyframes slide-down {
    from {
      transform: translateY(-100%);
      opacity: 0;
    }
    to {
      transform: translateY(0);
      opacity: 1;
    }
  }

  .skeleton {
    background: var(--bg-secondary);
    border-radius: var(--radius-md);
    animation: pulse 1.5s ease-in-out infinite;
  }

  .skeleton--page {
    min-height: 60vh;
    margin: 1rem;
  }

  /* Lazy route chunk failure fallback (normally auto-reloads once). */
  .route-load-error {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    min-height: 50vh;
    padding: 2rem 1rem;
    text-align: center;
  }
  .route-load-error-title {
    font-size: 1rem;
    font-weight: 600;
    color: var(--text-primary);
  }
  .route-load-error-detail {
    max-width: 32rem;
    font-size: 0.75rem;
    color: var(--text-tertiary);
    word-break: break-word;
  }

  @keyframes pulse {
    0%, 100% { opacity: 0.4; }
    50% { opacity: 0.8; }
  }

</style>
