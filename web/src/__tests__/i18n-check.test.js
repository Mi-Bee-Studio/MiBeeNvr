import { describe, expect, it } from 'vitest';
import {
  checkDictionaries,
  checkRawFiles,
  extractLiteralKeys,
  findDuplicateKeys,
  loadAllowlist,
  placeholders,
  readDictionaries,
  scanSourceKeys,
} from '../../scripts/i18n-check.mjs';

describe('i18n checker primitives', () => {
  it('extracts only literal t() keys and skips concatenation / interpolation', () => {
    const source = [
      "t('a.b')",
      't("c")',
      't(\`d\`)',
      "t('prefix.' + kind)",
      't(\`dynamic.\${kind}\`)',
      "t('e', { name: value })",
    ].join('\n');
    expect([...extractLiteralKeys(source)].sort()).toEqual(['a.b', 'c', 'd', 'e']);
  });

  it('detects duplicate raw JSON keys', () => {
    expect(findDuplicateKeys('{"a":"1","b":"2","a":"3"}')).toEqual(['a']);
    expect(findDuplicateKeys('{"a":"1","b":"2"}')).toEqual([]);
  });

  it('sorts placeholders including double-brace forms', () => {
    expect(placeholders('{{days}} days, {count} items')).toEqual(['{count}', '{{days}}']);
  });
});

describe('i18n checker rules', () => {
  const allowlist = { untranslatedAllowed: { zh: ['tech'] } };

  it('accepts a complete dictionary', () => {
    const dicts = {
      en: { greeting: 'Hi {name}', tech: 'H.265' },
      zh: { greeting: '你好 {name}', tech: 'H.265' },
    };
    const result = checkDictionaries(dicts, { allowlist, dynamicFamilies: {}, sourceKeys: new Set(['greeting']) });
    expect(result.errors).toEqual([]);
  });

  it('reports missing keys, placeholder drift, empty values and extra keys', () => {
    const dicts = {
      en: { greeting: 'Hi {name}', other: 'OK', empty: 'value' },
      zh: { greeting: '你好', empty: '', extra: '新' },
    };
    const result = checkDictionaries(dicts, { allowlist, dynamicFamilies: {} });
    const text = result.errors.join('\n');
    expect(text).toContain('missing keys vs en.json: other');
    expect(text).toContain('placeholder mismatch');
    expect(text).toContain('is empty');
    expect(text).toContain('extra keys vs en.json: extra');
  });

  it('reports foreign scripts and untranslated values that are not allowlisted', () => {
    const dicts = {
      en: { greeting: 'Hello', codec: 'H.265', englishOnly: 'Only English' },
      ru: { greeting: 'Привет 你好', codec: 'H.265', englishOnly: 'Only English' },
      zh: { greeting: '你好', codec: 'H.265', englishOnly: '只有中文' },
    };
    const result = checkDictionaries(dicts, {
      allowlist: { untranslatedAllowed: { zh: ['codec'], ru: ['codec'] } },
      dynamicFamilies: {},
    });
    const text = result.errors.join('\n');
    expect(text).toContain('ru: greeting contains CJK characters');
    expect(text).toContain('ru: englishOnly has no ru text');
    expect(text).not.toContain('ru: codec has no ru text');
  });

  it('reports literal t() keys missing from en.json', () => {
    const dicts = { en: { known: 'Known' } };
    const result = checkDictionaries(dicts, { dynamicFamilies: {}, sourceKeys: new Set(['known', 'missing.key']) });
    expect(result.errors).toContain("source: t('missing.key') is not in en.json");
  });

  it('reports a missing key in a dynamic concatenation family', () => {
    const dicts = { en: { 'cameras.protocol.rtsp': 'RTSP' } };
    const result = checkDictionaries(dicts, {
      dynamicFamilies: { 'cameras.protocol.': ['rtsp', 'srt'] },
    });
    expect(result.errors).toContain('en: cameras.protocol.srt is missing (dynamic cameras.protocol. family)');
  });

  it('reports BOM and duplicate keys in raw files', () => {
    expect(checkRawFiles({ en: '\uFEFF{"a":"1"}' })).toContain('en: file starts with a BOM');
    expect(checkRawFiles({ en: '{"a":"1","a":"2"}' })).toContain('en: duplicate key a');
  });
});

describe('checked-in dictionaries', () => {
  it('pass all structural, script and source-key checks', () => {
    const { dicts, raw } = readDictionaries();
    const result = checkDictionaries(dicts, {
      allowlist: loadAllowlist(),
      sourceKeys: scanSourceKeys(),
    });
    expect([...checkRawFiles(raw), ...result.errors]).toEqual([]);
  });
});
