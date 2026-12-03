import { describe, expect, it } from 'vitest';
import { packI420 } from './i420';

describe('packI420 (#1226)', () => {
  it('pads away row strides into the tight I420 layout', () => {
    // 4x2 picture, y stride 6 (2 poison bytes per row), u/v stride 3.
    const y = new Uint8Array(12).fill(0xee);
    const u = new Uint8Array(3).fill(0xee);
    const v = new Uint8Array(3).fill(0xee);
    for (let row = 0; row < 2; row++) {
      y[row * 6 + 0] = 10 + row * 10;
      y[row * 6 + 1] = 11 + row * 10;
      y[row * 6 + 2] = 12 + row * 10;
      y[row * 6 + 3] = 13 + row * 10;
    }
    u[0] = 100;
    u[1] = 101;
    v[0] = 200;
    v[1] = 201;

    const out = packI420(y, u, v, 4, 2, 6, 3, 3);
    expect(out.length).toBe(4 * 2 + 2 * 2 * 1);
    expect(Array.from(out.slice(0, 8))).toEqual([10, 11, 12, 13, 20, 21, 22, 23]);
    expect(Array.from(out.slice(8, 10))).toEqual([100, 101]);
    expect(Array.from(out.slice(10, 12))).toEqual([200, 201]);
  });

  it('handles tight strides', () => {
    const y = Uint8Array.from([1, 2, 3, 4]);
    const u = Uint8Array.from([5]);
    const v = Uint8Array.from([6]);
    expect(Array.from(packI420(y, u, v, 2, 2))).toEqual([1, 2, 3, 4, 5, 6]);
  });

  it('rejects odd dimensions', () => {
    expect(() => packI420(new Uint8Array(4), new Uint8Array(1), new Uint8Array(1), 3, 2)).toThrow();
  });
});
