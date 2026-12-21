import { describe, it, expect } from 'vitest';
import { attentionItems, isProblemCamera } from '../lib/dashboard-overview';

describe('attentionItems', () => {
  it('returns nothing when everything is healthy', () => {
    expect(attentionItems({ offline: 0, warning: 0, diskPercent: 40 })).toEqual([]);
  });

  it('flags offline cameras as danger and warnings as warning', () => {
    expect(attentionItems({ offline: 2, warning: 3, diskPercent: null })).toEqual([
      { kind: 'offline', severity: 'danger', count: 2 },
      { kind: 'warning', severity: 'warning', count: 3 },
    ]);
  });

  it('ignores disk usage below 85% and grades 85%+', () => {
    expect(attentionItems({ offline: 0, warning: 0, diskPercent: 84.9 })).toEqual([]);
    expect(attentionItems({ offline: 0, warning: 0, diskPercent: 90 })).toEqual([
      { kind: 'disk', severity: 'warning', count: 90 },
    ]);
    expect(attentionItems({ offline: 0, warning: 0, diskPercent: 96.4 })).toEqual([
      { kind: 'disk', severity: 'danger', count: 96 },
    ]);
  });
});

describe('isProblemCamera', () => {
  it.each(['recording', 'active', 'healthy', 'Recording'])('treats %s as healthy', (status) => {
    expect(isProblemCamera({ status, score: 95 })).toBe(false);
  });

  it.each(['error', 'reconnecting', 'stopped', 'unknown'])('treats %s as a problem', (status) => {
    expect(isProblemCamera({ status, score: 95 })).toBe(true);
  });

  it('treats a low health score as a problem even when the status looks fine', () => {
    expect(isProblemCamera({ status: 'recording', score: 42 })).toBe(true);
    expect(isProblemCamera({ status: 'recording', score: -1 })).toBe(false);
  });
});
