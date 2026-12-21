<script lang="ts">
  /**
   * DayTimeline — a 24h multi-camera timeline view.
   *
   * Each camera is one row with a fixed 00:00–24:00 axis. The track is layered:
   * video coverage bands (h264/h265/avi/mjpeg) render full-height as solid
   * bands; raw timelapse segments render as a dotted sample ribbon along the
   * bottom edge (a timelapse row's started_at→ended_at is its CAPTURE WINDOW,
   * not continuous coverage — the dotted texture keeps point-sampling from
   * masquerading as video gaps); completed periodic merges render as solid
   * strips along the top edge and are the click-to-play entry into merged
   * timelapse outputs. Standalone audio sources linked to the camera
   * (audio_link_camera_id, #963) render their segments as a solid emerald
   * strip along the bottom edge — audio is continuous coverage, so unlike the
   * dotted timelapse ribbon it reads as a solid track. AI event markers
   * overlay everything as vertical bars. Clicking or dragging the band area
   * resolves to a (recordingId, offset) via the shared findSegmentAt helper
   * and fires onseek.
   */
  import { findSegmentAt, parseDayStart, epochMsToDaySec, formatLength, type TimelineSegment } from '$lib/timeline-utils';
  import { buildCameraRows, clampDay, DAY_SECONDS, type CameraRow, type AudioSeg, type TimelineMergeMark, type TLRibbon } from '$lib/day-timeline-rows';
  import type { Recording, Camera } from '$lib/api';
  import { classLabel, eventTypeLabel } from '$lib/ai-labels';
  import { aiEventDurationSec } from '$lib/api/ai-events';
  import { t } from '$lib/i18n';
import { parseServerDate, formatMergeWindowLabel, formatFileSize, mergeDurationI18nKeys } from '$lib/format';
  import { effectiveMotion } from '$lib/motion';
  import { Clock } from 'lucide-svelte';
  import { portal } from '$lib/actions/portal';
  import TimelineZoomControls from './TimelineZoomControls.svelte';
  import { clusterSpans, eventColor, eventRank, pxToSpan, EVENT_MERGE_PX, type EventSpan } from '$lib/timeline-events';
  import { heatPref, setHeat } from '$lib/heat-preference.svelte';
  import { panView, pickTickStep, tickValues, wheelZoomFactor, zoomView, type TimeView } from '$lib/timeline-zoom';

  // Minimal shape DayTimeline actually reads from each recording. Accepting this
  // subset (instead of the full Recording) lets the page pass the lightweight
  // RecordingTimelineSegment[] from /api/recordings/timeline (issue #115) without
  // a cast — both Recording and RecordingTimelineSegment satisfy it.
  type TimelineRecording = Pick<
    Recording,
    'id' | 'camera_id' | 'started_at' | 'ended_at' | 'duration' | 'format' | 'merge_status' | 'motion_score'
  >;

  // Minimal shape of an AI event used for timeline markers. Decoupled from the
  // full AIEvent so Recordings.svelte can pass a projected subset and the
  // component stays independent of the ai-events API module.
  export interface TimelineAIEvent {
    id: number;
    camera_id: string;
    created_at: string; // ISO timestamp
    ended_at?: string; // ISO timestamp — end of a duration event (v47)
    event_type: string;
    /** ai_events.source: 'browser' for the in-browser ONNX detector. */
    source?: string;
    severity: 'info' | 'warning' | 'critical';
    class_name?: string;
    confidence?: number;
    recording_id?: string;
  }

  interface Props {
    cameras: Camera[];
    recordings: TimelineRecording[];
    selectedDate: string; // YYYY-MM-DD
    onseek: (recordingId: string, offsetSeconds: number) => void;
    aiEvents?: TimelineAIEvent[]; // optional AI event markers overlay
    merges?: TimelineMergeMark[]; // completed merges intersecting the day
    onplaymerge?: (mergeId: number) => void; // click on a merge strip
  }

  let { cameras, recordings, selectedDate, onseek, aiEvents, merges, onplaymerge }: Props = $props();

  const dayStartMs = $derived(parseDayStart(selectedDate));
  const rows = $derived(buildCameraRows({
    cameras,
    recordings,
    merges,
    dayStartMs,
  }));

  const hasAnyRecordings = $derived(rows.some((r) => r.bands.length > 0 || r.tlFrags.length > 0));

  // ── Zoom / pan ──
  // The axis shows a [viewStart, viewEnd] window of the day (seconds from
  // midnight). Ctrl/⌘+wheel zooms around the pointer (plain wheel keeps
  // scrolling the page), Shift+wheel / horizontal wheel / middle-button or
  // Shift+drag / arrow keys pan, the overview strip shows where the window
  // sits in the day. Reset to the whole day when the date changes.
  const DAY_BOUNDS: TimeView = { start: 0, end: DAY_SECONDS };
  const MIN_VIEW_SEC = 60;
  let view = $state<TimeView>({ start: 0, end: DAY_SECONDS });
  const viewSpan = $derived(view.end - view.start);
  let viewDate = '';
  $effect(() => {
    if (selectedDate !== viewDate) {
      viewDate = selectedDate;
      view = { ...DAY_BOUNDS };
    }
  });
  const zoomPresets = [
    { label: '24h', span: 0 },
    { label: '6h', span: 6 * 3600 },
    { label: '1h', span: 3600 },
    { label: '15m', span: 900 },
    { label: '5m', span: 300 },
  ];

  /** Day-second → % of the visible window. */
  function pct(sec: number): number {
    return ((sec - view.start) / viewSpan) * 100;
  }
  /** Width (%) of a [a, b] day-second span in the visible window. */
  function wpct(a: number, b: number): number {
    return ((b - a) / viewSpan) * 100;
  }
  function inView(a: number, b: number = a): boolean {
    return b >= view.start && a <= view.end;
  }

  const tickStep = $derived(pickTickStep(viewSpan, 8));
  const ticks = $derived(tickValues(view, tickStep, 1, 0));

  let rootEl: HTMLElement | null = $state(null);

  /** Horizontal extent of the tracks (all rows share it). */
  function axisRect(): DOMRect | null {
    const el = rootEl?.querySelector('[data-day-track]') as HTMLElement | null;
    return el ? el.getBoundingClientRect() : null;
  }

  $effect(() => {
    const el = rootEl;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (!(e.target as Element).closest('[data-day-axis]')) return;
      const rect = axisRect();
      if (!rect || rect.width <= 0) return;
      const horizontal = e.shiftKey || Math.abs(e.deltaX) > Math.abs(e.deltaY);
      if (horizontal) {
        const d = e.shiftKey && e.deltaX === 0 ? e.deltaY : e.deltaX;
        if (viewSpan >= DAY_SECONDS) return;
        e.preventDefault();
        view = panView(view, (d / rect.width) * viewSpan, DAY_BOUNDS);
        return;
      }
      const factor = wheelZoomFactor(e);
      // Plain vertical wheel keeps the page scrolling; zoom needs Ctrl/⌘+wheel
      // (trackpad pinch also arrives as ctrl+wheel and keeps working).
      if (!e.ctrlKey && !e.metaKey) return;
      // Fully zoomed out and scrolling "out": let the page scroll.
      if (factor > 1 && viewSpan >= DAY_SECONDS) return;
      e.preventDefault();
      const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
      view = zoomView(view, view.start + ratio * viewSpan, factor, DAY_BOUNDS, MIN_VIEW_SEC);
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  });

  // Middle-button or Shift+drag pans; suppresses the click-seek that follows.
  let panMoved = false;
  function startPan(e: MouseEvent) {
    const rect = axisRect();
    if (!rect) return;
    e.preventDefault();
    const x0 = e.clientX;
    const v0 = view;
    // Middle-button drags emit no click event, so the flag would linger and
    // swallow the next unrelated left click; a left-button (Shift) drag hands
    // the flag to the click handler that closes the same gesture.
    const swallowClick = e.button === 0;
    panMoved = false;
    const move = (ev: MouseEvent) => {
      if (Math.abs(ev.clientX - x0) > 2) panMoved = true;
      view = panView(v0, (-(ev.clientX - x0) / rect.width) * (v0.end - v0.start), DAY_BOUNDS);
    };
    const up = () => {
      window.removeEventListener('mousemove', move);
      window.removeEventListener('mouseup', up);
      if (!swallowClick) panMoved = false;
    };
    window.addEventListener('mousemove', move);
    window.addEventListener('mouseup', up);
  }
  function isPanGesture(e: MouseEvent): boolean {
    return e.button === 1 || (e.button === 0 && e.shiftKey);
  }

  // ── AI event lane per camera row ──
  // Events are drawn as a thin lane along the bottom of the track (the
  // recording band above stays neutral coverage). Neighbouring events merge
  // by on-screen distance — closer than EVENT_MERGE_PX pixels at the current
  // zoom — so a busy day reads as a few solid blocks at 24h and splits back
  // into individual events when zoomed in. Point events (no end) get a
  // minimum on-screen width in CSS.
  interface AIMarker {
    /** stable render key (first event id in the block) */
    key: string;
    /** block start / end, seconds-from-midnight */
    sec: number;
    endSec: number;
    /** events merged into this block (1 if standalone) */
    count: number;
    /** union length of the merged events, seconds */
    coveredSec: number;
    /** earliest event — click target and tooltip */
    event: TimelineAIEvent;
    /** highest-ranked event — block color */
    top: TimelineAIEvent;
    /** epoch-ms of the earliest event (offset computation on click) */
    epochMs: number;
  }

  // Width of the tracks in px (all rows share it) — drives the merge distance.
  let trackPx = $state(0);
  $effect(() => {
    const el = rootEl?.querySelector('[data-day-track]') as HTMLElement | null;
    if (!el) return;
    trackPx = el.clientWidth;
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => (trackPx = el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  });

  // Day-second spans per camera; recomputed only when the events change.
  const aiSpansByCam = $derived.by<Map<string, EventSpan<{ e: TimelineAIEvent; ms: number }>[]>>(() => {
    const m = new Map<string, EventSpan<{ e: TimelineAIEvent; ms: number }>[]>();
    for (const e of aiEvents ?? []) {
      const ms = parseServerDate(e.created_at).getTime();
      if (!Number.isFinite(ms)) continue;
      const dur = aiEventDurationSec(e) ?? 0;
      const start = clampDay(epochMsToDaySec(ms, dayStartMs));
      const end = clampDay(epochMsToDaySec(ms + dur * 1000, dayStartMs));
      const list = m.get(e.camera_id) ?? [];
      list.push({ start, end, item: { e, ms } });
      m.set(e.camera_id, list);
    }
    return m;
  });

  // Start ticks only once single events are wide enough to read (≤15 min view).
  const showStartTicks = $derived(viewSpan <= 900);

  const aiMarkersByCam = $derived.by<Map<string, AIMarker[]>>(() => {
    const m = new Map<string, AIMarker[]>();
    const gap = pxToSpan(EVENT_MERGE_PX, viewSpan, trackPx || 1000);
    for (const [camId, spans] of aiSpansByCam) {
      m.set(
        camId,
        clusterSpans(spans, gap, (x) => eventRank(x.e)).map((c) => ({
          key: `ai-${c.first.e.id}`,
          sec: c.start,
          endSec: c.end,
          count: c.count,
          coveredSec: c.covered,
          event: c.first.e,
          top: c.top.e,
          epochMs: c.first.ms,
        })),
      );
    }
    return m;
  });

  // Resolve a marker click → (recordingId, offset). Prefer the event's own
  // recording_id if it lands on one of this row's segments; otherwise snap with
  // findSegmentAt. Returns null when there is no segment to jump to.
  function resolveMarkerTarget(
    row: CameraRow,
    marker: AIMarker,
  ): { recordingId: string; offset: number } | null {
    // Fast path: event carries a recording_id that belongs to this row.
    if (marker.event.recording_id) {
      const seg = row.segments.find((s) => s.id === marker.event.recording_id);
      if (seg) {
        const off = Math.floor((marker.epochMs - dayStartMs) / 1000 - seg.startSec);
        return { recordingId: seg.id, offset: Math.max(0, off) };
      }
    }
    // Fallback: snap to nearest segment at the marker's day-second.
    const res = findSegmentAt(row.segments, marker.sec);
    if (res.seg) return { recordingId: res.seg.id, offset: Math.max(0, Math.floor(res.offset)) };
    return null;
  }

  function isMarkerReachable(row: CameraRow, marker: AIMarker): boolean {
    return resolveMarkerTarget(row, marker) !== null;
  }

  function onMarkerClick(e: MouseEvent, row: CameraRow, marker: AIMarker) {
    // Stop the click from also triggering the underlying band seek.
    e.stopPropagation();
    const target = resolveMarkerTarget(row, marker);
    if (target) onseek(target.recordingId, target.offset);
  }

  // ── Marker hover tooltip ──
  let hoveredMarker = $state<AIMarker | null>(null);
  let hoveredMarkerCam = $state<string>('');
  let markerTooltipX = $state(0);
  let markerTooltipY = $state(0);

  function onMarkerEnter(e: MouseEvent, marker: AIMarker, camId: string) {
    e.stopPropagation();
    hoveredMarker = marker;
    hoveredMarkerCam = camId;
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    markerTooltipX = rect.left + rect.width / 2;
    markerTooltipY = rect.top;
  }
  function onMarkerLeave() {
    hoveredMarker = null;
    hoveredMarkerCam = '';
  }

  function markerTooltipLabel(marker: AIMarker): string {
    const range =
      marker.endSec > marker.sec ? `${secToClock(marker.sec)} – ${secToClock(marker.endSec)}` : secToClock(marker.sec);
    if (marker.count > 1) {
      return `${range} · ${t('timeline.eventCluster', { count: marker.count, total: formatLength(Math.round(marker.coveredSec)) })}`;
    }
    const parts = [range, eventTypeLabel(marker.event.event_type)];
    if (marker.event.class_name) parts.push(classLabel(marker.event.class_name));
    if (marker.endSec > marker.sec) parts.push(formatLength(Math.round(marker.endSec - marker.sec)));
    return parts.join(' ');
  }

  // ── Timelapse ribbon (raw point samples) ──
  // Ribbon clicks resolve to the INDIVIDUAL fragment under the cursor even
  // though neighboring fragments render coalesced; a click inside a coalesced
  // gap snaps to the nearest fragment.
  function resolveRibbonTarget(row: CameraRow, sec: number): { recordingId: string; offset: number } | null {
    if (row.tlFrags.length === 0) return null;
    let best: TLFragment | null = null;
    let bestDist = Infinity;
    for (const f of row.tlFrags) {
      if (sec >= f.startSec && sec < f.endSec) {
        return { recordingId: f.recordingId, offset: Math.floor(sec - f.startSec) };
      }
      const dist = sec < f.startSec ? f.startSec - sec : sec - f.endSec;
      if (dist < bestDist) {
        bestDist = dist;
        best = f;
      }
    }
    if (!best) return null;
    return { recordingId: best.recordingId, offset: Math.max(0, Math.floor(sec - best.startSec)) };
  }

  let hoveredRibbon = $state<TLRibbon | null>(null);
  let hoveredRibbonCam = $state<string>('');
  let ribbonTooltipX = $state(0);
  let ribbonTooltipY = $state(0);

  function onRibbonEnter(e: MouseEvent, ribbon: TLRibbon, camId: string) {
    e.stopPropagation();
    hoveredRibbon = ribbon;
    hoveredRibbonCam = camId;
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    ribbonTooltipX = rect.left + rect.width / 2;
    ribbonTooltipY = rect.top;
  }
  function onRibbonLeave() {
    hoveredRibbon = null;
    hoveredRibbonCam = '';
  }

  function onRibbonClick(e: MouseEvent, row: CameraRow) {
    e.stopPropagation();
    // xToSec relies on trackEl, which is only assigned on track clicks —
    // resolve the track (ribbon's parent) directly from the event target.
    const track = (e.currentTarget as HTMLElement).parentElement;
    if (!track) return;
    const rect = track.getBoundingClientRect();
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const target = resolveRibbonTarget(row, view.start + ratio * viewSpan);
    if (target) onseek(target.recordingId, target.offset);
  }

  // ── Linked audio track (#963) ──
  // A strip click opens the audio recording itself (the audio detail page
  // plays it); it must not fall through to the row's video seek.
  function onAudioStripClick(e: MouseEvent, seg: AudioSeg) {
    e.stopPropagation();
    onseek(seg.recordingId, 0);
  }

  function audioStripLabel(source: Camera, seg: AudioSeg): string {
    return `${source.name || source.id} · ${secToClock(seg.startSec)} – ${secToClock(seg.endSec)} · ${t('library.legendAudio')}`;
  }

  let hoveredAudio = $state<{ source: Camera; seg: AudioSeg } | null>(null);
  let audioTooltipX = $state(0);
  let audioTooltipY = $state(0);

  function onAudioStripEnter(e: MouseEvent, source: Camera, seg: AudioSeg) {
    e.stopPropagation();
    hoveredAudio = { source, seg };
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    audioTooltipX = rect.left + rect.width / 2;
    audioTooltipY = rect.top;
  }
  function onAudioStripLeave() {
    hoveredAudio = null;
  }

  // ── Merge strips (completed periodic merges, click-to-play) ──
  function mergeDurationLabel(label: string): string {
    const key = mergeDurationI18nKeys[label];
    return key ? t(key) : label;
  }

  function stripTooltipLabel(strip: MergeStrip): string {
    const m = strip.merge;
    return [
      formatMergeWindowLabel(m.window_start, m.duration_label),
      mergeDurationLabel(m.duration_label),
      `${m.frame_count} ${t('timelapseMerge.framesUnit')}`,
      formatFileSize(m.file_size),
    ].join(' · ');
  }

  let hoveredStrip = $state<MergeStrip | null>(null);
  let stripTooltipX = $state(0);
  let stripTooltipY = $state(0);

  function onStripEnter(e: MouseEvent, strip: MergeStrip) {
    e.stopPropagation();
    hoveredStrip = strip;
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    stripTooltipX = rect.left + rect.width / 2;
    stripTooltipY = rect.top;
  }
  function onStripLeave() {
    hoveredStrip = null;
  }

  function onStripClick(e: MouseEvent, strip: MergeStrip) {
    e.stopPropagation();
    onplaymerge?.(strip.merge.id);
  }


  // ── Motion heat (#435) ──
  // When on, video bands with an analyzed motion_score are colored by activity
  // (green = calm → red = busy) instead of the flat per-format color, turning
  // each row into an activity heat strip. Bands without a score (or non-video
  // formats like timelapse/mjpeg) keep their format color.
  const showHeat = $derived(heatPref.on);
  const rowsHaveHeat = $derived(rows.some((r) => r.bands.some((b) => b.motionScore >= 0)));

  function heatColor(score: number): string {
    const hue = Math.max(0, Math.round(120 - Math.min(1, Math.max(0, score)) * 120));
    return `hsl(${hue} 65% 42%)`;
  }
  function bandHeatStyle(band: CoverageBand): string | undefined {
    if (!showHeat || band.motionScore < 0) return undefined;
    if (band.format !== 'h264' && band.format !== 'h265') return undefined;
    // #634: confidence-discounted score — a bitrate-starved segment's raw
    // score is rate-control jitter, not activity.
    const eff = effectiveMotion({ motion_score: band.motionScore, motion_confidence: band.motionConfidence }) ?? 0;
    return `background: ${heatColor(eff)}`;
  }

  // ── Format → color (matches gallery card format conventions) ──
  // timelapse formats never reach here — they render as the bottom dotted
  // sample ribbon instead of a coverage band (see rows derived).
  function bandClass(band: CoverageBand): string {
    const fmt = band.format;
    // blue=h264/h265, purple=avi, gray=mjpeg, emerald=standalone audio
    if (fmt === 'h264' || fmt === 'h265') return 'band-video';
    if (fmt === 'avi') return 'band-avi';
    if (fmt === 'mjpeg') return 'band-mjpeg';
    if (fmt === 'audio') return 'band-audio';
    return 'band-video';
  }

  function coveragePct(row: CameraRow): number {
    return Math.min(100, Math.round((row.coverageSec / DAY_SECONDS) * 100));
  }

  // ── Hover tooltip ──
  let hoveredBand = $state<CoverageBand | null>(null);
  let hoveredCam = $state<string>('');
  let tooltipX = $state(0);
  let tooltipY = $state(0);

  function bandTimeRange(band: CoverageBand): string {
    return `${secToClock(band.startSec)} – ${secToClock(band.endSec)}`;
  }
  function secToClock(sec: number, withSeconds: boolean = viewSpan <= 2 * 3600): string {
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const hm = `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`;
    return withSeconds ? `${hm}:${String(Math.floor(sec % 60)).padStart(2, '0')}` : hm;
  }

  // ── Click/drag seek ──
  let trackEl: HTMLElement | null = $state(null);
  let dragging = $state(false);

  function xToSec(clientX: number): number {
    if (!trackEl) return 0;
    const rect = trackEl.getBoundingClientRect();
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    return view.start + ratio * viewSpan;
  }

  function handleSeek(clientX: number, segments: TimelineSegment[]) {
    const targetSec = xToSec(clientX);
    const result = findSegmentAt(segments, targetSec);
    if (result.seg) {
      onseek(result.seg.id, Math.max(0, Math.floor(result.offset)));
    }
  }

  function onTrackClick(e: MouseEvent, row: CameraRow) {
    if (panMoved || e.shiftKey) {
      panMoved = false;
      return;
    }
    trackEl = e.currentTarget as HTMLElement;
    handleSeek(e.clientX, row.segments);
  }

  function onTrackMouseDown(e: MouseEvent, row: CameraRow) {
    if (isPanGesture(e)) {
      startPan(e);
      return;
    }
    if (e.button !== 0) return;
    trackEl = e.currentTarget as HTMLElement;
    dragging = true;
    const moveHandler = (ev: MouseEvent) => {
      if (!dragging) return;
      handleSeek(ev.clientX, row.segments);
    };
    const upHandler = () => {
      dragging = false;
      window.removeEventListener('mousemove', moveHandler);
      window.removeEventListener('mouseup', upHandler);
    };
    window.addEventListener('mousemove', moveHandler);
    window.addEventListener('mouseup', upHandler);
  }

  function onBandEnter(e: MouseEvent, band: CoverageBand, camId: string) {
    hoveredBand = band;
    hoveredCam = camId;
    const el = e.currentTarget as HTMLElement;
    const rect = el.getBoundingClientRect();
    // A band can extend past the visible window when zoomed: centre the
    // tooltip on the visible part only.
    const track = el.parentElement?.getBoundingClientRect();
    const l = track ? Math.max(rect.left, track.left) : rect.left;
    const r = track ? Math.min(rect.right, track.right) : rect.right;
    tooltipX = (l + r) / 2;
    tooltipY = rect.top;
  }
  function onBandLeave() {
    hoveredBand = null;
    hoveredCam = '';
  }

  function cameraName(cam: Camera): string {
    return cam.name || cam.id;
  }
</script>

{#if !hasAnyRecordings}
  <div class="card p-12 text-center border th-border">
    <div class="flex justify-center mb-4 th-text-tertiary">
      <Clock size={48} />
    </div>
    <p class="th-text-secondary">{t('library.timelineNoRecordings')}</p>
  </div>
{:else}
  <div class="space-y-1" bind:this={rootEl}>
    <div class="pl-[160px] sm:pl-[200px] pr-2">
      <TimelineZoomControls
        {view}
        bounds={DAY_BOUNDS}
        presets={zoomPresets}
        minSpan={MIN_VIEW_SEC}
        onchange={(v) => (view = v)}
      />
    </div>
    <!-- Time scale header -->
    <div class="flex items-center pl-[160px] sm:pl-[200px] pr-2 mb-1 select-none">
      {#if rowsHaveHeat}
        <button
          type="button"
          class="absolute -translate-x-full mr-2 text-[10px] px-1.5 py-0.5 rounded border th-border th-text-secondary whitespace-nowrap {showHeat ? 'heat-toggle-active' : ''}"
          style="position: relative; left: -8px"
          onclick={() => setHeat(!showHeat)}
          title={t('recordings.heatToggleHint')}
        >
          🌡 {t('recordings.heatToggle')}
        </button>
      {/if}
      <div
        class="relative h-5 w-full overflow-x-clip"
        data-day-axis
        role="presentation"
        ondblclick={() => (view = { ...DAY_BOUNDS })}
        onmousedown={(e) => isPanGesture(e) && startPan(e)}
      >
        {#each ticks as sec (sec)}
          <span
            class="absolute text-[10px] th-text-tertiary tabular-nums whitespace-nowrap {pct(sec) < 3 ? '' : pct(sec) > 97 ? '-translate-x-full' : '-translate-x-1/2'}"
            style="left: {pct(sec)}%"
          >
            {secToClock(sec, tickStep < 60)}
          </span>
        {/each}
      </div>
    </div>

    {#each rows as row (row.camera.id)}
      {@const hasRecs = row.bands.length > 0}
      {@const hasAnyLayer = hasRecs || row.tlRibbons.length > 0 || row.mergeStrips.length > 0 || row.audioSegs.length > 0}
      <div class="flex items-center gap-2 group">
        <!-- Camera label -->
        <div class="w-[150px] sm:w-[190px] shrink-0 pr-2 text-right">
          <div class="text-sm font-medium th-text-primary truncate" title={cameraName(row.camera)}>
            {cameraName(row.camera)}
          </div>
          <div class="text-[10px] th-text-tertiary tabular-nums">
            {#if hasRecs}
              {coveragePct(row)}% · {row.bands.length}{#if row.pendingCount > 0} <span class="th-color-warning">({row.pendingCount} ⚠)</span>{/if}{#if row.tlRibbons.length > 0} <span title={t('library.legendTimelapseSample')}>⏱</span>{/if}{#if row.audioSegs.length > 0} <span title={t('library.legendAudio')}>🎙 {row.audioSegs.length}</span>{/if}
            {:else if row.tlFrags.length > 0}
              ⏱ {row.tlFrags.length} {t('library.timelapseSegUnit')}
            {:else if row.audioSegs.length > 0}
              🎙 {row.audioSegs.length} {t('library.audioSegUnit')}
            {/if}
          </div>
        </div>

        <!-- Timeline track -->
        <div
          class="relative flex-1 h-9 rounded track-bg cursor-pointer select-none border th-border overflow-x-clip"
          data-day-track
          data-day-axis
          role="slider"
          tabindex="0"
          aria-label={cameraName(row.camera) + ' timeline'}
          aria-valuenow={coveragePct(row)}
          aria-valuemin={0}
          aria-valuemax={100}
          onclick={(e) => hasRecs && onTrackClick(e, row)}
          onmousedown={(e) => hasRecs && onTrackMouseDown(e, row)}
          onkeydown={(e) => {
            if (!hasRecs) return;
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              // Seek to first segment on keyboard activate
              const first = row.segments[0];
              if (first) onseek(first.id, 0);
              return;
            }
            // Arrow keys pan the shared window while zoomed (Shift = fine step).
            if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
              if (viewSpan >= DAY_SECONDS) return;
              e.preventDefault();
              const step = viewSpan * (e.shiftKey ? 0.01 : 0.1);
              view = panView(view, e.key === 'ArrowLeft' ? -step : step, DAY_BOUNDS);
            }
          }}
        >
          {#if !hasAnyLayer}
            <div class="absolute inset-0 flex items-center justify-center">
              <span class="text-[10px] th-text-tertiary opacity-50">—</span>
            </div>
          {:else}
            {#if hasRecs}
              {#each row.bands as band (band.recordingId + band.startSec)}
                {#if inView(band.startSec, band.endSec)}
                <div
                  class="absolute top-0 bottom-0 band {bandClass(band)}"
                  style="left: {pct(band.startSec)}%; width: {wpct(band.startSec, band.endSec)}%; {bandHeatStyle(band) ?? ''}"
                  onmouseenter={(e) => onBandEnter(e, band, row.camera.id)}
                  onmouseleave={onBandLeave}
                  role="presentation"
                ></div>
                {/if}
              {/each}
            {/if}

            <!-- Completed periodic merges: solid strips along the top edge —
                 the click-to-play entry into merged timelapse outputs.
                 mousedown MUST stop propagation: the track arms its drag-seek
                 on mousedown, and a 1-2px hand jitter during the click would
                 fire a video-seek navigation before this button's click. -->
            {#each row.mergeStrips as strip (`ms-${strip.merge.id}`)}
              <button
                type="button"
                class="merge-strip"
                style="left: {pct(strip.startSec)}%; width: {Math.max(0.4, wpct(strip.startSec, strip.endSec))}%; top: {strip.layer * 9}px;"
                onclick={(e) => onStripClick(e, strip)}
                onmousedown={(e) => e.stopPropagation()}
                onmouseenter={(e) => onStripEnter(e, strip)}
                onmouseleave={onStripLeave}
                title={stripTooltipLabel(strip)}
                aria-label={stripTooltipLabel(strip)}
              ></button>
            {/each}

            <!-- Raw timelapse point samples: dotted ribbon along the bottom
                 edge. Clicks resolve to the individual fragment underneath
                 (mousedown swallowed for the same drag-seek reason). -->
            {#each row.tlRibbons as ribbon, i (`tlr-${row.camera.id}-${i}`)}
              <div
                class="tl-ribbon"
                style="left: {pct(ribbon.startSec)}%; width: {Math.max(0.4, wpct(ribbon.startSec, ribbon.endSec))}%"
                onclick={(e) => onRibbonClick(e, row)}
                onmousedown={(e) => e.stopPropagation()}
                onmouseenter={(e) => onRibbonEnter(e, ribbon, row.camera.id)}
                onmouseleave={onRibbonLeave}
                role="presentation"
              ></div>
            {/each}

            <!-- Linked standalone audio (#963): solid emerald strip along the
                 bottom edge — the linked source's segments viewed from the
                 video camera they accompany. Click opens the audio recording;
                 mousedown swallowed for the same drag-seek reason as ribbons.
                 Stacked 7px up when the row also has a timelapse ribbon (the
                 two bottom-edge tracks are mutually rare but not exclusive). -->
            {#each row.audioSegs as aseg (`aud-${aseg.recordingId}`)}
              <button
                type="button"
                class="audio-strip"
                style="left: {pct(aseg.startSec)}%; width: {Math.max(0.4, wpct(aseg.startSec, aseg.endSec))}%;{row.tlRibbons.length > 0 ? ' bottom: 7px;' : ''}"
                onclick={(e) => onAudioStripClick(e, aseg)}
                onmousedown={(e) => e.stopPropagation()}
                onmouseenter={(e) => row.audioSource && onAudioStripEnter(e, row.audioSource, aseg)}
                onmouseleave={onAudioStripLeave}
                title={row.audioSource ? audioStripLabel(row.audioSource, aseg) : ''}
                aria-label={row.audioSource ? audioStripLabel(row.audioSource, aseg) : ''}
              ></button>
            {/each}

            <!-- AI event lane: merged event blocks along the bottom of the
                 track, colored by the highest-ranked event in the block.
                 Click jumps to the recording at the block's first event.
                 Sits above the audio strip / timelapse ribbon when present. -->
            {#if aiMarkersByCam.get(row.camera.id)}
              {@const markers = aiMarkersByCam.get(row.camera.id)!}
              {@const laneBottom = (row.tlRibbons.length > 0 ? 7 : 0) + (row.audioSegs.length > 0 ? 7 : 0)}
              {#each markers as marker (marker.key)}
                {#if inView(marker.sec, marker.endSec)}
                  {@const reachable = isMarkerReachable(row, marker)}
                  {@const color = eventColor(marker.top)}
                  {#if showStartTicks && marker.count === 1}
                    <div class="ai-start-tick" style="left: {pct(marker.sec)}%; background: {color};"></div>
                  {/if}
                  <button
                    type="button"
                    class="ai-block {reachable ? '' : 'ai-block-unreachable'}"
                    style="left: {pct(marker.sec)}%; width: {wpct(marker.sec, marker.endSec)}%; bottom: {laneBottom}px; background: {color};"
                    aria-label={markerTooltipLabel(marker)}
                    onclick={(e) => reachable && onMarkerClick(e, row, marker)}
                    onmousedown={(e) => e.stopPropagation()}
                    onmouseenter={(e) => onMarkerEnter(e, marker, row.camera.id)}
                    onmouseleave={onMarkerLeave}
                    disabled={!reachable}
                  ></button>
                {/if}
              {/each}
            {/if}

            <!-- Tick gridlines (overlay for readability on dense days) -->
            {#each ticks as sec (sec)}
              {#if sec > view.start && sec < view.end}
                <div
                  class="absolute top-0 bottom-0 w-px bg-black/10 dark:bg-white/10 pointer-events-none"
                  style="left: {pct(sec)}%"
                ></div>
              {/if}
            {/each}
          {/if}

          <!-- Current time indicator (live "now" marker, only for today) -->
          {#if selectedDate === new Date().toLocaleDateString('en-CA')}
            {@const nowSec = (Date.now() - dayStartMs) / 1000}
            {#if nowSec >= 0 && nowSec <= DAY_SECONDS && inView(nowSec)}
              <div
                class="absolute top-0 bottom-0 w-0.5 bg-red-500 pointer-events-none z-10"
                style="left: {pct(nowSec)}%"
                title="now"
              ></div>
            {/if}
          {/if}
        </div>
      </div>
    {/each}

    <!-- Legend -->
    <div class="flex items-center gap-4 pl-[160px] sm:pl-[200px] pt-3 text-[10px] th-text-tertiary flex-wrap">
      <span class="flex items-center gap-1"><span class="band-legend band-video"></span>{t('library.legendVideo')}</span>
      <span class="flex items-center gap-1"><span class="band-legend band-avi"></span>AVI</span>
      <span class="flex items-center gap-1"><span class="band-legend band-mjpeg"></span>MJPEG</span>
      <span class="flex items-center gap-1"><span class="band-legend tl-ribbon-legend"></span>{t('library.legendTimelapseSample')}</span>
      <span class="flex items-center gap-1"><span class="band-legend merge-strip-legend"></span>{t('library.legendTimelapseMerge')}</span>
      <span class="flex items-center gap-1"><span class="band-legend audio-strip-legend"></span>{t('library.legendAudio')}</span>
      {#if aiEvents && aiEvents.length > 0}
        <span class="flex items-center gap-1"><span class="band-legend" style="background: {eventColor({ class_name: 'person' })}"></span>{t('library.legendEventPerson')}</span>
        <span class="flex items-center gap-1"><span class="band-legend" style="background: {eventColor({ event_type: 'motion' })}"></span>{t('library.legendEventMotion')}</span>
      {/if}
      <span class="ml-auto">{t('library.timelineHint')}</span>
    </div>
  </div>
{/if}

<!-- Band hover tooltip — portalled to body: the card lifts with a transform on
     hover, which would otherwise make these fixed tooltips card-relative. -->
{#if hoveredBand}
  <div
    use:portal
    class="fixed z-50 pointer-events-none px-2 py-1 rounded bg-black/85 dark:bg-white/90 text-white dark:text-black text-[11px] tabular-nums shadow-lg"
    style="left: {tooltipX}px; top: {tooltipY - 36}px; transform: translateX(-50%)"
  >
    {bandTimeRange(hoveredBand)} · {formatLength(hoveredBand.endSec - hoveredBand.startSec)} · {hoveredBand.format}{#if hoveredBand.motionScore >= 0} · {t('recordings.motionShort')} {(effectiveMotion({ motion_score: hoveredBand.motionScore, motion_confidence: hoveredBand.motionConfidence }) ?? 0).toFixed(2)}{/if}
  </div>
{/if}

<!-- Timelapse sample ribbon hover tooltip -->
{#if hoveredRibbon}
  <div
    use:portal
    class="fixed z-50 pointer-events-none px-2 py-1 rounded bg-black/85 dark:bg-white/90 text-white dark:text-black text-[11px] tabular-nums shadow-lg"
    style="left: {ribbonTooltipX}px; top: {ribbonTooltipY - 36}px; transform: translateX(-50%)"
  >
    {secToClock(hoveredRibbon.startSec)} – {secToClock(hoveredRibbon.endSec)} · {t('library.legendTimelapseSample')} · {hoveredRibbon.fragCount} {t('library.timelapseSegUnit')}
  </div>
{/if}

<!-- Linked audio strip hover tooltip -->
{#if hoveredAudio}
  <div
    use:portal
    class="fixed z-50 pointer-events-none px-2 py-1 rounded bg-black/85 dark:bg-white/90 text-white dark:text-black text-[11px] tabular-nums shadow-lg"
    style="left: {audioTooltipX}px; top: {audioTooltipY - 36}px; transform: translateX(-50%)"
  >
    {audioStripLabel(hoveredAudio.source, hoveredAudio.seg)} · {t('library.audioStripClickHint')}
  </div>
{/if}

<!-- Merge strip hover tooltip -->
{#if hoveredStrip}
  <div
    use:portal
    class="fixed z-50 pointer-events-none px-2 py-1 rounded bg-black/85 dark:bg-white/90 text-white dark:text-black text-[11px] tabular-nums shadow-lg"
    style="left: {stripTooltipX}px; top: {stripTooltipY - 36}px; transform: translateX(-50%)"
  >
    {stripTooltipLabel(hoveredStrip)} · {t('library.mergeStripClickHint')}
  </div>
{/if}

<!-- AI marker hover tooltip -->
{#if hoveredMarker}
  {@const hoveredRow = rows.find((r) => r.camera.id === hoveredMarkerCam)}
  <div
    use:portal
    class="fixed z-50 pointer-events-none px-2 py-1 rounded bg-black/85 dark:bg-white/90 text-white dark:text-black text-[11px] shadow-lg"
    style="left: {markerTooltipX}px; top: {markerTooltipY - 36}px; transform: translateX(-50%)"
  >
    {markerTooltipLabel(hoveredMarker)}
    {#if hoveredRow && !isMarkerReachable(hoveredRow, hoveredMarker)}
      <span class="opacity-70"> · {t('library.aiMarkerNoRecording')}</span>
    {/if}
  </div>
{/if}

<style>
  .track-bg {
    background: color-mix(in srgb, currentColor 4%, transparent);
  }
  .band {
    border-radius: 1px;
    transition: opacity 0.1s;
    min-width: 1px;
  }
  .band:hover {
    opacity: 0.75;
  }
  /* Motion-heat toggle (#435) */
  .heat-toggle-active {
    background: linear-gradient(90deg, hsl(120 65% 42%), hsl(60 65% 42%), hsl(0 65% 42%));
    color: #fff;
    border-color: transparent;
  }

  /* Format colors — distinguishable, accessible against track bg */
  .band-video {
    background: #94a3b8; /* slate-400 — neutral coverage; events carry the color */
  }
  .band-avi {
    background: #8b5cf6; /* violet-500 */
  }
  .band-mjpeg {
    background: #6b7280; /* gray-500 */
  }
  /* Standalone audio source segments — solid emerald (distinct from the dotted
     cyan timelapse ribbon: audio is continuous coverage, not point samples). */
  .band-audio {
    background: #10b981; /* emerald-500 */
  }
  .audio-strip {
    position: absolute;
    bottom: 0;
    height: 6px;
    min-width: 2px;
    border: 0;
    padding: 0;
    margin: 0;
    border-radius: 1px;
    background: #10b981; /* emerald-500 */
    box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.25);
    cursor: pointer;
    z-index: 3;
    transition: filter 0.12s, transform 0.12s;
  }
  .audio-strip:hover {
    filter: brightness(1.15);
    transform: scaleY(1.3);
  }
  .audio-strip:focus-visible {
    outline: 2px solid #fff;
    outline-offset: 1px;
    z-index: 6;
  }
  .audio-strip-legend {
    display: inline-block;
    width: 14px;
    height: 6px;
    border-radius: 1px;
    background: #10b981;
  }
  /* Raw timelapse point samples — dotted cyan ribbon along the track's bottom
     edge. Dotted (vs the solid video bands) reads as "sampled", not coverage. */
  .tl-ribbon {
    position: absolute;
    bottom: 0;
    height: 6px;
    min-width: 2px;
    border-radius: 1px;
    background-image: repeating-linear-gradient(90deg, rgba(6, 182, 212, 0.95) 0 3px, rgba(6, 182, 212, 0.25) 3px 6px);
    cursor: pointer;
    z-index: 3;
  }
  .tl-ribbon:hover {
    background-image: repeating-linear-gradient(90deg, #06b6d4 0 3px, rgba(6, 182, 212, 0.5) 3px 6px);
  }
  /* Completed periodic merges — solid cyan strips along the top edge; the
     click-to-play entry into merged timelapse outputs. 8px bar + an invisible
     3px hit-extension above/below (clicks on the ::before land on the button)
     so the entry is comfortably clickable without eating the track. */
  .merge-strip {
    position: absolute;
    height: 8px;
    min-width: 4px;
    border: 0;
    padding: 0;
    margin: 0;
    border-radius: 1px;
    background: linear-gradient(180deg, #22d3ee, #0891b2);
    box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.25);
    cursor: pointer;
    z-index: 4;
    transition: filter 0.12s, transform 0.12s;
    transform-origin: top;
  }
  .merge-strip::before {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    top: -3px;
    bottom: -3px;
  }
  .merge-strip:hover {
    filter: brightness(1.2);
    transform: scaleY(1.3);
  }
  .merge-strip:focus-visible {
    outline: 2px solid #fff;
    outline-offset: 1px;
    z-index: 6;
  }
  .tl-ribbon-legend {
    background-image: repeating-linear-gradient(90deg, #06b6d4 0 3px, rgba(6, 182, 212, 0.3) 3px 6px);
  }
  .merge-strip-legend {
    background: linear-gradient(180deg, #22d3ee, #0891b2);
  }
  /* AI event lane — merged event blocks along the bottom of the track.
     A button so keyboard/AT users can reach them; min-width keeps point
     events and short bursts visible at the 24h zoom. */
  .ai-block {
    position: absolute;
    height: 12px;
    min-width: 3px;
    border: 0;
    padding: 0;
    margin: 0;
    border-radius: 2px;
    cursor: pointer;
    z-index: 5;
    opacity: 0.92;
    transition: filter 0.1s, transform 0.1s;
  }
  .ai-block:hover {
    filter: brightness(1.15);
    transform: scaleY(1.25);
    transform-origin: bottom;
    z-index: 6;
  }
  .ai-block:focus-visible {
    outline: 2px solid #fff;
    outline-offset: 1px;
    z-index: 6;
  }
  .ai-block-unreachable {
    opacity: 0.35;
    cursor: not-allowed;
  }
  /* Start of a single event — only when zoomed in (≤15 min view). */
  .ai-start-tick {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 2px;
    margin-left: -1px;
    opacity: 0.85;
    pointer-events: none;
    z-index: 4;
  }
  .band-legend {
    display: inline-block;
    width: 14px;
    height: 8px;
    border-radius: 1px;
  }
  /* Reduce motion: disable hover transition */
  @media (prefers-reduced-motion: reduce) {
    .band { transition: none; }
  }
</style>
