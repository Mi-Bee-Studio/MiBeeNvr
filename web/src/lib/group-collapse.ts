// Camera-group collapse state (user request 2026-11-30: "collapse all / expand
// all" buttons). Pure helpers so the set semantics and persistence rules are
// unit-testable; the Cameras page owns the Svelte state.

export const GROUPS_COLLAPSED_KEY = 'mibee_nvr_camera_groups_collapsed';

export function loadCollapsedGroups(): Set<string> {
  try {
    const raw = localStorage.getItem(GROUPS_COLLAPSED_KEY);
    const arr = raw ? JSON.parse(raw) : [];
    return Array.isArray(arr) ? new Set(arr.filter((x): x is string => typeof x === 'string')) : new Set();
  } catch {
    return new Set();
  }
}

export function saveCollapsedGroups(groups: Set<string>): void {
  try {
    localStorage.setItem(GROUPS_COLLAPSED_KEY, JSON.stringify([...groups]));
  } catch (e) {
    console.warn('Failed to persist collapsed camera groups:', e);
  }
}

export function toggleCollapsedGroup(current: Set<string>, name: string): Set<string> {
  const next = new Set(current);
  if (next.has(name)) next.delete(name);
  else next.add(name);
  return next;
}

/** Collapse every NAMED group; the ungrouped bucket ('') is never collapsed. */
export function collapseAllGroups(names: Iterable<string>): Set<string> {
  const next = new Set<string>();
  for (const name of names) {
    if (name) next.add(name);
  }
  return next;
}

export function expandAllGroups(): Set<string> {
  return new Set();
}

/**
 * True when every NAMED group is collapsed (the ungrouped bucket is ignored,
 * and a deployment without named groups is never "all collapsed"). Drives the
 * single collapse/expand toggle button.
 */
export function areAllGroupsCollapsed(names: Iterable<string>, collapsed: Set<string>): boolean {
  let any = false;
  for (const name of names) {
    if (!name) continue;
    any = true;
    if (!collapsed.has(name)) return false;
  }
  return any;
}
