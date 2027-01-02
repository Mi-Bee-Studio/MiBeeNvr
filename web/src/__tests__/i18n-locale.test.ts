import { cleanup, render } from '@testing-library/svelte';
import { describe, it, expect, afterEach } from 'vitest';
import { state, setLang, currentLocale, initI18n } from '../lib/i18n/index.svelte';
import LanguageSwitcher from '../lib/components/LanguageSwitcher.svelte';

afterEach(cleanup);

describe('currentLocale', () => {
  it('maps every UI language to its BCP-47 locale', () => {
    setLang('zh');
    expect(currentLocale()).toBe('zh-CN');
    setLang('en');
    expect(currentLocale()).toBe('en-US');
    setLang('ru');
    expect(currentLocale()).toBe('ru-RU');
    setLang('ja');
    expect(currentLocale()).toBe('ja-JP');
    setLang('sv');
    expect(currentLocale()).toBe('sv-SE');
  });

  it('falls back to en-US for unknown state', () => {
    state.currentLang = 'xx';
    expect(currentLocale()).toBe('en-US');
  });
});

describe('locale-aware formatting', () => {
  // parseServerDate treats zoneless strings as UTC; pin the input with Z so
  // expectations hold in any test-runner timezone.
  const iso = '2026-10-07T12:00:00Z';

  it('formatDate uses the ru locale when ru is active', async () => {
    setLang('ru');
    const { formatDate } = await import('../lib/format');
    const out = formatDate(iso);
    expect(out.toLowerCase()).toContain('окт');
    expect(out).toMatch(/2026/);
  });

  it('formatDate uses zh-CN for zh', async () => {
    setLang('zh');
    const { formatDate } = await import('../lib/format');
    expect(formatDate(iso)).toContain('10月');
  });

  it('formatRelativeTime renders Russian relative units under ru', async () => {
    setLang('ru');
    const { formatRelativeTime } = await import('../lib/format');
    const now = new Date('2026-10-07T12:10:00Z');
    const out = formatRelativeTime('2026-10-07T12:00:00Z', now);
    // ru-RU Intl.RelativeTimeFormat: "10 минут назад"
    expect(out.toLowerCase()).toContain('минут');
  });

  it('formatDate uses ja-JP for ja', async () => {
    setLang('ja');
    const { formatDate } = await import('../lib/format');
    expect(formatDate(iso)).toContain('2026年10月');
  });

  it('formatRelativeTime renders Japanese relative units under ja', async () => {
    setLang('ja');
    const { formatRelativeTime } = await import('../lib/format');
    const now = new Date('2026-10-07T12:10:00Z');
    // ja-JP Intl.RelativeTimeFormat: "10 分前"
    expect(formatRelativeTime('2026-10-07T12:00:00Z', now)).toContain('分前');
  });

  it('calendar month names localize via currentLocale', async () => {
    setLang('ru');
    const locale = currentLocale();
    const october = new Date(2000, 9, 1).toLocaleDateString(locale, { month: 'long' });
    expect(october.toLowerCase()).toBe('октябрь');
  });
});

describe('ja UI language', () => {
  afterEach(() => {
    localStorage.removeItem('mibee_nvr_lang');
  });

  it('detects a Japanese browser language', () => {
    localStorage.removeItem('mibee_nvr_lang');
    const desc = Object.getOwnPropertyDescriptor(Navigator.prototype, 'language');
    Object.defineProperty(navigator, 'language', { value: 'ja-JP', configurable: true });
    try {
      initI18n();
      expect(state.currentLang).toBe('ja');
      expect(document.documentElement.lang).toBe('ja');
    } finally {
      delete (navigator as unknown as { language?: string }).language;
      if (desc) Object.defineProperty(Navigator.prototype, 'language', desc);
    }
  });

  it('offers Japanese in the language switcher under its own name', () => {
    setLang('en');
    const { container } = render(LanguageSwitcher);
    const option = container.querySelector('option[value="ja"]');
    expect(option?.textContent).toBe('日本語');
  });
});

describe('sv UI language', () => {
  afterEach(() => {
    localStorage.removeItem('mibee_nvr_lang');
  });

  it('formatDate uses sv-SE for sv', async () => {
    setLang('sv');
    const { formatDate } = await import('../lib/format');
    const out = formatDate('2026-10-07T12:00:00Z');
    expect(out.toLowerCase()).toContain('okt');
    expect(out).toMatch(/2026/);
  });

  it('formatRelativeTime renders Swedish relative units under sv', async () => {
    setLang('sv');
    const { formatRelativeTime } = await import('../lib/format');
    const now = new Date('2026-10-07T12:10:00Z');
    expect(formatRelativeTime('2026-10-07T12:00:00Z', now).toLowerCase()).toContain('minuter sedan');
  });

  it('detects a Swedish browser language', () => {
    localStorage.removeItem('mibee_nvr_lang');
    const desc = Object.getOwnPropertyDescriptor(Navigator.prototype, 'language');
    Object.defineProperty(navigator, 'language', { value: 'sv-SE', configurable: true });
    try {
      initI18n();
      expect(state.currentLang).toBe('sv');
      expect(document.documentElement.lang).toBe('sv');
    } finally {
      delete (navigator as unknown as { language?: string }).language;
      if (desc) Object.defineProperty(Navigator.prototype, 'language', desc);
    }
  });

  it('offers Swedish in the language switcher under its own name', () => {
    setLang('en');
    const { container } = render(LanguageSwitcher);
    const option = container.querySelector('option[value="sv"]');
    expect(option?.textContent).toBe('Svenska');
  });
});
