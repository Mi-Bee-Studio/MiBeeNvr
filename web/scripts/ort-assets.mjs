import fs from 'node:fs';
import path from 'node:path';

/**
 * onnxruntime-web files the SPA fetches from fixed (un-hashed) URLs.
 *
 * ORT and the AI runtime build these URLs themselves, so Vite's hashed asset
 * pipeline cannot serve them; the build copies each file to its URL path under
 * dist/ and the Go binary embeds it. This list is the single source of truth
 * for which files those are — the vite plugin copies from it, and
 * src/__tests__/ort-assets.test.ts cross-checks it against what the runtime
 * sources actually reference.
 *
 * The ~27 MiB .wasm is deliberately not listed: it is fetched on demand into
 * <data>/ort/ and served by the Go router (#1220).
 */
export const ORT_FIXED_ASSETS = [
  // ESM bundle imported by the inference worker (AiRuntime._loadOrtUmd, worker
  // branch). The smaller wasm-only bundle is not a drop-in: it loads the
  // non-jsep ort-wasm-simd-threaded.wasm, which the on-demand download does
  // not fetch.
  { url: '/ort/ort.all.bundle.min.mjs', file: 'ort.all.bundle.min.mjs' },
  // Thread worker glue, resolved through ort.env.wasm.wasmPaths.
  { url: '/ort/ort-wasm-simd-threaded.jsep.mjs', file: 'ort-wasm-simd-threaded.jsep.mjs' },
  // UMD bundle loaded through a <script> tag on the main thread.
  { url: '/ort.min.js', file: 'ort.min.js' },
];

/** Copy every listed asset from the onnxruntime-web dist to its URL path under outDir. */
export function copyOrtAssets(outDir, ortPkgDir) {
  for (const { url, file } of ORT_FIXED_ASSETS) {
    const src = path.join(ortPkgDir, file);
    if (!fs.existsSync(src)) continue;
    const dest = path.join(outDir, url);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.copyFileSync(src, dest);
  }
}

// A quoted fixed-path ORT URL: /ort/<name>.<mjs|wasm> or /ort.min.js.
const FIXED_ORT_URL = /['"`](\/ort(?:[./][\w.-]+)?\.(?:mjs|wasm|js))['"`]/g;

function* sourceFiles(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === '__tests__') continue;
      yield* sourceFiles(full);
    } else if (/\.(?:ts|js|svelte)$/.test(entry.name) && !/\.test\./.test(entry.name)) {
      yield full;
    }
  }
}

/** Fixed-path ORT URLs referenced by non-test sources under srcDir (sorted, unique). */
export function referencedOrtUrls(srcDir) {
  const urls = new Set();
  for (const file of sourceFiles(srcDir)) {
    for (const match of fs.readFileSync(file, 'utf8').matchAll(FIXED_ORT_URL)) {
      urls.add(match[1]);
    }
  }
  return [...urls].sort();
}

/** Referenced fixed-path ORT URLs the build would not emit. Empty means the contract holds. */
export function missingOrtAssets(srcDir) {
  const emitted = new Set(ORT_FIXED_ASSETS.map((a) => a.url));
  return referencedOrtUrls(srcDir).filter((url) => !emitted.has(url));
}
