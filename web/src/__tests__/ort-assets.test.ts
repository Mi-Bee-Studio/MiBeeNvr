import { describe, it, expect } from 'vitest';
import { mkdtempSync, mkdirSync, writeFileSync, existsSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { ORT_FIXED_ASSETS, copyOrtAssets, missingOrtAssets, referencedOrtUrls } from '../../scripts/ort-assets.mjs';

// Build contract for the browser AI runtime: every onnxruntime-web file the
// SPA fetches from a fixed URL must be emitted by the build. A gap here is
// invisible to every other test — the bundle builds, the unit tests pass, and
// the inference worker 404s in the browser.

// vitest runs from web/ (same convention as component-imports.test.ts).
const webRoot = process.cwd();
const ortPkgDist = path.join(webRoot, 'node_modules', 'onnxruntime-web', 'dist');

function withTempDir<T>(fn: (dir: string) => T): T {
  const dir = mkdtempSync(path.join(tmpdir(), 'ort-assets-'));
  try {
    return fn(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

describe('ORT fixed-path assets', () => {
  it('emits every fixed-path ORT URL the runtime sources reference', () => {
    expect(missingOrtAssets(path.join(webRoot, 'src'))).toEqual([]);
  });

  it('includes the bundle the inference worker imports', () => {
    expect(referencedOrtUrls(path.join(webRoot, 'src'))).toContain('/ort/ort.all.bundle.min.mjs');
    expect(ORT_FIXED_ASSETS.map((a) => a.url)).toContain('/ort/ort.all.bundle.min.mjs');
  });

  it('lists only files that ship in onnxruntime-web', () => {
    for (const { file } of ORT_FIXED_ASSETS) {
      expect(existsSync(path.join(ortPkgDist, file)), file).toBe(true);
    }
  });

  it('copies each asset to its URL path under the output directory', () => {
    withTempDir((outDir) => {
      copyOrtAssets(outDir, ortPkgDist);
      for (const { url, file } of ORT_FIXED_ASSETS) {
        const copied = path.join(outDir, url);
        expect(existsSync(copied), url).toBe(true);
        expect(readFileSync(copied).equals(readFileSync(path.join(ortPkgDist, file)))).toBe(true);
      }
      // The .wasm is fetched on demand (#1220), never embedded.
      expect(existsSync(path.join(outDir, 'ort', 'ort-wasm-simd-threaded.jsep.wasm'))).toBe(false);
    });
  });

  it('reports a referenced URL that is not emitted', () => {
    withTempDir((srcDir) => {
      writeFileSync(path.join(srcDir, 'runtime.ts'), "import('/ort/ort.webgpu.bundle.min.mjs')");
      expect(missingOrtAssets(srcDir)).toEqual(['/ort/ort.webgpu.bundle.min.mjs']);
    });
  });

  it('collects references from runtime sources only, not from tests', () => {
    withTempDir((srcDir) => {
      mkdirSync(path.join(srcDir, 'lib'));
      mkdirSync(path.join(srcDir, '__tests__'));
      writeFileSync(path.join(srcDir, 'lib', 'runtime.ts'), "withBase('/ort/ort.all.bundle.min.mjs')");
      writeFileSync(path.join(srcDir, 'lib', 'runtime.test.ts'), "import('/ort/not-emitted.test.mjs')");
      writeFileSync(path.join(srcDir, '__tests__', 'helper.ts'), "import('/ort/also-not-emitted.mjs')");
      expect(referencedOrtUrls(srcDir)).toEqual(['/ort/ort.all.bundle.min.mjs']);
    });
  });

  it('leaves the output directory untouched when a file is absent from the package', () => {
    withTempDir((outDir) => {
      copyOrtAssets(outDir, path.join(outDir, 'no-such-package'));
      expect(existsSync(path.join(outDir, 'ort'))).toBe(false);
    });
  });
});
