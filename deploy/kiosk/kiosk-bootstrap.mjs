// MiBee wall kiosk bootstrap.
//
// Signs the kiosk browser in without user interaction and keeps it signed in.
// Talks to the locally running Chromium over the DevTools protocol, so it
// works with any Chromium-based browser and needs no NVR-side change:
//
//   1. wait for the debugging port,
//   2. log in through the normal /api/auth/login endpoint (HTTP BasicAuth),
//   3. store the session token in localStorage (the SPA's own auth storage),
//   4. open the wall with ?kiosk=1,
//   5. every 30s verify the token; after an NVR restart (tokens are
//      process-scoped and become invalid) log in again and reload.
//
// Node 22+ only: uses the built-in fetch and WebSocket globals. Exits when the
// browser goes away so the launcher shell can restart the pair.
const PORT = Number(process.env.CDP_PORT || 9222);
const ORIGIN = (process.env.NVR_URL || '').replace(/\/$/, '');
const USER = process.env.NVR_USER || 'admin';
const PASS = process.env.NVR_PASS || '';
// No ?kiosk=1 here: the wall presentation is a user setting (Settings →
// Surveillance wall), off by default. The flag remains available as a
// one-shot override in the URL.
const WALL_HASH = '#/surveillance';
const WALL_URL = ORIGIN + '/' + WALL_HASH;
const CHECK_MS = 30000;

if (!ORIGIN || !PASS) {
  console.error('mibee-wall: NVR_URL and NVR_PASS are required');
  process.exit(2);
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function waitForPage() {
  for (;;) {
    try {
      const res = await fetch('http://127.0.0.1:' + PORT + '/json');
      if (res.ok) {
        const targets = await res.json();
        const page = targets.find((t) => t.type === 'page');
        if (page) return page;
      }
    } catch {
      /* browser not up yet */
    }
    await sleep(1000);
  }
}

const page = await waitForPage();
const ws = new WebSocket(page.webSocketDebuggerUrl);
await new Promise((resolve, reject) => {
  ws.onopen = resolve;
  ws.onerror = reject;
});

let seq = 0;
const pending = new Map();
ws.onmessage = (event) => {
  const msg = JSON.parse(event.data);
  if (msg.id && pending.has(msg.id)) {
    const p = pending.get(msg.id);
    pending.delete(msg.id);
    if (msg.error) p.reject(new Error(JSON.stringify(msg.error)));
    else p.resolve(msg.result);
  }
};
ws.onclose = () => process.exit(1);

function send(method, params = {}) {
  return new Promise((resolve, reject) => {
    const id = ++seq;
    pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
}

async function evaluate(expression) {
  const res = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
  if (res.exceptionDetails) throw new Error(res.exceptionDetails.text || 'evaluation failed');
  return res.result.value;
}

async function openOrigin() {
  await send('Page.navigate', { url: ORIGIN + '/' });
  for (let i = 0; i < 30; i++) {
    await sleep(500);
    try {
      const ready = await evaluate('location.origin === ' + JSON.stringify(ORIGIN) + " && document.readyState === 'complete'");
      if (ready) return true;
    } catch {
      /* navigation in flight */
    }
  }
  return false;
}

// Logs in and stores the token. Returns true on success.
async function login() {
  try {
    if (!(await openOrigin())) return false;
    const result = await evaluate(`(async () => {
      const res = await fetch('/api/auth/login', {
        method: 'POST',
        headers: { Authorization: 'Basic ' + btoa(${JSON.stringify(USER)} + ':' + ${JSON.stringify(PASS)}) },
      });
      if (!res.ok) return { ok: false, status: res.status };
      const body = await res.json();
      localStorage.setItem('mibee_nvr_token', JSON.stringify({ token: body.token, expiresAt: Date.parse(body.expires_at) }));
      sessionStorage.removeItem('mibee_nvr_logged_out');
      return { ok: true };
    })()`);
    return result && result.ok === true;
  } catch {
    return false;
  }
}

// 'ok' | 'no-token' | 'rejected' | 'unreachable'
async function tokenState() {
  try {
    return await evaluate(`(async () => {
      const stored = JSON.parse(localStorage.getItem('mibee_nvr_token') || 'null');
      if (!stored || !stored.token) return 'no-token';
      if (stored.expiresAt && stored.expiresAt < Date.now()) return 'no-token';
      try {
        const res = await fetch('/api/cameras', { headers: { Authorization: 'Bearer ' + stored.token } });
        if (res.ok) return 'ok';
        return res.status === 401 || res.status === 403 ? 'rejected' : 'unreachable';
      } catch {
        return 'unreachable';
      }
    })()`);
  } catch {
    return 'rejected';
  }
}

async function showWall() {
  const hash = await evaluate('location.hash').catch(() => '');
  if (hash === WALL_HASH) await send('Page.reload', { ignoreCache: false });
  else await send('Page.navigate', { url: WALL_URL });
}

// Initial sign-in, then open the wall even if the NVR is temporarily down
// (the wall shows its own reconnect state and the watchdog retries).
if (!(await login())) {
  await send('Page.navigate', { url: WALL_URL }).catch(() => {});
}
await showWall().catch(() => {});

for (;;) {
  await sleep(CHECK_MS);
  const state = await tokenState();
  if (state === 'ok') {
    // Someone may have navigated away from the wall: bring it back.
    const hash = await evaluate('location.hash').catch(() => WALL_HASH);
    if (!hash.startsWith('#/surveillance')) await send('Page.navigate', { url: WALL_URL }).catch(() => {});
    continue;
  }
  if (state === 'unreachable') continue; // NVR down: keep the wall, retry later
  if (await login()) await showWall();
}