import { describe, expect, it } from 'vitest';
import { fitted, hasExif } from './images';

describe('images', () => {
  it('are scaled down into a box, never up', () => {
    expect(fitted(4000, 2000, 1000, 1000)).toEqual({ w: 1000, h: 500 });
    expect(fitted(100, 50, 1000, 1000)).toEqual({ w: 100, h: 50 });
    expect(fitted(10_000, 1, 100, 100)).toEqual({ w: 100, h: 1 });
  });

  it('camera data is recognized', () => {
    const bytes = (s: string): Uint8Array => Uint8Array.from(s, (c) => c.charCodeAt(0));
    expect(hasExif(bytes('\xff\xd8\xff\xe1\x00\x20Exif\0\0MM'))).toBe(true);
    expect(hasExif(bytes('\xff\xd8\xff\xe0\x00\x10JFIF\0\0'))).toBe(false);
    expect(hasExif(bytes('Exif'))).toBe(false);
  });
});
