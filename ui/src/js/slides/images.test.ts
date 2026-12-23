import { describe, expect, it } from 'vitest';
import { fitted, jpegTells, plainPng } from './images';

describe('images', () => {
  it('are scaled down into a box, never up', () => {
    expect(fitted(4000, 2000, 1000, 1000)).toEqual({ w: 1000, h: 500 });
    expect(fitted(100, 50, 1000, 1000)).toEqual({ w: 100, h: 50 });
    expect(fitted(10_000, 1, 100, 100)).toEqual({ w: 100, h: 1 });
  });

  const bytes = (s: string): Uint8Array => Uint8Array.from(s, (c) => c.charCodeAt(0));

  it('photos that tell more than the picture are recognized', () => {
    const jfif = '\xff\xe0\x00\x07JFIF\0';
    const filler = `\xff\xe2\xff\xff${'x'.repeat(65533)}`; // a colour profile, say
    const picture = '\xff\xda\x00\x02....';
    expect(jpegTells(bytes(`\xff\xd8${jfif}${picture}`))).toBe(false);
    expect(jpegTells(bytes(`\xff\xd8${filler}${picture}`))).toBe(false);
    expect(jpegTells(bytes(`\xff\xd8${jfif}\xff\xe1\x00\x08Exif\0\0${picture}`))).toBe(true);
    expect(jpegTells(bytes(`\xff\xd8${filler}${filler}\xff\xe1\x00\x08Exif\0\0${picture}`))).toBe(true);
    expect(jpegTells(bytes('\xff\xd8....'))).toBe(true); // who knows
  });

  it('texts and camera data are left out of a PNG', () => {
    const head = '\x89PNG\r\n\x1a\n';
    const chunk = (type: string, data = ''): string => `\0\0\0${String.fromCharCode(data.length)}${type}${data}CRC.`;
    const kept = [chunk('IHDR', '1234'), chunk('IDAT', 'abc'), chunk('IEND')];
    const all = head + kept[0] + chunk('eXIf', 'GPS') + chunk('iTXt', 'GPS') + kept[1] + chunk('tEXt', 'GPS') + kept[2] + 'GPS';
    expect(plainPng(bytes(all))).toEqual(bytes(head + kept.join('')));
  });
});
