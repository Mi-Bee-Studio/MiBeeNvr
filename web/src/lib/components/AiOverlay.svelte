<script lang="ts">
  import type { Detection } from '$lib/ai-detection/inference';
  import { t } from '$lib/i18n';
  import { fitRenderSize } from '$lib/render-size';

  let {
    detections = [],
    visible = true,
    width = 0,
    height = 0,
  }: {
    detections?: Detection[];
    visible?: boolean;
    width?: number;
    height?: number;
  } = $props();

  let canvasEl: HTMLCanvasElement | undefined = $state();

  function getClassColor(classId: number): string {
    if (classId === 0) return '#22c55e'; // person → green
    if (classId >= 1 && classId <= 8) return '#3b82f6'; // vehicle (bicycle, car, motorcycle, airplane, bus, train, truck, boat) → blue
    if (classId >= 15 && classId <= 25) return '#f97316'; // animal (cat, dog, horse, sheep, cow, elephant, bear, zebra, giraffe, bird) → orange
    return '#eab308'; // other → yellow
  }

  $effect(() => {
    const _d = detections;
    const _w = width;
    const _h = height;
    const _v = visible;

    if (!canvasEl || !_v || _w === 0 || _h === 0 || _d.length === 0) {
      if (canvasEl) {
        const ctx = canvasEl.getContext('2d');
        ctx?.setTransform(1, 0, 0, 1, 0, 0);
        ctx?.clearRect(0, 0, canvasEl.width, canvasEl.height);
      }
      return;
    }

    // The overlay used to be a source-resolution canvas (2K per tile): huge
    // memory and raster cost for a few boxes. Size it to the displayed box
    // (DPR capped at 1) and scale the drawing coordinates instead.
    const target = fitRenderSize(
      { width: _w, height: _h },
      { width: canvasEl.clientWidth, height: canvasEl.clientHeight },
      { dpr: window.devicePixelRatio, maxDpr: 1 },
    );
    if (canvasEl.width !== target.width || canvasEl.height !== target.height) {
      canvasEl.width = target.width;
      canvasEl.height = target.height;
    }

    const ctx = canvasEl.getContext('2d');
    if (!ctx) return;

    const k = target.width / _w || 1;
    ctx.setTransform(k, 0, 0, target.height / _h || 1, 0, 0);
    ctx.clearRect(0, 0, _w, _h);

    for (const det of _d) {
      const [x1, y1, x2, y2] = det.bbox;
      const color = getClassColor(det.classId);
      const label = `${det.label} ${Math.round(det.confidence * 100)}%`;

      ctx.strokeStyle = color;
      // Divide by the scale so the stroke/label keep their on-screen size.
      ctx.lineWidth = 2 / k;
      ctx.strokeRect(x1, y1, x2 - x1, y2 - y1);

      ctx.font = `${11 / k}px monospace`;
      const textMetrics = ctx.measureText(label);
      const textHeight = 14 / k;
      const padX = 4 / k;
      const padY = 2 / k;
      const labelW = textMetrics.width + padX * 2;
      const labelH = textHeight + padY * 2;

      let labelX = x1;
      let labelY = y1 - labelH;
      if (labelY < 0) labelY = y1;

      ctx.fillStyle = 'rgba(0, 0, 0, 0.65)';
      ctx.fillRect(labelX, labelY, labelW, labelH);

      ctx.fillStyle = color;
      ctx.fillText(label, labelX + padX, labelY + textHeight);
    }
  });
</script>

<!-- svelte-ignore binding_property_non_reactive -->
<canvas
  bind:this={canvasEl}
  class="absolute inset-0 w-full h-full pointer-events-none"
  style="z-index: 5;"
  aria-hidden="true"
></canvas>
