// Canvas backing-store sizing.
//
// The players used to give every <canvas> the full decoded frame size (often
// 2K/4K) even when the tile on screen is a few hundred pixels wide. The GPU
// then rasterised millions of pixels per frame and the browser downscaled the
// result with CSS. On a wall of many tiles that is the dominant GPU cost, and
// on a Raspberry Pi-class box it saturates the device.
//
// Render at the size actually displayed (times the device pixel ratio, capped)
// and never above the source resolution. The CSS box keeps its own aspect via
// object-fit: contain, so the picture is still undistorted.

export interface PixelSize {
  width: number;
  height: number;
}

export interface RenderSizeOptions {
  /** Device pixel ratio; defaults to 1. */
  dpr?: number;
  /** Upper bound for the ratio; defaults to 2 (wall mode passes 1). */
  maxDpr?: number;
}

export const RENDER_DPR_CAP_DEFAULT = 2;

/**
 * Fit a source frame into a CSS box for the canvas backing store.
 * Returns the source size when the box is unknown, and never upscales.
 */
export function fitRenderSize(source: PixelSize, box: PixelSize, opts: RenderSizeOptions = {}): PixelSize {
  const sw = Math.max(1, Math.floor(source.width));
  const sh = Math.max(1, Math.floor(source.height));
  const bw = box.width;
  const bh = box.height;
  if (!(bw > 0) || !(bh > 0)) return { width: sw, height: sh };

  const maxDpr = opts.maxDpr && opts.maxDpr > 0 ? opts.maxDpr : RENDER_DPR_CAP_DEFAULT;
  const dpr = Math.min(Math.max(opts.dpr ?? 1, 0.5), maxDpr);
  const scale = Math.min((bw * dpr) / sw, (bh * dpr) / sh);
  if (scale >= 1) return { width: sw, height: sh };
  return {
    width: Math.max(1, Math.round(sw * scale)),
    height: Math.max(1, Math.round(sh * scale)),
  };
}
