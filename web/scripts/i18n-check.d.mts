/**
 * Type declarations for scripts/i18n-check.mjs.
 *
 * The checker itself is plain Node JavaScript (it runs from package.json and
 * CI without a TypeScript loader). svelte-check's checkJs would otherwise
 * type-check the implementation as part of the vitest import and report
 * dozens of missing Node types / implicit-any errors. Keep this facade in
 * sync when the exported surface changes.
 */
export interface TimeView {
  start: number;
  end: number;
}

export interface CheckOptions {
  allowlist?: { untranslatedAllowed?: Record<string, string[]> };
  sourceKeys?: Set<string>;
  dynamicFamilies?: Record<string, string[]>;
  strict?: boolean;
}

export interface CheckResult {
  errors: string[];
  warnings: string[];
  stats: Record<string, { keys: number }>;
}

export function readDictionaries(dir?: string): {
  dicts: Record<string, Record<string, string>>;
  raw: Record<string, string>;
};
export function loadAllowlist(file?: string): { untranslatedAllowed?: Record<string, string[]> };
export function placeholders(value: unknown): string[];
export function findDuplicateKeys(text: string): string[];
export function extractLiteralKeys(source: string): Set<string>;
export function scanSourceKeys(dir?: string): Set<string>;
export function checkDictionaries(
  dicts: Record<string, Record<string, string>>,
  options?: CheckOptions
): CheckResult;
export function checkRawFiles(raw: Record<string, string>): string[];
