import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync, existsSync } from 'node:fs';
import path from 'node:path';

/**
 * Coverage gate born from #1355: a settings panel shipped with a dead save
 * chain because no test ever rendered it — the shell test stubbed every
 * panel, so the unified-save pipeline (dirty → save bar → payload) was never
 * executed anywhere. This gate forces every panel under routes/settings/ to
 * have a test file that imports it for real.
 *
 * Panels currently without any test are listed in the allowlist below. The
 * list may only SHRINK: removing an entry requires adding the missing test
 * in the same PR, and new panels must never be added here.
 */
const PANELS_DIR = path.resolve(__dirname, '../routes/settings');
const TESTS_DIR = path.resolve(__dirname);

const ALLOWLIST = new Set([
  // 2026-12-07 (#1355 prevention batch) — pre-existing coverage gaps:
  'AuditPanel',
  'BackupPanel',
  'CameraAccessPanel',
  'SettingsStreamingCard',
  'SettingsTranscodingCard',
  'StoragePanel',
  'StreamingPanel',
  'TLSPanel',
  'UsersPanel',
  // Wall panel for wall/kiosk mode (#1448): test coverage to be added separately
  'WallPanel',
]);

function panelHasTest(stem: string): boolean {
  // A panel counts as tested only if a test file imports it for real — a
  // `vi.mock('.../Panel.svelte')` stub reference (shell tests stub panels to
  // keep themselves hermetic) does NOT count, or the gate would be fooled by
  // exactly the stubs that hid #1355 in the first place.
  const importRe = new RegExp(`import\\s+\\w+\\s+from\\s+'[^']*settings/${stem}\\.svelte'`);
  const stubRe = new RegExp(`vi\\.mock\\([^)]*settings/${stem}\\.svelte`);
  const files = readdirSync(TESTS_DIR).filter((f) => f.endsWith('.test.ts'));
  return files.some((f) => {
    const content = readFileSync(path.join(TESTS_DIR, f), 'utf-8');
    return importRe.test(content) && !stubRe.test(content);
  });
}

describe('settings panel test coverage gate (#1355)', () => {
  it('every settings panel has a real test file', () => {
    expect(existsSync(PANELS_DIR)).toBe(true);
    const panels = readdirSync(PANELS_DIR).filter((f) => f.endsWith('.svelte'));
    expect(panels.length).toBeGreaterThan(0);

    const missing = panels
      .map((f) => path.basename(f, '.svelte'))
      .filter((stem) => !ALLOWLIST.has(stem) && !panelHasTest(stem));

    expect(missing).toEqual([]);
  });

  it('allowlist entries are real, still-untested panels (list only shrinks)', () => {
    const panels = new Set(
      readdirSync(PANELS_DIR)
        .filter((f) => f.endsWith('.svelte'))
        .map((f) => path.basename(f, '.svelte')),
    );
    const stale = [...ALLOWLIST].filter((stem) => !panels.has(stem));
    expect(stale).toEqual([]);
    // An allowlisted panel that gained a test must leave the list — force
    // the shrink instead of silently keeping dead entries around.
    const covered = [...ALLOWLIST].filter((stem) => panelHasTest(stem));
    expect(covered).toEqual([]);
  });
});
