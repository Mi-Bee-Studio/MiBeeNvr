import { describe, it, expect } from 'vitest';
import { renderReleaseNotes } from '$lib/release-notes';

describe('renderReleaseNotes', () => {
  it('renders markdown structure and safe external links', () => {
    const html = renderReleaseNotes(
      "## What's new\n\n- **Fast** thing\n- See [docs](https://example.com/docs)\n\n> note",
    );
    expect(html).toMatch(/<h2[^>]*>.*What.*new.*<\/h2>/);
    expect(html).toContain('<strong>Fast</strong>');
    expect(html).toContain('<li>');
    expect(html).toContain('<blockquote>');
    expect(html).toContain('href="https://example.com/docs"');
    expect(html).toContain('target="_blank"');
    expect(html).toContain('rel="noopener noreferrer"');
  });

  it('renders inline HTML from release notes (centered image block)', () => {
    const html = renderReleaseNotes(
      '<p align="center"><img src="https://raw.githubusercontent.com/Mi-Bee-Studio/MiBeeNvr/v0.17.0/docs/brand/logo-package.svg" width="120" alt="MiBee NVR" /></p>\n\n> **v0.17.0**',
    );
    expect(html).toContain('<p align="center">');
    expect(html).toMatch(
      /<img[^>]+src="https:\/\/raw\.githubusercontent\.com\/Mi-Bee-Studio\/MiBeeNvr\/v0\.17\.0\/docs\/brand\/logo-package\.svg"/,
    );
    expect(html).toContain('width="120"');
    expect(html).toContain('alt="MiBee NVR"');
    expect(html).toContain('loading="lazy"');
    expect(html).toContain('referrerpolicy="no-referrer"');
    expect(html).not.toContain('&lt;p');
    expect(html).toContain('<blockquote>');
  });

  it('strips scripts, event handlers, dangerous URLs and active content', () => {
    const html = renderReleaseNotes(
      '<script>window.__xss = 1</script>\n' +
        '<img src="https://example.com/a.png" onerror="window.__xss=2">\n' +
        '<a href="javascript:alert(1)" onclick="alert(2)">click</a>\n' +
        '<a href="data:text/html,<script>alert(1)</script>">data</a>\n' +
        '<iframe src="https://evil.example"></iframe>\n' +
        '<svg onload="alert(1)"></svg>\n' +
        '<div style="background:url(javascript:alert(1))" class="x" id="y">hi</div>',
    );
    expect(html).not.toMatch(/<script/i);
    expect(html).not.toContain('window.__xss');
    expect(html).not.toContain('onerror');
    expect(html).not.toContain('onclick');
    expect(html).not.toContain('onload');
    expect(html).not.toContain('javascript:');
    expect(html).not.toContain('<iframe');
    expect(html).not.toContain('<svg');
    expect(html).not.toContain('style=');
    expect(html).not.toContain('class=');
    expect(html).not.toContain('id=');
    expect(html).toContain('click');
    expect(html).toContain('hi');
  });

  it('keeps only HTTPS images (drops http and data URIs)', () => {
    const html = renderReleaseNotes(
      '<img src="http://example.com/a.png" alt="http">' +
        '<img src="data:image/svg+xml,<svg onload=alert(1)>" alt="data">' +
        '<img src="https://example.com/ok.png" alt="ok">',
    );
    expect(html).not.toContain('http://example.com/a.png');
    expect(html).not.toContain('data:image');
    expect(html).not.toContain('alt="http"');
    expect(html).not.toContain('alt="data"');
    expect(html).toContain('src="https://example.com/ok.png"');
  });

  it('neutralizes whitespace/entity obfuscated javascript links', () => {
    const html = renderReleaseNotes(
      '<a href="  jav&#x09;ascript:alert(1)">x</a><a href=" https://ok.example/x ">ok</a>',
    );
    expect(html).not.toContain('javascript');
    expect(html).toContain('href="https://ok.example/x"');
  });

  it('returns empty output for empty input', () => {
    expect(renderReleaseNotes('')).toBe('');
  });
});
