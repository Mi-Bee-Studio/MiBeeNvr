# MiBeeNvr SPA (Svelte 5 + Vite)

The web UI embedded into the NVR binary (`internal/ui/static` — built by
`make build` via `npm run build`).

## Commands

```bash
npm run dev      # vite dev server
npm run build    # production build (output consumed by the Go embed)
npm run test     # vitest run
npm run lint     # prettier --check + eslint
npm run check    # svelte-check --threshold error
```

Requires Node >= 24 (see `.nvmrc` at the repo root).

## Conventions

### Unified settings save pipeline

Settings panels register with `src/lib/settings/settings-form.svelte.ts`
(dirty predicate + save + reset). The shell (`src/routes/Settings.svelte`)
renders one sticky save bar for all panels and a navigation guard. When you
add a settings panel:

1. Register it with `settingsForm` (panel id must be unique).
2. Add a test that imports the panel **for real** and walks
   *edit field → dirty → save → assert the API payload*. Stub-only references
   (e.g. `vi.mock('.../Panel.svelte')` in shell tests) do not count as
   coverage — `src/__tests__/SettingsPanelCoverage.test.ts` enforces this per
   panel; a panel without a real test fails CI unless it is on that file's
   allowlist, and the allowlist may only shrink.

### Number inputs & Svelte 5 binding coercion (#1355)

`<input type="number" bind:value={x}>` makes Svelte coerce `x` to a
**number** (or `null` when the field is empty) on every keystroke — even if
`x` was initialized as a string. Calling string methods on it
(`x.trim()`, `x.startsWith(...)`) throws inside `$derived`/handlers and the
failure is **silent in the UI** (downstream rendering just stops, e.g. the
save bar never appears; no crash).

Rules:

- Initialize number-input state as `number | null` and compare numerically, or
- route the value through `String(x ?? '')` before any string comparison /
  string method (see `GeneralPanel.svelte` `portInputValue()` for the
  reference pattern).

Never initialize a number-bound field as a string and later treat it as a
string.

### Test stack notes

- jsdom reproduces Svelte runtime coercion faithfully — regression tests for
  binding/runtime issues do not need a browser.
- `SettingsShellSaveBar.test.ts` renders the settings shell with ONE real
  panel (GeneralPanel) to pin the shell-side save-bar wiring; shell tests stub
  the other panels on purpose to stay hermetic. Per-panel behavior lives in
  each panel's own test file.

## IDE

[VS Code](https://code.visualstudio.com/) +
[Svelte extension](https://marketplace.visualstudio.com/items?itemName=svelte.svelte-vscode).
