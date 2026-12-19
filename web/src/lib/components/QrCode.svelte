<script lang="ts">
  /**
   * QrCode — renders a string/URL as a scannable QR (uqr, zero-dependency).
   * Always white background + near-black modules regardless of theme:
   * scanners need contrast, and the card is meant to be shown on another
   * screen or photographed.
   */
  import { encode } from 'uqr';

  let { value, size = 176, label = '' }: { value: string; size?: number; label?: string } = $props();

  const qr = $derived(encode(value));

  // One SVG path of unit squares scaled by the viewBox — far fewer nodes
  // than a rect per dark module on a 25×25+ grid.
  const path = $derived.by(() => {
    let d = '';
    qr.data.forEach((row, y) => {
      row.forEach((dark, x) => {
        if (dark) d += `M${x} ${y}h1v1h-1z`;
      });
    });
    return d;
  });
</script>

<div class="qr-card" role="img" aria-label={label || value}>
  <svg
    viewBox="-4 -4 {qr.size + 8} {qr.size + 8}"
    width={size}
    height={size}
    shape-rendering="crispEdges"
  >
    <rect x="-4" y="-4" width={qr.size + 8} height={qr.size + 8} fill="#ffffff" />
    <path d={path} fill="#111111" />
  </svg>
</div>

<style>
  .qr-card {
    display: inline-block;
    border-radius: 0.5rem;
    overflow: hidden;
  }
</style>
