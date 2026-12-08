import { describe, it, expect } from 'vitest';
import { aiEventDurationSec } from './ai-events';

describe('aiEventDurationSec', () => {
  it('returns null for point events', () => {
    expect(aiEventDurationSec({ created_at: '2026-12-08T02:00:00Z' })).toBeNull();
  });

  it('returns the span in seconds for duration events', () => {
    expect(aiEventDurationSec({ created_at: '2026-12-08T02:00:00.125Z', ended_at: '2026-12-08T02:00:45.625Z' })).toBe(
      45.5,
    );
  });

  it('returns null when the end is not after the start or is unparsable', () => {
    expect(aiEventDurationSec({ created_at: '2026-12-08T02:00:00Z', ended_at: '2026-12-08T02:00:00Z' })).toBeNull();
    expect(aiEventDurationSec({ created_at: '2026-12-08T02:00:10Z', ended_at: '2026-12-08T02:00:00Z' })).toBeNull();
    expect(aiEventDurationSec({ created_at: '2026-12-08T02:00:00Z', ended_at: 'garbage' })).toBeNull();
  });
});
