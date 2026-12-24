// Wall fit (#kiosk): pick the grid shape that fills a screen with the
// largest possible 16:9 tiles, then letterbox the whole wall inside the
// viewport. Pure math so it is unit-testable and works for any display size
// (TV, touch panel, portrait signage) without stretching a single tile.
//
// The existing wall layouts use responsive Tailwind tiers tuned for a
// browser window; a dedicated screen has a fixed viewport and no scrolling,
// so it needs an explicit plan instead.

export interface Size {
  width: number;
  height: number;
}

export interface WallFitPhotoGeometry {
  /** Grid columns of the photo-wall template. */
  cols: number;
  /** Estimated grid rows (featured 2x2 tiles occupy 3 extra cells each). */
  rows: number;
}

export interface WallFitOptions {
  /** Number of visible cameras (0 = nothing to lay out). */
  count: number;
  /** Available screen size in CSS pixels. */
  viewport: Size;
  /** Chrome reserved at the top (header) in CSS pixels. */
  insetTop?: number;
  /** Chrome reserved at the bottom in CSS pixels. */
  insetBottom?: number;
  /** Horizontal margin on each side in CSS pixels. */
  insetX?: number;
  /** Grid gap in CSS pixels. */
  gap?: number;
  /** Tile aspect ratio (width / height); default 16:9. */
  tileAspect?: number;
  /** Photo-wall geometry when that layout is active (featured tiles span 2x2). */
  photoWall?: WallFitPhotoGeometry | null;
  /** A single expanded camera: the grid is one tile. */
  expanded?: boolean;
}

export interface WallFit {
  cols: number;
  rows: number;
  cellWidth: number;
  cellHeight: number;
  /** Total wall size including gaps. */
  width: number;
  height: number;
  /** Offset of the wall inside the viewport (already includes the insets). */
  left: number;
  top: number;
}

export const WALL_TILE_ASPECT = 16 / 9;
export const WALL_GAP_DEFAULT = 12;

const EMPTY: WallFit = {
  cols: 0,
  rows: 0,
  cellWidth: 0,
  cellHeight: 0,
  width: 0,
  height: 0,
  left: 0,
  top: 0,
};

/**
 * Compute the wall plan. For a classic grid every column count is a
 * candidate; the one whose resulting tile area is largest wins, which
 * naturally produces 3x3 on a 16:9 screen for 9 cameras, 4x3 for 12, and a
 * single column on a portrait screen. Photo-wall templates keep their
 * declared geometry and only get scaled to fit.
 */
export function computeWallFit(opts: WallFitOptions): WallFit {
  const count = Math.max(0, Math.floor(opts.count));
  const vw = opts.viewport?.width ?? 0;
  const vh = opts.viewport?.height ?? 0;
  if (count <= 0 || !(vw > 0) || !(vh > 0)) return { ...EMPTY };

  const insetX = Math.max(0, opts.insetX ?? 0);
  const insetTop = Math.max(0, opts.insetTop ?? 0);
  const insetBottom = Math.max(0, opts.insetBottom ?? 0);
  const gap = Math.max(0, opts.gap ?? WALL_GAP_DEFAULT);
  const aspect = opts.tileAspect && opts.tileAspect > 0 ? opts.tileAspect : WALL_TILE_ASPECT;
  const availW = Math.max(1, vw - insetX * 2);
  const availH = Math.max(1, vh - insetTop - insetBottom);

  const candidates: Array<{ cols: number; rows: number }> = [];
  if (opts.expanded) {
    candidates.push({ cols: 1, rows: 1 });
  } else if (opts.photoWall && opts.photoWall.cols > 0 && opts.photoWall.rows > 0) {
    candidates.push({
      cols: Math.max(1, Math.floor(opts.photoWall.cols)),
      rows: Math.max(1, Math.floor(opts.photoWall.rows)),
    });
  } else {
    for (let cols = 1; cols <= count; cols++) candidates.push({ cols, rows: Math.ceil(count / cols) });
  }

  let best: { cols: number; rows: number; w: number; h: number; score: number } | null = null;
  for (const c of candidates) {
    const maxW = (availW - gap * (c.cols - 1)) / c.cols;
    const maxH = (availH - gap * (c.rows - 1)) / c.rows;
    if (!(maxW > 0) || !(maxH > 0)) continue;
    let w = maxW;
    let h = maxH;
    if (w / h > aspect) w = h * aspect;
    else h = w / aspect;
    const score = w * h;
    if (!best || score > best.score) best = { ...c, w, h, score };
  }
  if (!best) return { ...EMPTY, cols: 1, rows: 1 };

  const width = best.cols * best.w + gap * (best.cols - 1);
  const height = best.rows * best.h + gap * (best.rows - 1);
  return {
    cols: best.cols,
    rows: best.rows,
    cellWidth: best.w,
    cellHeight: best.h,
    width,
    height,
    left: insetX + (availW - width) / 2,
    top: insetTop + (availH - height) / 2,
  };
}
