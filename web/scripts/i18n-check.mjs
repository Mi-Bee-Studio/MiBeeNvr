#!/usr/bin/env node
/**
 * i18n dictionary checker (multilingual maintenance guard).
 *
 * Run from anywhere (npm script):  node scripts/i18n-check.mjs
 *
 * It checks the things a normal key-parity unit test cannot see:
 *   - raw duplicate keys (JSON.parse silently keeps the last one)
 *   - missing / extra keys and placeholder mismatches vs en.json
 *   - empty values, U+FFFD, BOM and non-string values
 *   - script contamination (Cyrillic in zh/en, CJK in ru/en, simplified-only
 *     characters in ja)
 *   - values that are still entirely English in zh/ru/ja, unless the key is
 *     listed in scripts/i18n-allowlist.json (technical names such as H.265,
 *     RTSP, URL stay in Latin script on purpose)
 *   - literal t('...') keys used in the Svelte and TypeScript source tree
 *     that are missing from en.json (string concatenation and template interpolation are
 *     skipped, so dynamic prefixes do not turn into false positives)
 *
 * Exit code 1 when an error is found. `--strict` promotes warnings (leading /
 * trailing whitespace) to errors. `--json` prints a machine-readable report.
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
export const webRoot = path.resolve(scriptDir, '..');
export const defaultLocaleDir = path.join(webRoot, 'src', 'lib', 'i18n');
export const defaultSourceDir = path.join(webRoot, 'src');
export const defaultAllowlistPath = path.join(scriptDir, 'i18n-allowlist.json');

const TARGET_SCRIPT = {
  zh: /[\u3400-\u9fff]/,
  ru: /[\u0400-\u04ff]/,
  ja: /[\u3040-\u30ff\u3400-\u9fff]/,
};

const FOREIGN_SCRIPTS = {
  zh: [[/[\u0400-\u04ff]/, 'Cyrillic']],
  ru: [[/[\u3040-\u30ff\u3400-\u9fff]/, 'CJK']],
  en: [[/[\u0400-\u04ff\u3040-\u30ff\u3400-\u9fff]/, 'non-Latin']],
  ja: [[/[\u0400-\u04ff]/, 'Cyrillic']],
  sv: [[/[\u0400-\u04ff\u3040-\u30ff\u3400-\u9fff]/, 'non-Latin']],
};

// Dynamic key families built by string concatenation in the SPA
// (e.g. t('cameras.protocol.' + camera.protocol)). The source scan cannot see
// the value, so the known enum values are listed here; add a value when the
// backend/UI gains one.
const DYNAMIC_KEY_FAMILIES = {
  'cameras.protocol.': ['rtsp', 'http', 'onvif', 'srt', 'rtmp', 'whip', 'xiaomi', 'timelapse', 'gb28181'],
  'cameras.encoding.': ['h264', 'h265', 'mjpeg', 'jpeg', 'auto', 'audio'],
  'cameras.pushStatus.': [
    'idle',
    'connecting',
    'streaming',
    'reconnecting',
    'error',
    'transcoding',
    'overheating',
    'avDrift',
  ],
};

// Simplified-only characters that never appear in Japanese orthography.
const SIMPLIFIED_ONLY =
  /[设备录删储连开关态据历视频码输网络总览选择户权确认证验试页应显签图标转质线务动门锁键盘际发时过还这们个么为说就读让给对将单击间车马鸟龙龟]/u;

export function readDictionaries(dir = defaultLocaleDir) {
  const files = fs
    .readdirSync(dir)
    .filter((name) => name.endsWith('.json'))
    .sort();
  const raw = {};
  const dicts = {};
  for (const file of files) {
    const locale = file.replace(/\.json$/, '');
    const text = fs.readFileSync(path.join(dir, file), 'utf8');
    raw[locale] = text;
    dicts[locale] = JSON.parse(text);
  }
  return { dicts, raw };
}

export function loadAllowlist(file = defaultAllowlistPath) {
  if (!fs.existsSync(file)) return { untranslatedAllowed: {} };
  return JSON.parse(fs.readFileSync(file, 'utf8'));
}

export function placeholders(value) {
  return [...String(value).matchAll(/\{\{?\w+\}?\}/g)].map((m) => m[0]).sort();
}

/** Duplicate top-level keys from the raw JSON text (JSON.parse keeps the last). */
export function findDuplicateKeys(text) {
  const seen = new Set();
  const duplicates = new Set();
  const containers = [];
  let i = 0;

  while (i < text.length) {
    const char = text[i];
    if (char === '"') {
      let j = i + 1;
      let key = '';
      while (j < text.length) {
        if (text[j] === '\\') {
          key += text[j] + (text[j + 1] ?? '');
          j += 2;
          continue;
        }
        if (text[j] === '"') break;
        key += text[j];
        j += 1;
      }
      let k = j + 1;
      while (k < text.length && /\s/.test(text[k])) k += 1;
      // Only keys directly inside the root object are dictionary keys.
      if (text[k] === ':' && containers.length === 1 && containers[0] === '{') {
        if (seen.has(key)) duplicates.add(key);
        else seen.add(key);
      }
      i = j + 1;
      continue;
    }
    if (char === '{' || char === '[') containers.push(char);
    else if (char === '}' || char === ']') containers.pop();
    i += 1;
  }

  return [...duplicates];
}

/**
 * Literal t('key') / t("key") / t(`key`) calls. The lookahead requires a
 * closing `)` or `,` right after the literal, so `t('prefix.' + value)` and
 * template interpolation are intentionally skipped.
 */
export function extractLiteralKeys(source) {
  const keys = new Set();
  for (const match of source.matchAll(/\bt\(\s*(['"])([^'"]+)\1\s*(?=[),])/g)) {
    keys.add(match[2]);
  }
  for (const match of source.matchAll(/\bt\(\s*\x60([^$\x60]*)\x60\s*(?=[),])/g)) {
    keys.add(match[1]);
  }
  return keys;
}

function walkSources(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === 'node_modules' || entry.name === '__tests__') continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === 'i18n') continue;
      walkSources(full, out);
      continue;
    }
    if (entry.name.includes('.test.')) continue;
    if (entry.name.endsWith('.svelte') || entry.name.endsWith('.ts')) out.push(full);
  }
  return out;
}

export function scanSourceKeys(dir = defaultSourceDir) {
  const keys = new Set();
  for (const file of walkSources(dir)) {
    const source = fs.readFileSync(file, 'utf8');
    for (const key of extractLiteralKeys(source)) keys.add(key);
  }
  return keys;
}

export function checkDictionaries(dicts, options = {}) {
  const {
    allowlist = { untranslatedAllowed: {} },
    sourceKeys = new Set(),
    dynamicFamilies = DYNAMIC_KEY_FAMILIES,
    strict = false,
  } = options;
  const errors = [];
  const warnings = [];
  const en = dicts.en;
  if (!en) return { errors: ['en.json is missing'], warnings, stats: {} };

  const add = (list, message) => list.push(message);
  const stats = {};

  for (const [locale, dict] of Object.entries(dicts)) {
    if (!dict || typeof dict !== 'object' || Array.isArray(dict)) {
      add(errors, `${locale}: dictionary must be a JSON object`);
      continue;
    }
    stats[locale] = { keys: Object.keys(dict).length };

    const allowed = new Set(allowlist.untranslatedAllowed?.[locale] ?? []);
    const target = TARGET_SCRIPT[locale];
    const foreign = FOREIGN_SCRIPTS[locale] ?? [];

    for (const [key, value] of Object.entries(dict)) {
      if (typeof value !== 'string') {
        add(errors, `${locale}: ${key} is not a string`);
        continue;
      }
      if (!value.trim()) add(errors, `${locale}: ${key} is empty`);
      if (value.includes('\uFFFD')) add(errors, `${locale}: ${key} contains U+FFFD (encoding damage)`);
      if (value !== value.trim()) add(warnings, `${locale}: ${key} has leading/trailing whitespace`);
      if (key.startsWith('lang.')) continue;

      for (const [pattern, name] of foreign) {
        if (pattern.test(value)) add(errors, `${locale}: ${key} contains ${name} characters`);
      }
      if (locale === 'ja' && SIMPLIFIED_ONLY.test(value)) {
        add(errors, `${locale}: ${key} contains Simplified-Chinese-only characters`);
      }
      // zh/ru/ja values must contain at least one character of their script
      // when they contain Latin letters at all; pure symbols (e.g. "≥") pass.
      if (target && /[A-Za-z]/.test(value) && !target.test(value) && !allowed.has(key)) {
        add(
          errors,
          `${locale}: ${key} has no ${locale} text (${JSON.stringify(value)}) — translate it or add it to web/scripts/i18n-allowlist.json`,
        );
      }
      // A translation that is exactly the English sentence is almost never
      // intentional; this catches a copied value even when the locale script
      // check somehow passed.
      if (locale !== 'en' && value === en[key] && /[A-Za-z]/.test(value) && !allowed.has(key)) {
        add(errors, `${locale}: ${key} is identical to en.json — translate it or allowlist it`);
      }
    }
  }

  for (const locale of Object.keys(dicts).filter((l) => l !== 'en')) {
    const dict = dicts[locale];
    if (!dict || typeof dict !== 'object') continue;
    const missing = Object.keys(en).filter((key) => !(key in dict));
    const extra = Object.keys(dict).filter((key) => !(key in en));
    if (missing.length)
      add(
        errors,
        `${locale}: missing keys vs en.json: ${missing.slice(0, 20).join(', ')}${missing.length > 20 ? ' …' : ''}`,
      );
    if (extra.length)
      add(errors, `${locale}: extra keys vs en.json: ${extra.slice(0, 20).join(', ')}${extra.length > 20 ? ' …' : ''}`);

    for (const key of Object.keys(en)) {
      if (!(key in dict)) continue;
      const a = JSON.stringify(placeholders(en[key]));
      const b = JSON.stringify(placeholders(dict[key]));
      if (a !== b) add(errors, `${locale}: ${key} placeholder mismatch (en ${a}, ${locale} ${b})`);
    }
  }

  for (const key of sourceKeys) {
    if (!(key in en)) add(errors, `source: t('${key}') is not in en.json`);
  }

  for (const [prefix, values] of Object.entries(dynamicFamilies)) {
    for (const value of values) {
      const key = prefix + value;
      if (!(key in en)) add(errors, `en: ${key} is missing (dynamic ${prefix} family)`);
    }
  }

  if (strict) {
    errors.push(...warnings.splice(0));
  }
  return { errors, warnings, stats };
}

export function checkRawFiles(raw) {
  const errors = [];
  for (const [locale, text] of Object.entries(raw)) {
    if (text.charCodeAt(0) === 0xfeff) errors.push(`${locale}: file starts with a BOM`);
    for (const key of findDuplicateKeys(text)) errors.push(`${locale}: duplicate key ${key}`);
  }
  return errors;
}

function main(argv) {
  const strict = argv.includes('--strict');
  const json = argv.includes('--json');
  const { dicts, raw } = readDictionaries();
  const sourceKeys = scanSourceKeys();
  const result = checkDictionaries(dicts, { allowlist: loadAllowlist(), sourceKeys, strict });
  const rawErrors = checkRawFiles(raw);
  const errors = [...rawErrors, ...result.errors];

  if (json) {
    console.log(JSON.stringify({ ...result, errors }, null, 2));
  } else {
    console.log(`i18n check: ${Object.keys(dicts).length} locales, ${Object.keys(dicts.en).length} keys`);
    for (const [locale, info] of Object.entries(result.stats)) {
      console.log(`  ${locale}: ${info.keys} keys`);
    }
    if (result.warnings.length) {
      console.log(`\nWarnings (${result.warnings.length}):`);
      for (const warning of result.warnings) console.log(`  - ${warning}`);
    }
    if (errors.length) {
      console.log(`\nErrors (${errors.length}):`);
      for (const error of errors) console.log(`  - ${error}`);
      console.log('\ni18n check failed.');
      process.exitCode = 1;
    } else {
      console.log('\ni18n check passed.');
    }
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2));
}
