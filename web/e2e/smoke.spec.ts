import { expect, test, type Page } from '@playwright/test';

// SPA console smoke (#1358). The gate this exists for: "$derived throws and
// the panel silently renders dead" bugs survived the whole release cycle
// because shell tests stub every panel and jsdom can't see the real
// composition — in a real chromium console they are always a TypeError.
// The assertion is therefore: zero JS console errors and zero uncaught
// page errors across login, the core pages, and every settings category.
//
// Network-status resource noise ("Failed to load resource: 404") goes to a
// separate bucket with an explicit, only-shrinking allowlist — a phantom
// thumbnail on an empty system must not train anyone to ignore real
// TypeErrors, but the bucket is still asserted so resource regressions
// surface.

const USERNAME = 'admin';
const PASSWORD = process.env.NVR_SMOKE_PASSWORD || 'nvr-smoke-password';

// Core pages sweep: hash routes parseRoute understands (#1358 scope:
// "核心页面冒烟"). Empty-system expected: every page must render its
// empty state, not an error card.
const CORE_PAGES = [
  '#/surveillance',
  '#/recordings',
  '#/cameras',
  '#/dashboard',
  '#/dashboard/health',
  '#/dashboard/ai',
  '#/transcoding-history',
];

class ConsoleWatch {
  readonly jsErrors: string[] = [];
  readonly resourceErrors: string[] = [];
  // Only-shrinking allowlist for benign resource noise discovered on the
  // empty system; a JS exception NEVER lands here.
  private readonly resourceAllowlist: RegExp[] = [];

  attach(page: Page): void {
    page.on('console', (msg) => {
      if (msg.type() !== 'error') return;
      const text = msg.text();
      if (this.resourceAllowlist.some((re) => re.test(text))) return;
      if (/failed to load resource/i.test(text)) {
        // The logged-out auth probe is BY DESIGN a 401 — the login and
        // setup pages poll session state and every poll surfaces as a
        // browser resource-error line. A 401 on any AUTHENTICATED page is
        // NOT exempted: that would be a real regression this gate must
        // catch.
        if (/401 \(Unauthorized\)/i.test(text) && /#\/(login|setup)/.test(page.url())) return;
        this.resourceErrors.push(`${page.url()} — ${text}`);
        return;
      }
      this.jsErrors.push(`${page.url()} — ${text}`);
    });
    page.on('pageerror', (err) => {
      this.jsErrors.push(`${page.url()} — uncaught: ${err.message}`);
    });
  }

  assertClean(label: string): void {
    expect(this.jsErrors, `${label}: JS console/page errors must be zero`).toEqual([]);
    expect(this.resourceErrors, `${label}: resource load errors must be zero`).toEqual([]);
  }
}

// settle lets a route's first data fetches run. NOT networkidle: pages with
// persistent connections (SSE/WebSocket) never reach it and the wait would
// burn its whole timeout on every navigation.
const settle = (page: Page, ms = 600) => page.waitForTimeout(ms);

async function login(page: Page): Promise<void> {
  await page.goto('#/login');
  await settle(page);
  // Fields select by type (username text, password) so the labels' i18n
  // language never matters; submit is the form's single type=submit button.
  const userField = page.locator('input[type="text"]');
  const passField = page.locator('input[type="password"]');
  await userField.first().fill(USERNAME);
  await passField.first().fill(PASSWORD);
  await page.locator('button[type="submit"]').click();
  await expect(page).not.toHaveURL(/#\/login/, { timeout: 15_000 });
}

test.describe('SPA console smoke', () => {
  let watch: ConsoleWatch;

  test.beforeEach(({ page }) => {
    watch = new ConsoleWatch();
    watch.attach(page);
  });

  test('login lands on surveillance with a clean console', async ({ page }) => {
    await login(page);
    await expect(page).toHaveURL(/#\/surveillance/);
    // Give the keep-alive route's initial fetches a beat to settle.
    await settle(page, 1000);
    watch.assertClean('surveillance after login');
  });

  test('core pages render their empty states without console errors', async ({ page }) => {
    await login(page);
    for (const hash of CORE_PAGES.slice(1)) {
      await page.goto(hash);
      await settle(page);
    }
    watch.assertClean(`core pages: ${CORE_PAGES.join(', ')}`);
  });

  test('every settings category mounts clean and switches clean', async ({ page }) => {
    await login(page);
    await page.goto('#/settings');
    await settle(page, 1000);

    // The quick-setup wizard modal (aria-modal, intercepts everything)
    // opens on the settings page; dismissing it is a real user path — do
    // that, then sweep the categories underneath.
    const skip = page.getByRole('button', { name: /skip|跳过/i });
    if (await skip.isVisible().catch(() => false)) {
      await skip.click();
      await settle(page, 400);
    }

    // All panels mount simultaneously on first open — the first sweep is
    // where a throwing $derived or broken fetch would show.
    const sidebar = page.locator('nav .md\\:flex > button');
    const count = await sidebar.count();
    expect(count, 'settings sidebar categories must exist').toBeGreaterThan(5);

    for (let i = 0; i < count; i++) {
      await sidebar.nth(i).click();
      // Let this category's data fetches (first mount of its panels) run.
      await settle(page, 400);
    }
    watch.assertClean(`settings categories (${count} swept)`);
  });
});
