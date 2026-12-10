import { defineConfig } from 'vitest/config'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import tailwindcss from '@tailwindcss/vite'
import path from 'path'
import fs from 'node:fs'
import { execSync } from 'node:child_process'
import { copyOrtAssets, missingOrtAssets } from './scripts/ort-assets.mjs'

/**
 * Service-Worker cache-versioning plugin.
 *
 * Rewrites the `__SW_CACHE_VERSION__` placeholder in the built `dist/sw.js`
 * to a unique per-build stamp (timestamp). `public/sw.js` is copied verbatim
 * by Vite, so without this plugin the SW's CACHE_VERSION is a fixed literal —
 * which means a newly deployed frontend never invalidates the old SW cache and
 * users keep running stale JS chunks (orchestrator/zombie fixes would be
 * invisible to browsers that loaded an older build). With a fresh version per
 * build, the SW's `activate` handler purges every prior cache on next load.
 *
 * The version string also changes sw.js's bytes each build, so the browser
 * detects an updated SW → skipWaiting → clients.claim applies it immediately.
 */
function swVersionPlugin() {
  const version = 'mibee-nvr-' + Date.now();
  return {
    name: 'sw-cache-version',
    apply: 'build',
    // closeBundle runs after Vite has copied public/ into dist/, so dist/sw.js
    // exists and can be rewritten in place.
    closeBundle() {
      const outDir = path.resolve('dist');
      const swPath = path.join(outDir, 'sw.js');
      if (fs.existsSync(swPath)) {
        const src = fs.readFileSync(swPath, 'utf8');
        fs.writeFileSync(swPath, src.replace(/__SW_CACHE_VERSION__/g, version));
      }
    },
  };
}

/**
 * onnxruntime-web fixed-path assets.
 *
 * The AI runtime fetches ORT files from fixed (un-hashed) URLs that ORT and
 * runtime.ts build themselves, so Vite's hashed asset pipeline cannot serve
 * them: the inference worker imports /ort/ort.all.bundle.min.mjs, ORT's
 * threaded WASM backend resolves the /ort/ort-wasm-simd-threaded.jsep.{mjs,wasm}
 * pair through env.wasm.wasmPaths, and the main thread loads /ort.min.js. A
 * missing file surfaces as a misleading runtime failure rather than a build
 * error (issue #109: "no available backend" read as "protobuf parsing failed").
 *
 * web/scripts/ort-assets.mjs is the single source of truth for that list;
 * this plugin copies it into dist/. Everything except the ~27 MiB .wasm is
 * embedded — that binary is fetched on demand into <data>/ort/ and served by
 * the Go router (#1220). The build fails when runtime code references a
 * fixed-path ORT URL that is not on the list: dropping the worker bundle that
 * way once left the AI overlay dead with every test green (#1309).
 */
function ortAssetsPlugin() {
  return {
    name: 'ort-wasm-assets',
    apply: 'build',
    closeBundle() {
      const missing = missingOrtAssets(path.resolve('src'));
      if (missing.length > 0) {
        throw new Error(
          `ORT assets referenced by the SPA but not emitted by the build: ${missing.join(', ')} ` +
            '(add them to ORT_FIXED_ASSETS in web/scripts/ort-assets.mjs)',
        );
      }
      copyOrtAssets(path.resolve('dist'), path.resolve('node_modules/onnxruntime-web/dist'));
    },
  };
}

/**
 * SPA build-fingerprint plugin.
 *
 * Emits dist/build-info.json (git describe + build timestamp) which the Go
 * binary embeds and surfaces via /api/version (`spa_build`) and the startup
 * log. Motivation: the 2026-09-25 outage was a stale SPA embedded into a
 * fresh binary, and nothing on the running system could tell the two apart —
 * the binary's version said "new" while the frontend was weeks old. With
 * the fingerprint, "which frontend is deployed" is a one-glance answer.
 */
function spaBuildInfoPlugin() {
  return {
    name: 'spa-build-info',
    apply: 'build',
    closeBundle() {
      let git = '';
      try {
        git = execSync('git describe --tags --always --dirty=-dirty --match "v[0-9]*"', {
          stdio: ['ignore', 'pipe', 'ignore'],
        })
          .toString()
          .trim();
      } catch {
        git = ''; // not a git checkout (e.g. released tarball build)
      }
      fs.writeFileSync(
        path.resolve('dist', 'build-info.json'),
        JSON.stringify({ built_at: new Date().toISOString(), git: git || 'unknown' }, null, 2) + '\n'
      );
    },
  };
}

// https://vite.dev/config/
export default defineConfig({
  // Relative base: index.html asset URLs resolve against the document URL, so
  // the SAME build serves the SPA at "/" (direct access) and under a reverse-
  // proxy / unified-gateway prefix like fnOS "/app/mibee-nvr" (#394). The
  // backend injects window.__NVR_BASE__ so runtime code (API/stream URLs)
  // knows the prefix.
  base: './',
  plugins: [svelte(), tailwindcss(), swVersionPlugin(), ortAssetsPlugin(), spaBuildInfoPlugin()],
  resolve: {
    alias: {
      $lib: path.resolve('./src/lib'),
    },
    extensions: ['.js', '.ts', '.svelte', '.svelte.ts'],
    conditions: ['browser'],
  },
  optimizeDeps: {
    // @yume-chan/libde265 dynamically loads its WASM blob in a way Vite's
    // dep-optimizer mis-resolves; exclude it so the WASM loader runs at
    // runtime via dynamic import(). (opus-decoder, which would have the same
    // issue, is not used — Opus goes through WebCodecs AudioDecoder instead.
    // @audio/decode-aac was removed entirely in #319.)
    exclude: ['@yume-chan/libde265'],
  },
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('node_modules/chart.js')) {
            return 'vendor-chart';
          }
          if (id.includes('node_modules/svelte')) {
            return 'vendor-svelte';
          }
          if (id.includes('node_modules/hls.js')) {
            return 'vendor-hls';
          }
          if (id.includes('node_modules/lucide-svelte')) {
            return 'vendor-lucide';
          }
          if (id.includes('node_modules/onnxruntime-web')) {
            return 'vendor-onnx';
          }
          if (id.includes('node_modules/@yume-chan/libde265')) {
            return 'vendor-libde265';
          }
          // Note: opus-decoder is deliberately NOT given an explicit
          // manualChunk. Forcing it into a separate named chunk triggers a
          // Rolldown panic ("Symbol assignNames should belong to a chunk").
          // Vite's default code-splitting keeps the payload lazy.
          if (id.includes('node_modules')) {
            return 'vendor';
          }
        },
      },
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./vitest.setup.js'],
    // Playwright owns e2e/ (#1358): vitest's default include would sweep
    // e2e/*.spec.ts into jsdom, where Playwright's test.describe throws.
    exclude: ['**/node_modules/**', 'e2e/**'],
  },
})
