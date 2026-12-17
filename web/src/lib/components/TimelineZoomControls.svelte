<script lang="ts">
  /**
   * TimelineZoomControls — zoom presets, +/- and reset buttons, plus an
   * overview strip (the whole range with the visible window as a draggable
   * thumb) shown while zoomed. Shared by DayTimeline and TimelineBar; the
   * parent owns the view and applies every change through `onchange`.
   */
  import { t } from '$lib/i18n';
  import { isZoomed, panView, viewWithSpan, zoomView, type TimeView } from '$lib/timeline-zoom';

  interface Preset {
    label: string;
    /** span in view units; 0 = whole range */
    span: number;
  }

  interface Props {
    view: TimeView;
    bounds: TimeView;
    presets: Preset[];
    minSpan: number;
    /** zoom anchor for buttons/presets (e.g. playback position); defaults to view centre */
    anchor?: number | null;
    onchange: (v: TimeView) => void;
  }

  let { view, bounds, presets, minSpan, anchor = null, onchange }: Props = $props();

  const zoomed = $derived(isZoomed(view, bounds));
  const full = $derived(Math.max(1e-9, bounds.end - bounds.start));
  const thumbLeft = $derived(((view.start - bounds.start) / full) * 100);
  const thumbWidth = $derived(((view.end - view.start) / full) * 100);

  function center(): number {
    if (anchor != null && anchor >= view.start && anchor <= view.end) return anchor;
    return (view.start + view.end) / 2;
  }

  function applyPreset(p: Preset) {
    onchange(p.span <= 0 ? { ...bounds } : viewWithSpan(center(), p.span, bounds, minSpan));
  }

  function isActive(p: Preset): boolean {
    const span = view.end - view.start;
    if (p.span <= 0) return !zoomed;
    return Math.abs(span - Math.min(p.span, full)) < span * 0.01;
  }

  // ── Overview strip: drag the thumb to pan, click elsewhere to centre there ──
  let stripEl: HTMLElement | null = $state(null);

  function onStripPointerDown(e: PointerEvent) {
    if (!stripEl || e.button !== 0) return;
    e.preventDefault();
    const rect = stripEl.getBoundingClientRect();
    const onThumb = (e.target as HTMLElement).classList.contains('zoom-thumb');
    let startView = view;
    if (!onThumb) {
      const at = bounds.start + ((e.clientX - rect.left) / rect.width) * full;
      startView = panView(view, at - (view.start + view.end) / 2, bounds);
      onchange(startView);
    }
    const x0 = e.clientX;
    const move = (ev: PointerEvent) => {
      onchange(panView(startView, ((ev.clientX - x0) / rect.width) * full, bounds));
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  }
</script>

<div class="zoom-controls">
  <div class="zoom-buttons">
    {#each presets as p (p.label)}
      <button type="button" class="zoom-btn {isActive(p) ? 'zoom-btn-active' : ''}" onclick={() => applyPreset(p)}>
        {p.label}
      </button>
    {/each}
    <span class="zoom-sep"></span>
    <button
      type="button"
      class="zoom-btn"
      title={t('timeline.zoomOut')}
      aria-label={t('timeline.zoomOut')}
      disabled={!zoomed}
      onclick={() => onchange(zoomView(view, center(), 2, bounds, minSpan))}>−</button
    >
    <button
      type="button"
      class="zoom-btn"
      title={t('timeline.zoomIn')}
      aria-label={t('timeline.zoomIn')}
      disabled={view.end - view.start <= minSpan * 1.001}
      onclick={() => onchange(zoomView(view, center(), 0.5, bounds, minSpan))}>+</button
    >
    <span class="zoom-hint">{t('timeline.zoomHint')}</span>
  </div>
  {#if zoomed}
    <div
      class="zoom-strip"
      bind:this={stripEl}
      onpointerdown={onStripPointerDown}
      role="presentation"
    >
      <div class="zoom-thumb" style="left: {thumbLeft}%; width: {Math.max(1, thumbWidth)}%"></div>
    </div>
  {/if}
</div>

<style>
  .zoom-controls {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-bottom: 4px;
  }
  .zoom-buttons {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  }
  .zoom-btn {
    font-size: 10px;
    line-height: 1;
    padding: 3px 6px;
    min-width: 22px;
    border-radius: 4px;
    border: 1px solid var(--border, #e5e7eb);
    color: var(--text-muted, #6b7280);
    background: transparent;
    font-variant-numeric: tabular-nums;
    cursor: pointer;
  }
  .zoom-btn:hover:not(:disabled) {
    color: var(--text, #111827);
  }
  .zoom-btn:disabled {
    opacity: 0.4;
    cursor: default;
  }
  .zoom-btn-active {
    border-color: var(--accent, #3b82f6);
    color: var(--accent, #3b82f6);
  }
  .zoom-sep {
    width: 4px;
  }
  .zoom-hint {
    margin-left: auto;
    font-size: 10px;
    color: var(--text-muted, #9ca3af);
  }
  .zoom-strip {
    position: relative;
    height: 8px;
    border-radius: 4px;
    background: rgba(127, 127, 127, 0.15);
    cursor: pointer;
    touch-action: none;
  }
  /* The strip stays 8px tall visually but has a taller invisible hit area. */
  .zoom-strip::before {
    content: '';
    position: absolute;
    top: -6px;
    bottom: -6px;
    left: 0;
    right: 0;
  }
  .zoom-thumb {
    position: absolute;
    top: 0;
    bottom: 0;
    border-radius: 4px;
    background: var(--accent, #3b82f6);
    opacity: 0.55;
    cursor: grab;
  }
  .zoom-thumb:active {
    cursor: grabbing;
  }
  @media (max-width: 640px) {
    .zoom-hint {
      display: none;
    }
  }
</style>
