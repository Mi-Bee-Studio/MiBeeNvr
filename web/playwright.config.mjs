import { defineConfig } from '@playwright/test';

// SPA console smoke (#1358): headless chromium against the REAL server
// binary — the render bugs this gate exists for ($derived throwing and
// silently swallowing a panel, save-bar not rendering) only surface when
// real panels compose against real API answers in a real browser console.
// The server is started by the caller (CI step or build/smoke launcher)
// with NVR_SMOKE_PORT; this config only points Playwright at it.

const port = process.env.NVR_SMOKE_PORT || '18090';

export default defineConfig({
  testDir: './e2e',
  globalSetup: './e2e/global-setup.ts',
  timeout: 120_000,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    viewport: { width: 1440, height: 900 }, // desktop sidebar, not the mobile tabs
    trace: 'retain-on-failure',
  },
  outputDir: './test-results/',
});
