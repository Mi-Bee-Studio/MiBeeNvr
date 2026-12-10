import { request } from '@playwright/test';

// Global setup: arm the admin credential through the first-boot setup API
// so the smoke can exercise the REAL login flow in the browser. Idempotent:
// against a data dir that already completed setup, the endpoint rejects and
// we proceed with the configured credentials.

const password = process.env.NVR_SMOKE_PASSWORD || 'nvr-smoke-password';

async function main() {
  const base = process.env.NVR_SMOKE_BASE_URL || 'http://127.0.0.1:18090';
  const ctx = await request.newContext({ baseURL: base });
  try {
    const health = await ctx.get('/api/health');
    if (!health.ok()) {
      throw new Error(`server not healthy at ${base}: HTTP ${health.status()}`);
    }
    const resp = await ctx.post('/api/setup', {
      data: { username: 'admin', password },
      failOnStatusCode: false,
    });
    if (!resp.ok()) {
      const body = await resp.text();
      // Already-configured data dir: fine, the credential must match then.
      if (!/already|password_hash/i.test(body)) {
        console.warn(`setup endpoint said ${resp.status()}: ${body.slice(0, 200)}`);
      }
    }

    // Log in on the API context and mark the quick-setup wizard complete:
    // the wizard modal is server-gated (GET /api/setup/guide) and would
    // otherwise intercept every settings-page click with an aria-modal.
    // Auth is a bearer token in the login response body, not a cookie.
    const login = await ctx.post('/api/auth/login', {
      data: { username: 'admin', password },
      failOnStatusCode: false,
    });
    if (login.ok()) {
      const { token } = (await login.json()) as { token?: string };
      if (token) {
        await ctx.post('/api/setup/complete', {
          headers: { Authorization: `Bearer ${token}` },
          failOnStatusCode: false,
        });
      }
    }
  } finally {
    await ctx.dispose();
  }
}

export default main;
