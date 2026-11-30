import { describe, it, expect, beforeEach } from 'vitest';
import {
  GROUPS_COLLAPSED_KEY,
  collapseAllGroups,
  expandAllGroups,
  loadCollapsedGroups,
  saveCollapsedGroups,
  toggleCollapsedGroup,
} from '$lib/group-collapse';

describe('group collapse state', () => {
  beforeEach(() => localStorage.clear());

  it('loads an empty set when nothing is stored', () => {
    expect(loadCollapsedGroups()).toEqual(new Set());
  });

  it('loads a stored set and ignores corrupt values', () => {
    localStorage.setItem(GROUPS_COLLAPSED_KEY, JSON.stringify(['a', 'b', 3]));
    expect(loadCollapsedGroups()).toEqual(new Set(['a', 'b']));
    localStorage.setItem(GROUPS_COLLAPSED_KEY, '{not json');
    expect(loadCollapsedGroups()).toEqual(new Set());
    localStorage.setItem(GROUPS_COLLAPSED_KEY, '{"a":1}');
    expect(loadCollapsedGroups()).toEqual(new Set());
  });

  it('saves and reloads the set', () => {
    saveCollapsedGroups(new Set(['x']));
    expect(JSON.parse(localStorage.getItem(GROUPS_COLLAPSED_KEY)!)).toEqual(['x']);
    expect(loadCollapsedGroups()).toEqual(new Set(['x']));
  });

  it('toggles one group without mutating the input set', () => {
    const base = new Set(['a']);
    const added = toggleCollapsedGroup(base, 'b');
    expect(added).toEqual(new Set(['a', 'b']));
    expect(base).toEqual(new Set(['a']));
    const removed = toggleCollapsedGroup(added, 'a');
    expect(removed).toEqual(new Set(['b']));
  });

  it('collapses every named group but never the ungrouped bucket', () => {
    expect(collapseAllGroups(['a', '', 'b', 'a'])).toEqual(new Set(['a', 'b']));
  });

  it('expands all groups', () => {
    expect(expandAllGroups()).toEqual(new Set());
  });
});
