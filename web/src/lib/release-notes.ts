/**
 * Release-notes renderer (About & Updates changelog).
 *
 * GitHub release bodies mix Markdown with inline HTML (for example the
 * centered logo block used by the release notes). We render Markdown with
 * `marked` (GFM + raw HTML pass-through) and immediately sanitize the result
 * with DOMPurify before it can reach an {@html} block. A small post-pass then
 * hardens links/images and strips anything outside the display-only whitelist:
 *   - links: only absolute http(s), opened in a new tab with noopener noreferrer
 *   - images: only absolute https, lazy-loaded with no referrer
 *   - no scripts, styles, iframes, SVG/MathML, forms, event handlers or data:/javascript: URLs
 */
import DOMPurify from 'dompurify';
import { marked } from 'marked';

/** Display-only HTML allowed inside the changelog viewer. */
const ALLOWED_TAGS = [
  'p',
  'br',
  'hr',
  'h1',
  'h2',
  'h3',
  'h4',
  'h5',
  'h6',
  'strong',
  'b',
  'em',
  'i',
  'del',
  's',
  'code',
  'pre',
  'blockquote',
  'ul',
  'ol',
  'li',
  'a',
  'img',
  'table',
  'thead',
  'tbody',
  'tfoot',
  'tr',
  'th',
  'td',
  'div',
  'span',
  'details',
  'summary',
  'sup',
  'sub',
  'kbd',
];

/** Attributes kept by DOMPurify; target/rel/loading/referrerpolicy are set in the post-pass. */
const ALLOWED_ATTR = ['href', 'src', 'alt', 'title', 'width', 'height', 'align', 'colspan', 'rowspan', 'start', 'open'];

const FORBID_TAGS = [
  'script',
  'style',
  'iframe',
  'frame',
  'frameset',
  'object',
  'embed',
  'form',
  'input',
  'button',
  'textarea',
  'select',
  'option',
  'link',
  'meta',
  'base',
  'svg',
  'math',
  'template',
  'video',
  'audio',
  'source',
  'canvas',
];

const FORBID_CONTENTS = ['script', 'style', 'iframe', 'object', 'embed', 'template', 'svg', 'math', 'noscript'];

const SAFE_ALIGN = new Set(['left', 'right', 'center', 'justify']);
const DIMENSION_RE = /^\d+(?:\.\d+)?%?$/;

/** Render a GitHub release-notes body (Markdown + inline HTML) to sanitized HTML. */
export function renderReleaseNotes(md: string): string {
  if (!md) return '';

  const rawHtml = marked.parse(md, {
    async: false,
    gfm: true,
    breaks: false,
  }) as string;

  const clean = DOMPurify.sanitize(rawHtml, {
    ALLOWED_TAGS,
    ALLOWED_ATTR,
    FORBID_TAGS,
    FORBID_CONTENTS,
    ALLOW_DATA_ATTR: false,
    ALLOW_ARIA_ATTR: false,
    ALLOW_COMMENTS: false,
    ALLOW_UNKNOWN_PROTOCOLS: false,
  });

  // The sanitized fragment is inert; a detached container lets us harden
  // URLs and add rel/loading attributes without touching live DOM.
  const root = document.createElement('div');
  root.innerHTML = clean;

  for (const a of Array.from(root.querySelectorAll('a'))) {
    const href = (a.getAttribute('href') ?? '').trim();
    if (/^https?:\/\//i.test(href)) {
      a.setAttribute('href', href);
      a.setAttribute('target', '_blank');
      a.setAttribute('rel', 'noopener noreferrer');
    } else {
      a.removeAttribute('href');
      a.removeAttribute('target');
      a.removeAttribute('rel');
    }
  }

  for (const img of Array.from(root.querySelectorAll('img'))) {
    const src = (img.getAttribute('src') ?? '').trim();
    if (!/^https:\/\//i.test(src)) {
      img.remove();
      continue;
    }
    img.setAttribute('src', src);
    img.setAttribute('loading', 'lazy');
    img.setAttribute('decoding', 'async');
    img.setAttribute('referrerpolicy', 'no-referrer');
    for (const dim of ['width', 'height']) {
      const v = img.getAttribute(dim);
      if (v !== null) {
        const trimmed = v.trim();
        if (DIMENSION_RE.test(trimmed)) img.setAttribute(dim, trimmed);
        else img.removeAttribute(dim);
      }
    }
  }

  for (const el of Array.from(root.querySelectorAll('[align]'))) {
    const align = (el.getAttribute('align') ?? '').trim().toLowerCase();
    if (SAFE_ALIGN.has(align)) el.setAttribute('align', align);
    else el.removeAttribute('align');
  }

  return root.innerHTML;
}
