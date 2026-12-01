/**
 * Pack libde265's three planes into the tight I420 layout VideoFrame expects
 * (#1226).
 *
 * Decoders may pad rows; VideoFrame's I420 constructor takes one contiguous
 * buffer with no stride information, so padded rows must be copied plane by
 * plane. The copy is ~1.5 bytes/pixel — a third of the RGBA conversion it
 * replaces — and skips the per-pixel colour maths entirely.
 */
export function packI420(
  yPlane: Uint8Array,
  uPlane: Uint8Array,
  vPlane: Uint8Array,
  width: number,
  height: number,
  yStride: number = width,
  uStride: number = width >> 1,
  vStride: number = width >> 1,
): Uint8Array {
  if (width <= 0 || height <= 0 || (width & 1) !== 0 || (height & 1) !== 0) {
    throw new Error('i420: width and height must be positive even numbers');
  }
  const cw = width >> 1;
  const ch = height >> 1;
  const out = new Uint8Array(width * height + 2 * cw * ch);
  let o = 0;
  for (let row = 0; row < height; row++) {
    const src = row * yStride;
    out.set(yPlane.subarray(src, src + width), o);
    o += width;
  }
  for (let row = 0; row < ch; row++) {
    const src = row * uStride;
    out.set(uPlane.subarray(src, src + cw), o);
    o += cw;
  }
  for (let row = 0; row < ch; row++) {
    const src = row * vStride;
    out.set(vPlane.subarray(src, src + cw), o);
    o += cw;
  }
  return out;
}
