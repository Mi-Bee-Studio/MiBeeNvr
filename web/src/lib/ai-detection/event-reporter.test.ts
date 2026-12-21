import { describe, expect, it } from 'vitest';
import type { Detection } from './inference';
import { BrowserEventReporter, normalizeDetectionBBox } from './event-reporter';
import type { BrowserAIEventPayload } from '$lib/api/ai-events';

function det(label: string, confidence = 0.9, bbox: [number, number, number, number] = [10, 20, 30, 40]): Detection {
  return { label, confidence, classId: 0, bbox };
}

/** Reporter wired to a fake clock and an in-memory transport. */
function setup(options: Partial<ConstructorParameters<typeof BrowserEventReporter>[0]> = {}) {
  let now = 1_000_000;
  const posted: BrowserAIEventPayload[] = [];
  const reporter = new BrowserEventReporter({
    cameraId: 'cam-1',
    clientId: 'tab-1',
    now: () => now,
    post: async (p) => {
      posted.push(p);
    },
    ...options,
  });
  return { reporter, posted, advance: (ms: number) => (now += ms) };
}

describe('BrowserEventReporter', () => {
  it('posts one closed duration event after an appearance ends', () => {
    const { reporter, posted, advance } = setup();

    reporter.observe([det('person')], 100, 100); // hit 1
    expect(posted).toHaveLength(0);

    advance(500);
    reporter.observe([det('person', 0.95)], 100, 100); // hit 2 → eligible
    advance(500);
    reporter.observe([det('person', 0.8)], 100, 100); // hit 3

    advance(4500);
    reporter.observe([], 100, 100); // absence > endAfterMs → close

    expect(posted).toHaveLength(1);
    expect(posted[0].camera_id).toBe('cam-1');
    expect(posted[0].event_type).toBe('object_detected');
    expect(posted[0].class_name).toBe('person');
    expect(posted[0].confidence).toBe(0.95); // max over the appearance
    expect(posted[0].bbox).toEqual([0.1, 0.2, 0.3, 0.4]); // normalized
    expect(posted[0].started_at).toBe(new Date(1_000_000).toISOString());
    expect(posted[0].ended_at).toBe(new Date(1_001_000).toISOString()); // last seen
    expect(posted[0].client_id).toBe('tab-1');
  });

  it('drops one-frame flashes (minHits)', () => {
    const { reporter, posted, advance } = setup();
    reporter.observe([det('person')], 100, 100);
    advance(5000);
    reporter.observe([], 100, 100);
    expect(posted).toHaveLength(0);
    expect(reporter.pending).toBe(0);
  });

  it('ignores detections below the confidence floor', () => {
    const { reporter } = setup();
    reporter.observe([det('person', 0.2)], 100, 100);
    expect(reporter.pending).toBe(0);
  });

  it('splits continuously present objects at maxDurationMs', () => {
    const { reporter, posted, advance } = setup({ maxDurationMs: 1000 });
    reporter.observe([det('person')], 100, 100);
    advance(600);
    reporter.observe([det('person')], 100, 100);
    advance(600); // 1200ms since first seen → split
    reporter.observe([det('person')], 100, 100);

    expect(posted).toHaveLength(1);
    expect(posted[0].started_at).toBe(new Date(1_000_000).toISOString());
    expect(posted[0].ended_at).toBe(new Date(1_001_200).toISOString());
    // The ongoing appearance restarts as a fresh segment.
    expect(reporter.pending).toBe(1);
  });

  it('flush() posts in-flight appearances on unmount', () => {
    const { reporter, posted, advance } = setup();
    reporter.observe([det('car')], 100, 100);
    advance(500);
    reporter.observe([det('car')], 100, 100);
    reporter.flush();
    expect(posted).toHaveLength(1);
    expect(posted[0].class_name).toBe('car');
    expect(reporter.pending).toBe(0);
  });

  it('tracks classes independently', () => {
    const { reporter, advance } = setup();
    reporter.observe([det('person'), det('car')], 100, 100);
    advance(500);
    reporter.observe([det('person'), det('car')], 100, 100);
    expect(reporter.pending).toBe(2);
  });

  it('does not post after dispose', () => {
    const { reporter, posted, advance } = setup();
    reporter.observe([det('person')], 100, 100);
    advance(500);
    reporter.observe([det('person')], 100, 100);
    reporter.dispose();
    advance(1000);
    reporter.observe([det('person')], 100, 100);
    expect(posted).toHaveLength(1);
  });
});

describe('normalizeDetectionBBox', () => {
  it('normalizes and clamps against the frame size', () => {
    expect(normalizeDetectionBBox([10, 20, 30, 40], 100, 200)).toEqual([0.1, 0.1, 0.3, 0.2]);
    expect(normalizeDetectionBBox([-5, 20, 300, 400], 100, 200)).toEqual([0, 0.1, 1, 1]);
  });

  it('returns undefined when the frame size is unknown', () => {
    expect(normalizeDetectionBBox([1, 2, 3, 4], 0, 0)).toBeUndefined();
  });
});
