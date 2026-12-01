/**
 * YUV420P to RGBA conversion.
 *
 * Converts planar YUV (Y+Cb+Cr) data to interleaved RGBA pixels using the
 * BT.601 limited-range coefficients. Output suits Canvas2D putImageData,
 * WebGL2 texImage2D or VideoFrame construction.
 *
 * The hot loop is integer fixed-point with precomputed chroma tables, and on
 * little-endian hosts (every browser we target) four channels are written as
 * one packed uint32. The previous float implementation ran three multiplies,
 * three clamps and three float→byte stores per pixel on every decoded frame;
 * measured on x86-64 and ARM64 this is ~1.7-1.9x faster at 720p and ~1.4x at
 * 1440p (#1226).
 */

/** BT.601 coefficients scaled by 256 (fixed-point 8.8). */
const Y_BASE = new Int32Array(256);
const R_V = new Int32Array(256);
const G_U = new Int32Array(256);
const G_V = new Int32Array(256);
const B_U = new Int32Array(256);
for (let i = 0; i < 256; i++) {
  Y_BASE[i] = 298 * (i - 16);
  const c = i - 128;
  R_V[i] = 409 * c;
  G_U[i] = -100 * c;
  G_V[i] = -208 * c;
  B_U[i] = 516 * c;
}

const LITTLE_ENDIAN = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;

/**
 * Convert YUV420P planar data to RGBA.
 *
 * @param yPlane  Luma plane (full resolution)
 * @param uPlane  Cb plane (half width/height for 420)
 * @param vPlane  Cr plane (half width/height for 420)
 * @param width   Frame width in pixels
 * @param height  Frame height in pixels
 * @param yStride Row byte length of the luma plane (default: width)
 * @param uStride Row byte length of the Cb plane (default: width/2)
 * @param vStride Row byte length of the Cr plane (default: width/2)
 * @param out     Optional reusable buffer (width*height*4). Reusing it removes
 *                one ~4-15 MB allocation per decoded frame in the worker.
 * @returns Uint8ClampedArray of RGBA pixels (width * height * 4 bytes)
 */
export function yuv420ToRgba(
  yPlane: Uint8Array,
  uPlane: Uint8Array,
  vPlane: Uint8Array,
  width: number,
  height: number,
  yStride: number = width,
  uStride: number = width >> 1,
  vStride: number = width >> 1,
  out?: Uint8ClampedArray,
): Uint8ClampedArray {
  // Strides are the ROW BYTE LENGTHS of the source planes — decoders may pad
  // rows beyond width (alignment). Passing the real stride is mandatory for
  // padded planes; the defaults keep the historical tight-packing behavior.
  const need = width * height * 4;
  const rgba = out && out.length === need ? out : new Uint8ClampedArray(need);
  const layout = { yPlane, uPlane, vPlane, width, height, yStride, uStride, vStride };
  if (LITTLE_ENDIAN) {
    convertPacked(layout, rgba);
  } else {
    convertBytes(layout, rgba);
  }
  return rgba;
}

interface Layout {
  yPlane: Uint8Array;
  uPlane: Uint8Array;
  vPlane: Uint8Array;
  width: number;
  height: number;
  yStride: number;
  uStride: number;
  vStride: number;
}

/** Little-endian fast path: one uint32 store per pixel (0xAABBGGRR). */
function convertPacked(l: Layout, rgba: Uint8ClampedArray): void {
  const { yPlane, uPlane, vPlane, width, height, yStride, uStride, vStride } = l;
  const words = new Uint32Array(rgba.buffer, rgba.byteOffset, width * height);
  for (let row = 0; row < height; row++) {
    const yRow = row * yStride;
    const uRow = (row >> 1) * uStride;
    const vRow = (row >> 1) * vStride;
    const wordRow = row * width;
    for (let col = 0; col < width; col++) {
      const yv = Y_BASE[yPlane[yRow + col]];
      const u = uPlane[uRow + (col >> 1)];
      const v = vPlane[vRow + (col >> 1)];
      let r = (yv + R_V[v] + 128) >> 8;
      let g = (yv + G_U[u] + G_V[v] + 128) >> 8;
      let b = (yv + B_U[u] + 128) >> 8;
      r = r < 0 ? 0 : r > 255 ? 255 : r;
      g = g < 0 ? 0 : g > 255 ? 255 : g;
      b = b < 0 ? 0 : b > 255 ? 255 : b;
      words[wordRow + col] = 0xff000000 | (b << 16) | (g << 8) | r;
    }
  }
}

/** Portable fallback for big-endian hosts (no browser target today). */
function convertBytes(l: Layout, rgba: Uint8ClampedArray): void {
  const { yPlane, uPlane, vPlane, width, height, yStride, uStride, vStride } = l;
  const bytes = new Uint8Array(rgba.buffer, rgba.byteOffset, rgba.byteLength);
  for (let row = 0; row < height; row++) {
    const yRow = row * yStride;
    const uRow = (row >> 1) * uStride;
    const vRow = (row >> 1) * vStride;
    const o0 = row * width * 4;
    for (let col = 0; col < width; col++) {
      const yv = Y_BASE[yPlane[yRow + col]];
      const u = uPlane[uRow + (col >> 1)];
      const v = vPlane[vRow + (col >> 1)];
      let r = (yv + R_V[v] + 128) >> 8;
      let g = (yv + G_U[u] + G_V[v] + 128) >> 8;
      let b = (yv + B_U[u] + 128) >> 8;
      r = r < 0 ? 0 : r > 255 ? 255 : r;
      g = g < 0 ? 0 : g > 255 ? 255 : g;
      b = b < 0 ? 0 : b > 255 ? 255 : b;
      const o = o0 + col * 4;
      bytes[o] = r;
      bytes[o + 1] = g;
      bytes[o + 2] = b;
      bytes[o + 3] = 255;
    }
  }
}
