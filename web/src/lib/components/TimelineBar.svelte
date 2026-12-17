<script lang="ts">
  /**
   * TimelineBar — DVR-style timeline for browsing a camera's recordings.
   *
   * Auto-scales to the actual span of recordings (not fixed 24h) so that
   * segments are always wide enough to see and click. If recordings span
   * only 5 minutes, the timeline shows those 5 minutes; if they span the
   * whole day, it shows 24h.
   *
   * Each recording segment is drawn as a colored block proportional to its
   * duration. Clicking/dragging seeks to that wall-clock moment:
   *   - Hit a segment → onSeek(recordingId, offsetSecondsWithinSegment)
   *   - Hit a gap (no recording) → snap to nearest segment edge + warn
   */
  import { getRecordingsTimeline, type Recording, type RecordingTimelineSegment } from '$lib/api';
  import { listAIEvents, aiEventDurationSec, type AIEvent } from '$lib/api/ai-events';
  import { t } from '$lib/i18n';
  import { formatDate, parseServerDate } from '$lib/format';
  import { findSegmentAt, formatLength as formatLengthUtil, type TimelineSegment } from '$lib/timeline-utils';
  import { effectiveMotion } from '$lib/motion';
  import { clusterSpans, eventColor, eventRank, pxToSpan, EVENT_MERGE_PX } from '$lib/timeline-events';
  import { heatPref } from '$lib/heat-preference.svelte';
  import TimelineZoomControls from './TimelineZoomControls.svelte';
  import { panView, pickTickStep, tickValues, wheelZoomFactor, zoomView, type TimeView } from '$lib/timeline-zoom';

  let {
    cameraId,
    date,
    currentRecording,
    currentVideoTime = 0,
    onseek,
    showEvents = false,
    clipSelectMode = false,
    clipSelection = null,
    onclipselect = undefined,
  }: {
    cameraId: string;
    date: string; // YYYY-MM-DD
    currentRecording: Recording | null;
    currentVideoTime?: number;
    onseek: (recordingId: string, offsetSeconds: number) => void;
    showEvents?: boolean;
    /** Clip mode (#1290): drag selects a wall-clock range instead of seeking. */
    clipSelectMode?: boolean;
    clipSelection?: { startMs: number; endMs: number } | null;
    onclipselect?: (startMs: number, endMs: number) => void;
  } = $props();

  // Each segment carries the lightweight RecordingTimelineSegment projection
  // (7 fields) from /api/recordings/timeline — issue #115. The old path used
  // /api/recordings with limit=10000, but the backend clamped that to 500 full
  // rows, silently dropping the afternoon on fragmented cameras. The lightweight
  // endpoint caps at 10k and the rows are ~10x smaller.
  let segments = $state<Array<{ rec: RecordingTimelineSegment; startSec: number; endSec: number }>>([]);
  let aiEvents = $state<AIEvent[]>([]);
  let loading = $state(false);
  let error = $state('');
  let hoverInfo = $state<{ x: number; label: string } | null>(null);
  let snapNotice = $state('');

  // Split segments into regular recordings vs timelapse for dual-track display
  const regularSegments = $derived(segments.filter((s) => s.rec.format !== 'timelapse'));
  const timelapseSegments = $derived(segments.filter((s) => s.rec.format === 'timelapse'));
  const hasTimelapse = $derived(timelapseSegments.length > 0);

  // Compute gaps between consecutive segments (>30s = frame drop / 断帧)
  interface Gap {
    startSec: number;
    endSec: number;
    duration: number;
  }
  const gaps = $derived.by(() => {
    const result: Gap[] = [];
    const segs = [...regularSegments, ...timelapseSegments].sort((a, b) => a.startSec - b.startSec);
    for (let i = 1; i < segs.length; i++) {
      const gapDur = (segs[i].startSec - segs[i - 1].endSec) / 1000;
      if (gapDur >= 30) {
        result.push({
          startSec: segs[i - 1].endSec,
          endSec: segs[i].startSec,
          duration: gapDur,
        });
      }
    }
    return result;
  });

  // Format → color class (only used for formats that never get motion analysis;
  // video segments are filled by their heat color below)
  const formatColor: Record<string, string> = {
    mjpeg: '#f97316', // orange
  };

  // Heat coloring (#435): video segments are filled by their motion score
  // (green = calm → red = busy) — identical to DayTimeline and the former
  // standalone activity strip, so every day-axis in the app reads the same.
  // The codec of a segment stays available in its tooltip and in the player
  // header; only the h264-vs-h265 at-a-glance distinction is given up.
  const UNANALYZED_COLOR = 'rgba(96, 165, 250, 0.55)';
  // Heat off (default, shared with DayTimeline's toggle): neutral coverage;
  // the AI event lane carries the color.
  const NEUTRAL_COLOR = '#94a3b8'; // slate-400

  function heatColor(score: number): string {
    const hue = Math.max(0, Math.round(120 - Math.min(1, Math.max(0, score)) * 120));
    return `hsl(${hue} 65% 42%)`;
  }

  function isVideoFormat(fmt?: string): boolean {
    return fmt === 'h264' || fmt === 'h265' || fmt === 'timelapse';
  }

  function segmentFill(rec: RecordingTimelineSegment): string {
    if (isVideoFormat(rec.format)) {
      if (!heatPref.on) return NEUTRAL_COLOR;
      const eff = effectiveMotion(rec);
      return eff !== null ? heatColor(eff) : UNANALYZED_COLOR;
    }
    return formatColor[rec.format] || '#6b7280';
  }

  function segmentScoreLabel(rec: RecordingTimelineSegment): string {
    if (!isVideoFormat(rec.format)) return '';
    const eff = effectiveMotion(rec);
    if (eff === null) return ` · ${t('timeline.score')}: ${t('timeline.unanalyzed')}`;
    const conf = rec.motion_confidence ?? -1;
    // #634: flag low-confidence (bitrate-starved) segments in the tooltip.
    const lowConf = conf >= 0 && conf < 0.5 ? ' ⚠' : '';
    return ` · ${t('timeline.score')}: ${eff.toFixed(2)}${lowConf}`;
  }

  // Current recording's activity badge (moved from the standalone activity strip).
  // Independent of the heat toggle: the score is recording metadata (it drives
  // filtering and the list badges), not a coloring choice.
  const currentScore = $derived.by(() => {
    if (!currentRecording || !isVideoFormat(currentRecording.format)) return null;
    return effectiveMotion(currentRecording);
  });
  const hasUnanalyzed = $derived(
    heatPref.on &&
    segments.some((s) => isVideoFormat(s.rec.format) && (s.rec.motion_score ?? -1) < 0),
  );

  // --- Dynamic time window (auto-scale to actual recordings) ---

  /** Start of the visible window in epoch-ms */
  let windowStartMs = $state(0);
  /** End of the visible window in epoch-ms */
  let windowEndMs = $state(0);
  /** Span of the visible window in seconds */
  const windowSpanSec = $derived(Math.max(1, (windowEndMs - windowStartMs) / 1000));

  // --- Zoom / pan ---
  // windowStartMs/windowEndMs is the visible window. `fitView` is the
  // auto-scaled window computed on load (reset target); zooming out is allowed
  // up to the whole calendar day (or the fit window, if wider).
  let fitView = $state<TimeView>({ start: 0, end: 0 });
  let dayStartMsState = $state(0);
  const zoomBounds = $derived<TimeView>({
    start: Math.min(fitView.start, dayStartMsState),
    end: Math.max(fitView.end, dayStartMsState + 86_400_000),
  });
  const MIN_VIEW_MS = 30_000;
  const view = $derived<TimeView>({ start: windowStartMs, end: windowEndMs });
  function setView(v: TimeView) {
    windowStartMs = v.start;
    windowEndMs = v.end;
  }
  const zoomPresets = [
    { label: '24h', span: 0 },
    { label: '1h', span: 3_600_000 },
    { label: '15m', span: 900_000 },
    { label: '5m', span: 300_000 },
    { label: '1m', span: 60_000 },
  ];

  let wrapperEl: HTMLElement | null = $state(null);

  function trackRect(): DOMRect | null {
    const el = document.getElementById('timeline-bar-track') || document.getElementById('timeline-bar-track-tl');
    return el ? el.getBoundingClientRect() : null;
  }

  $effect(() => {
    const el = wrapperEl;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      const rect = trackRect();
      if (!rect || rect.width <= 0) return;
      const span = windowEndMs - windowStartMs;
      const fullyOut = span >= zoomBounds.end - zoomBounds.start - 1;
      const horizontal = e.shiftKey || Math.abs(e.deltaX) > Math.abs(e.deltaY);
      if (horizontal) {
        if (fullyOut) return;
        e.preventDefault();
        const d = e.shiftKey && e.deltaX === 0 ? e.deltaY : e.deltaX;
        setView(panView(view, (d / rect.width) * span, zoomBounds));
        return;
      }
      const factor = wheelZoomFactor(e);
      // Plain vertical wheel keeps the page scrolling; zoom needs Ctrl/⌘+wheel
      // (trackpad pinch also arrives as ctrl+wheel and keeps working).
      if (!e.ctrlKey && !e.metaKey) return;
      if (factor > 1 && fullyOut) return; // let the page scroll
      e.preventDefault();
      const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
      setView(zoomView(view, windowStartMs + ratio * span, factor, zoomBounds, MIN_VIEW_MS));
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  });

  // Middle-button or Shift+drag pans the window. userPanAt timestamps the last
  // manual pan so the auto page-forward below holds off for a short grace
  // period instead of fighting the user for the window.
  let userPanAt = 0;
  function isPanGesture(e: MouseEvent): boolean {
    return e.button === 1 || (e.button === 0 && e.shiftKey);
  }
  function startPan(e: MouseEvent) {
    const rect = trackRect();
    if (!rect) return;
    e.preventDefault();
    const x0 = e.clientX;
    const v0 = view;
    const move = (ev: MouseEvent) => {
      userPanAt = Date.now();
      setView(panView(v0, (-(ev.clientX - x0) / rect.width) * (v0.end - v0.start), zoomBounds));
    };
    const up = () => {
      window.removeEventListener('mousemove', move);
      window.removeEventListener('mouseup', up);
    };
    window.addEventListener('mousemove', move);
    window.addEventListener('mouseup', up);
  }
  function panByKey(e: KeyboardEvent) {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    const rect = trackRect();
    if (!rect || rect.width <= 0) return;
    const span = windowEndMs - windowStartMs;
    if (span <= 0 || span >= zoomBounds.end - zoomBounds.start - 1) return;
    e.preventDefault();
    const step = span * (e.shiftKey ? 0.01 : 0.1);
    setView(panView(view, e.key === 'ArrowRight' ? step : -step, zoomBounds));
  }

  // Current playback position in epoch-ms
  const currentEpochMs = $derived.by(() => {
    if (!currentRecording || !currentRecording.started_at) return null;
    const startedMs = Date.parse(currentRecording.started_at);
    if (isNaN(startedMs)) return null;
    return startedMs + currentVideoTime * 1000;
  });

  // Cursor position as percentage of visible window (0-100), or null if outside
  const cursorPct = $derived.by(() => {
    if (currentEpochMs == null || windowSpanSec <= 0) return null;
    const offsetSec = (currentEpochMs - windowStartMs) / 1000;
    if (offsetSec < 0 || offsetSec > windowSpanSec) return null;
    return (offsetSec / windowSpanSec) * 100;
  });

  // The 10px cursor head would be clipped by the track's overflow-x: clip at
  // the very edges, so it renders at a slightly pulled-in position while the
  // line stays exact.
  const cursorHeadPct = $derived(cursorPct == null ? null : Math.min(99.4, Math.max(0.6, cursorPct)));

  // While zoomed, keep the playhead in view as playback runs past the right
  // edge (page forward). A cursor far outside the window means the user panned
  // away or jumped elsewhere — leave the window alone then; a recent manual
  // pan gets a short grace period so the page-forward does not snap back.
  $effect(() => {
    const ms = currentEpochMs;
    if (ms == null || dragging) return;
    if (Date.now() - userPanAt < 5000) return;
    const span = windowEndMs - windowStartMs;
    if (span <= 0 || span >= zoomBounds.end - zoomBounds.start - 1) return;
    if (ms > windowEndMs && ms < windowEndMs + span * 0.25) {
      setView(panView(view, ms - windowStartMs - span * 0.1, zoomBounds));
    }
  });

  // Load segments for the camera + date. Idempotence guard: Svelte 5 props
  // are mutable sources — the parent template re-assigns them on EVERY
  // parent render (even with equal values, e.g. while `currentVideoTime`
  // updates per frame), which re-runs this effect ~13×/s during seamless
  // chaining and rebuilds the whole bar (a visible strobe). Only reload
  // when the load key actually changed.
  let loadedKey = '';
  $effect(() => {
    const cid = cameraId;
    const d = date;
    if (!cid || !d) return;
    const key = cid + '|' + d + '|' + (showEvents ? 1 : 0);
    if (key === loadedKey) return;
    loadedKey = key;
    void loadSegments(cid, d);
    if (showEvents) void loadAIEvents(cid, d);
  });

  async function loadAIEvents(cid: string, d: string) {
    try {
      const [y, m, dd] = d.split('-').map(Number);
      // Local-midnight range: a "day" is the user's calendar day, so recordings
      // from local 00:00–08:00 (UTC previous-day 16:00–24:00) are included.
      const startISO = new Date(y, m - 1, dd, 0, 0, 0).toISOString();
      const endISO = new Date(y, m - 1, dd, 23, 59, 59).toISOString();
      // High-frequency detection (e.g. person every second) can produce thousands
      // of events/day. asc + a low cap would silently drop evening event markers.
      const resp = await listAIEvents({ camera_id: cid, start: startISO, end: endISO, asc: true, limit: 2000 });
      aiEvents = resp.events || [];
    } catch {
      aiEvents = []; // silent fail — events are an overlay, not critical
    }
  }

  async function loadSegments(cid: string, d: string) {
    loading = true;
    error = '';
    snapNotice = '';
    try {
      const [y, m, dd] = d.split('-').map(Number);
      // Local-midnight range (see loadAIEvents comment).
      const startISO = new Date(y, m - 1, dd, 0, 0, 0).toISOString();
      const endISO = new Date(y, m - 1, dd, 23, 59, 59).toISOString();
      // Lightweight timeline endpoint (issue #115): the old /api/recordings call
      // with limit=10000 was silently clamped to 500 full rows by the backend,
      // dropping the afternoon on fragmented cameras. This endpoint caps at 10k
      // 7-column rows and ships ~10x less data per day.
      const resp = await getRecordingsTimeline({
        camera_id: cid,
        start: startISO,
        end: endISO,
      });

      const dayStartMs = new Date(y, m - 1, dd).getTime();
      dayStartMsState = dayStartMs;

      segments = resp.segments
        .map((rec) => {
          const sMs = Date.parse(rec.started_at);
          const eMs = rec.ended_at ? Date.parse(rec.ended_at) : sMs + rec.duration * 1000;
          if (isNaN(sMs) || isNaN(eMs)) return null;
          return {
            rec,
            // Store as epoch-ms for dynamic windowing
            startSec: sMs,
            endSec: eMs,
          };
        })
        .filter((x): x is { rec: RecordingTimelineSegment; startSec: number; endSec: number } => x !== null);

      // --- Auto-compute visible window ---
      if (segments.length > 0) {
        const earliest = segments[0].startSec;
        const latest = segments[segments.length - 1].endSec;
        const span = latest - earliest;
        // Add 10% padding on each side (min 30s, max 1h)
        const padMs = Math.max(30_000, Math.min(3_600_000, span * 0.1));
        windowStartMs = earliest - padMs;
        windowEndMs = latest + padMs;
        fitView = { start: windowStartMs, end: windowEndMs };
      } else {
        // No recordings — show 1h window around current recording
        const center = currentRecording ? Date.parse(currentRecording.started_at) : dayStartMs;
        windowStartMs = center - 1800_000;
        windowEndMs = center + 1800_000;
        fitView = { start: windowStartMs, end: windowEndMs };
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load timeline';
      segments = [];
    } finally {
      loading = false;
    }
  }

  // Total recorded duration
  const totalRecordedSec = $derived(
    segments.reduce((sum, s) => sum + (s.endSec - s.startSec) / 1000, 0),
  );

  // Find segment containing targetMs (epoch-ms), or nearest
  function findSegment(targetMs: number): { seg: TimelineSegment | null; offset: number; snapped: boolean } {
    if (segments.length === 0) return { seg: null, offset: 0, snapped: false };

    const tls: TimelineSegment[] = segments.map((s) => ({
      id: s.rec.id,
      startSec: s.startSec / 1000, // convert to seconds for findSegmentAt
      endSec: s.endSec / 1000,
    }));
    const targetSec = targetMs / 1000;
    return findSegmentAt(tls, targetSec);
  }

  // Convert a click X position to epoch-ms
  function clickXtoMs(clientX: number, rect: DOMRect): number {
    const pct = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    return windowStartMs + pct * (windowEndMs - windowStartMs);
  }

  // Format epoch-ms as HH:MM:SS for the current display
  function msToLabel(ms: number): string {
    const d = new Date(ms);
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    const ss = String(d.getSeconds()).padStart(2, '0');
    return `${hh}:${mm}:${ss}`;
  }

  function handleClick(e: MouseEvent) {
    const target = e.currentTarget as HTMLElement;
    const rect = target.getBoundingClientRect();
    const targetMs = clickXtoMs(e.clientX, rect);

    const { seg, offset, snapped } = findSegment(targetMs);
    if (!seg) {
      snapNotice = t('timeline.noRecordings');
      return;
    }
    if (snapped) {
      snapNotice = t('timeline.snappedToNearest');
    } else {
      snapNotice = '';
    }
    onseek(seg.id, offset);
  }

  function handleMouseMove(e: MouseEvent) {
    const target = e.currentTarget as HTMLElement;
    const rect = target.getBoundingClientRect();
    const targetMs = clickXtoMs(e.clientX, rect);
    hoverInfo = { x: e.clientX - rect.left, label: msToLabel(targetMs) };
  }

  function handleMouseLeave() {
    hoverInfo = null;
  }

  // Drag state
  let dragging = $state(false);
  let selectAnchorMs = $state<number | null>(null);

  function selectionPct(ms: number): number {
    const span = windowEndMs - windowStartMs;
    if (span <= 0) return 0;
    return Math.max(0, Math.min(100, ((ms - windowStartMs) / span) * 100));
  }

  // Clip selection must land on actual recordings: map the pointer onto the
  // segment under it and derive the wall time from that recording, so a click
  // in a gap cannot produce a range that matches nothing (#1290 M5).
  function clipMsAt(clientX: number, clientY: number): number | null {
    // Resolve the segment element under the pointer directly: its dataset
    // carries the true recording span, so gaps can never yield a selection.
    const el = document.elementFromPoint(clientX, clientY)?.closest('.timeline-segment') as HTMLElement | null;
    if (!el) return null;
    const startMs = Number(el.dataset.startMs);
    const endMs = Number(el.dataset.endMs);
    if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= startMs) return null;
    const rect = el.getBoundingClientRect();
    const ratio = rect.width > 0 ? Math.max(0, Math.min(1, (clientX - rect.left) / rect.width)) : 0;
    return Math.round(startMs + ratio * (endMs - startMs));
  }

  function handleMouseDown(e: MouseEvent) {
    if (isPanGesture(e)) {
      startPan(e);
      return;
    }
    if (e.button !== 0) return;
    if (clipSelectMode) {
      const ms = clipMsAt(e.clientX, e.clientY);
      if (ms == null) {
        selectAnchorMs = null;
        return;
      }
      selectAnchorMs = ms;
      onclipselect?.(ms, ms);
      return;
    }
    dragging = true;
    handleClick(e);
  }
  function handleWindowMouseMove(e: MouseEvent) {
    if (clipSelectMode) {
      if (selectAnchorMs == null) return;
      const ms = clipMsAt(e.clientX, e.clientY);
      if (ms == null) return;
      onclipselect?.(Math.min(selectAnchorMs, ms), Math.max(selectAnchorMs, ms));
      return;
    }
    if (!dragging) return;
    const bar = document.getElementById('timeline-bar-track') || document.getElementById('timeline-bar-track-tl');
    if (!bar) return;
    const rect = bar.getBoundingClientRect();
    const targetMs = clickXtoMs(e.clientX, rect);
    const { seg, offset } = findSegment(targetMs);
    if (seg) {
      onseek(seg.id, offset);
      snapNotice = '';
    }
  }
  function handleWindowMouseUp() {
    if (clipSelectMode) selectAnchorMs = null;
    dragging = false;
  }

  $effect(() => {
    if (!clipSelectMode) return;
    window.addEventListener('mousemove', handleWindowMouseMove);
    window.addEventListener('mouseup', handleWindowMouseUp);
    return () => {
      window.removeEventListener('mousemove', handleWindowMouseMove);
      window.removeEventListener('mouseup', handleWindowMouseUp);
    };
  });

  $effect(() => {
    if (!dragging) return;
    window.addEventListener('mousemove', handleWindowMouseMove);
    window.addEventListener('mouseup', handleWindowMouseUp);
    return () => {
      window.removeEventListener('mousemove', handleWindowMouseMove);
      window.removeEventListener('mouseup', handleWindowMouseUp);
    };
  });

  // Tick marks — adaptive to the visible window, aligned to local midnight.
  const tickStep = $derived(pickTickStep(windowSpanSec, 8));
  const ticks = $derived.by(() => {
    if (!(windowEndMs > windowStartMs)) return [];
    const origin = dayStartMsState || new Date(windowStartMs).setHours(0, 0, 0, 0);
    return tickValues(view, tickStep, 1000, origin).map((ms) => {
      const label = msToLabel(ms);
      return {
        pct: ((ms - windowStartMs) / (windowEndMs - windowStartMs)) * 100,
        label: tickStep < 60 ? label : label.slice(0, 5),
      };
    });
  });

  function msToPct(ms: number): number {
    return ((ms - windowStartMs) / (windowEndMs - windowStartMs)) * 100;
  }

  // AI event lane: merge events closer than EVENT_MERGE_PX on screen at the
  // current zoom (same rule as DayTimeline), so a busy hour reads as a few
  // blocks and zooming in splits them back into single events.
  let trackPx = $state(0);
  $effect(() => {
    const el = wrapperEl;
    if (!el) return;
    trackPx = el.clientWidth;
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => (trackPx = el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  });
  const eventBlocks = $derived.by(() => {
    if (!showEvents || aiEvents.length === 0) return [];
    const spans = aiEvents
      .map((e) => {
        const ms = parseServerDate(e.created_at).getTime();
        return { start: ms, end: ms + (aiEventDurationSec(e) ?? 0) * 1000, item: e };
      })
      .filter((x) => Number.isFinite(x.start));
    const gap = pxToSpan(EVENT_MERGE_PX, windowEndMs - windowStartMs, trackPx || 1000);
    return clusterSpans(spans, gap, eventRank).filter((c) => c.end >= windowStartMs && c.start <= windowEndMs);
  });

  function eventBlockTitle(c: (typeof eventBlocks)[number]): string {
    const range = c.end > c.start ? `${msToLabel(c.start)} – ${msToLabel(c.end)}` : msToLabel(c.start);
    if (c.count > 1) {
      return `${range} · ${t('timeline.eventCluster', { count: c.count, total: formatLength(Math.round(c.covered / 1000)) })}`;
    }
    const e = c.first;
    const dur = aiEventDurationSec(e);
    return `${range} · ${e.class_name || e.event_type}${dur !== null ? ' · ' + formatLength(dur) : ''}`;
  }

  function formatLength(sec: number): string {
    return formatLengthUtil(sec);
  }

  // Window label (human-readable span)
  const windowLabel = $derived.by(() => {
    const start = msToLabel(windowStartMs);
    const end = msToLabel(windowEndMs);
    const span = windowSpanSec;
    if (span < 3600) return `${start} – ${end} (${formatLength(span)})`;
    return `${start} – ${end}`;
  });
</script>

<div class="timeline-container">
  <div class="timeline-header">
    <span class="timeline-title">{t('timeline.title')}</span>
    <div class="timeline-meta">
      <span class="timeline-summary">
        {#if loading}
          {t('timeline.loading')}
        {:else if error}
          <span class="th-color-danger">{error}</span>
        {:else}
          {segments.length} {t('timeline.segments')} · {formatLength(totalRecordedSec)}{#if gaps.length > 0} · <span class="th-color-danger">⚠ {gaps.length} {t('timeline.frameDrops', { default: '断帧' })}</span>{/if} · {windowLabel}
        {/if}
      </span>
      {#if currentScore != null}
        <span
          class="score-badge"
          style="background: {heatColor(currentScore)}"
          title={t('timeline.score')}
        >
          {currentScore.toFixed(2)}
        </span>
        {#if currentRecording?.activity_flags}
          <span class="flags-label">{currentRecording.activity_flags}</span>
        {/if}
      {/if}
    </div>
  </div>

  {#if !loading && !error}
    <TimelineZoomControls
      {view}
      bounds={zoomBounds}
      presets={zoomPresets}
      minSpan={MIN_VIEW_MS}
      anchor={currentEpochMs}
      onchange={setView}
    />
    <div class="timeline-track-wrapper" bind:this={wrapperEl}>
      <!-- Hour/time labels -->
      <div class="hour-labels" role="presentation" ondblclick={() => setView({ ...fitView })}>
        {#each ticks as tick (tick.pct)}
          <span class="hour-label" style="left: {tick.pct}%; transform: translateX({tick.pct < 3 ? '0' : tick.pct > 97 ? '-100%' : '-50%'})">
            {tick.label}
          </span>
        {/each}
      </div>

      <!-- Regular recordings track -->
      {#if regularSegments.length > 0 || !hasTimelapse}
        {#if hasTimelapse}
          <div class="track-label">{t('timeline.recordings')}</div>
        {/if}
        <div
          id="timeline-bar-track"
          class="timeline-track"
          role="slider"
          aria-label={t('timeline.title')}
          tabindex="0"
          onmousedown={handleMouseDown}
          onmousemove={handleMouseMove}
          onmouseleave={handleMouseLeave}
          onkeydown={panByKey}
        >
          {#if clipSelection}
            <div
              class="absolute inset-y-0 bg-accent/30 pointer-events-none"
              style="left: {selectionPct(clipSelection.startMs)}%; width: {Math.max(0, selectionPct(clipSelection.endMs) - selectionPct(clipSelection.startMs))}%"
            ></div>
          {/if}
          <!-- Recording segments -->
          {#each regularSegments as seg (seg.rec.id)}
            <div
              class="timeline-segment"
              data-rec-id={seg.rec.id}
              data-start-ms={seg.startSec}
              data-end-ms={seg.endSec}
              style="left: {msToPct(seg.startSec)}%; width: {Math.max(0.5, msToPct(seg.endSec) - msToPct(seg.startSec))}%; background: {segmentFill(seg.rec)};"
              title="{formatDate(seg.rec.started_at)} · {seg.rec.format} · {formatLength((seg.endSec - seg.startSec) / 1000)}{segmentScoreLabel(seg.rec)}"
            ></div>
          {/each}

          <!-- Gap markers (断帧 / frame drops) -->
          {#each gaps as gap, i}
            <div
              class="timeline-gap"
              style="left: {msToPct(gap.startSec)}%; width: {Math.max(0.3, msToPct(gap.endSec) - msToPct(gap.startSec))}%;"
              title="⚠ {t('timeline.frameDrop', { default: '断帧' })} · {formatLength(gap.duration)}"
            ></div>
          {/each}

          <!-- AI event lane (merged blocks along the bottom edge) -->
          {#each eventBlocks as c (c.first.id)}
            <div
              class="timeline-event-block"
              style="left: {msToPct(c.start)}%; width: {msToPct(c.end) - msToPct(c.start)}%; background-color: {eventColor(c.top)};"
              title={eventBlockTitle(c)}
            ></div>
          {/each}

          <!-- Current playback cursor (only on this track if not timelapse) -->
          {#if cursorPct != null && (!currentRecording || currentRecording.format !== 'timelapse')}
            <div class="timeline-cursor" style="left: {cursorPct}%;">
              <div class="timeline-cursor-line"></div>
            </div>
            <div class="timeline-cursor-head" style="left: {cursorHeadPct}%;"></div>
          {/if}

          <!-- Hover indicator -->
          {#if hoverInfo}
            <div class="timeline-hover" style="left: {hoverInfo.x}px;">
              <div class="timeline-hover-label">{hoverInfo.label}</div>
            </div>
          {/if}
        </div>
      {/if}

      <!-- Timelapse track (parallel) -->
      {#if hasTimelapse}
        <div class="track-label">{t('timeline.timelapse')}</div>
        <div
          id="timeline-bar-track-tl"
          class="timeline-track timeline-track-tl"
          role="slider"
          aria-label={t('timeline.timelapse')}
          tabindex="0"
          onmousedown={handleMouseDown}
          onmousemove={handleMouseMove}
          onmouseleave={handleMouseLeave}
          onkeydown={panByKey}
        >
          <!-- Timelapse segments -->
          {#each timelapseSegments as seg (seg.rec.id)}
            <div
              class="timeline-segment"
              style="left: {msToPct(seg.startSec)}%; width: {Math.max(0.5, msToPct(seg.endSec) - msToPct(seg.startSec))}%; background: {segmentFill(seg.rec)};"
              title="{formatDate(seg.rec.started_at)} · timelapse · {formatLength((seg.endSec - seg.startSec) / 1000)}{segmentScoreLabel(seg.rec)}"
            ></div>
          {/each}

          <!-- Current playback cursor (only on this track if timelapse) -->
          {#if cursorPct != null && currentRecording?.format === 'timelapse'}
            <div class="timeline-cursor" style="left: {cursorPct}%;">
              <div class="timeline-cursor-line"></div>
            </div>
            <div class="timeline-cursor-head" style="left: {cursorHeadPct}%;"></div>
          {/if}
        </div>
      {/if}
    </div>

    {#if snapNotice}
      <div class="timeline-notice">⚠️ {snapNotice}</div>
    {/if}

    <!-- Legend -->
    <div class="timeline-legend">
      {#if heatPref.on}
        <span class="legend-item">
          {t('timeline.heatCalm')}
          <span class="legend-gradient"></span>
          {t('timeline.heatBusy')}
        </span>
      {:else}
        <span class="legend-item">
          <span class="legend-dot" style="background: {NEUTRAL_COLOR};"></span>
          {t('timeline.recordings')}
        </span>
      {/if}
      {#if eventBlocks.length > 0}
        <span class="legend-item">
          <span class="legend-dot" style="background: {eventColor({ class_name: 'person' })};"></span>
          {t('library.legendEventPerson')}
        </span>
        <span class="legend-item">
          <span class="legend-dot" style="background: {eventColor({ event_type: 'motion' })};"></span>
          {t('library.legendEventMotion')}
        </span>
      {/if}
      {#if hasUnanalyzed}
        <span class="legend-item">
          <span class="legend-dot" style="background: {UNANALYZED_COLOR};"></span>
          {t('timeline.unanalyzed')}
        </span>
      {/if}
      {#if segments.some((s) => s.rec.format === 'mjpeg')}
        <span class="legend-item">
          <span class="legend-dot" style="background: {formatColor.mjpeg};"></span>
          MJPEG
        </span>
      {/if}
    </div>
  {/if}
</div>

<style>
  .timeline-container {
    padding: 0.75rem 1rem;
    border-top: 1px solid var(--border, #e5e7eb);
    user-select: none;
  }
  .timeline-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 0.5rem;
    flex-wrap: wrap;
    gap: 0.25rem;
  }
  .timeline-title {
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--text-muted, #6b7280);
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }
  .timeline-summary {
    font-size: 0.7rem;
    color: var(--text-muted, #9ca3af);
    font-variant-numeric: tabular-nums;
  }
  .timeline-meta {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    flex-wrap: wrap;
  }
  .score-badge {
    font-size: 0.65rem;
    font-weight: 600;
    color: #fff;
    padding: 0 0.4rem;
    border-radius: 9999px;
    font-variant-numeric: tabular-nums;
  }
  .flags-label {
    font-size: 0.65rem;
    color: var(--text-muted, #9ca3af);
  }
  .timeline-track-wrapper {
    position: relative;
    padding-top: 1.25rem;
  }
  .track-label {
    font-size: 0.6rem;
    color: var(--text-muted, #9ca3af);
    text-transform: uppercase;
    letter-spacing: 0.05em;
    margin-top: 0.5rem;
    margin-bottom: 0.15rem;
    padding-left: 0.25rem;
  }
  .hour-labels {
    position: relative;
    overflow-x: clip;
    height: 1rem;
    margin-bottom: 0.25rem;
  }
  .hour-label {
    position: absolute;
    transform: translateX(-50%);
    font-size: 0.65rem;
    color: var(--text-muted, #9ca3af);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .timeline-track {
    position: relative;
    overflow-x: clip;
    height: 2.5rem;
    background: var(--bg-tertiary, #f3f4f6);
    border-radius: 0.375rem;
    cursor: pointer;
    margin-bottom: 0.25rem;
  }
  .timeline-segment {
    position: absolute;
    top: 2px;
    bottom: 2px;
    border-radius: 2px;
    min-width: 3px;
    opacity: 0.85;
    transition: opacity 0.15s;
  }
  .timeline-segment:hover {
    opacity: 1;
  }
  .timeline-gap {
    position: absolute;
    top: 2px;
    bottom: 2px;
    min-width: 2px;
    background: repeating-linear-gradient(
      45deg,
      rgba(239, 68, 68, 0.25),
      rgba(239, 68, 68, 0.25) 3px,
      rgba(239, 68, 68, 0.08) 3px,
      rgba(239, 68, 68, 0.08) 6px
    );
    border-left: 1px dashed rgba(239, 68, 68, 0.5);
    border-right: 1px dashed rgba(239, 68, 68, 0.5);
    z-index: 5;
    pointer-events: auto;
    cursor: help;
  }
  .timeline-event-block {
    position: absolute;
    bottom: 2px;
    height: 35%;
    min-width: 3px;
    border-radius: 2px;
    opacity: 0.92;
    z-index: 8;
    pointer-events: auto;
    cursor: pointer;
    transition: filter 0.15s;
  }
  .timeline-event-block:hover {
    filter: brightness(1.15);
  }
  .timeline-cursor {
    position: absolute;
    top: -4px;
    bottom: -4px;
    pointer-events: none;
    z-index: 10;
  }
  .timeline-cursor-line {
    position: absolute;
    top: 0;
    bottom: 0;
    left: -1px;
    width: 2px;
    background: #ef4444;
  }
  .timeline-cursor-head {
    position: absolute;
    top: -6px;
    transform: translateX(-50%);
    width: 10px;
    height: 10px;
    background: #ef4444;
    border-radius: 50%;
    border: 2px solid white;
    box-shadow: 0 1px 3px rgba(0,0,0,0.3);
  }
  .timeline-hover {
    position: absolute;
    top: 0;
    bottom: 0;
    pointer-events: none;
    z-index: 5;
  }
  .timeline-hover-label {
    position: absolute;
    top: -1.5rem;
    transform: translateX(-50%);
    font-size: 0.65rem;
    color: var(--text-primary, #374151);
    background: var(--bg-secondary, #fff);
    padding: 1px 5px;
    border-radius: 3px;
    border: 1px solid var(--border, #e5e7eb);
    white-space: nowrap;
    font-variant-numeric: tabular-nums;
  }
  .timeline-notice {
    margin-top: 0.4rem;
    font-size: 0.7rem;
    color: var(--text-muted, #9ca3af);
  }
  .timeline-legend {
    display: flex;
    gap: 0.75rem;
    margin-top: 0.4rem;
    flex-wrap: wrap;
  }
  .legend-item {
    display: flex;
    align-items: center;
    gap: 0.25rem;
    font-size: 0.65rem;
    color: var(--text-muted, #6b7280);
  }
  .legend-dot {
    display: inline-block;
    width: 8px;
    height: 8px;
    border-radius: 2px;
  }
  .legend-gradient {
    display: inline-block;
    width: 36px;
    height: 8px;
    border-radius: 4px;
    background: linear-gradient(
      90deg,
      hsl(120 65% 42%),
      hsl(60 65% 42%),
      hsl(0 65% 42%)
    );
  }
</style>
