import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const ROOT = join(process.cwd(), 'src');

function svelteFiles(dir: string): string[] {
  const out: string[] = [];
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) out.push(...svelteFiles(p));
    else if (name.endsWith('.svelte')) out.push(p);
  }
  return out;
}

/**
 * Custom component tags must be imported (or locally declared) in the same
 * file. Svelte compiles unknown capitalised tags into dynamic components with
 * a warning only, so a missing import ships and crashes the page at runtime
 * (#1272/#1279).
 */
export function missingComponentImports(source: string): string[] {
  const imported = new Set<string>();
  for (const m of source.matchAll(/import\s+([A-Za-z0-9_$]+)(?:\s*,\s*\{[^}]*\})?\s+from/g)) imported.add(m[1]);
  for (const m of source.matchAll(/import\s*\{([^}]+)\}\s*from/g)) {
    for (const part of m[1].split(',')) {
      const name = part.trim().split(/\s+as\s+/).pop()?.trim();
      if (name) imported.add(name);
    }
  }
  // Locally declared components ({#each ... as Panel}, snippets, {@const}, let/const).
  for (const m of source.matchAll(/(?:let|const|var|\{@const)\s+([A-Z][A-Za-z0-9_$]*)/g)) imported.add(m[1]);
  for (const m of source.matchAll(/\{#each[^}]*\bas\s+([A-Z][A-Za-z0-9_$]*)/g)) imported.add(m[1]);
  for (const m of source.matchAll(/\{#snippet\s+([A-Z][A-Za-z0-9_$]*)/g)) imported.add(m[1]);

  // Only markup matters: strip <script>/<style> so TypeScript generics
  // (Map<X>, Array<Y>) and DOM types are not mistaken for components.
  const markup = source
    .replace(/<script[\s\S]*?<\/script>/g, '')
    .replace(/<style[\s\S]*?<\/style>/g, '');
  const used = new Set<string>();
  for (const m of markup.matchAll(/<([A-Z][A-Za-z0-9_$]*)/g)) used.add(m[1]);

  return [...used].filter((name) => !imported.has(name)).sort();
}

describe('component imports', () => {
  it('every Svelte custom tag is imported or declared', () => {
    const broken: string[] = [];
    for (const file of svelteFiles(ROOT)) {
      const missing = missingComponentImports(readFileSync(file, 'utf8'));
      if (missing.length) broken.push(file.replace(ROOT + '/', '') + ': ' + missing.join(', '));
    }
    expect(broken, broken.join('\n')).toEqual([]);
  });

  it('detects a removed import (negative check)', () => {
    const source = `<script lang="ts">\n  import HealthPanel from './HealthPanel.svelte';\n</script>\n<HealthPanel />\n<MissingCard />\n`;
    expect(missingComponentImports(source)).toEqual(['MissingCard']);
  });
});
