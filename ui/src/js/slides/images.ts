// Images of a presentation: made fit for the server here (PNG, JPEG or GIF,
// not too large), stored there under their hash, and shown from there.
import { t } from './strings';


export interface StoredImage {
  hash: string;
  width: number;
  height: number;
}

// ImageError is a message for the person who chose the image.
export class ImageError extends Error {}

const MAX_BYTES = 4_000_000; // maxAsset in lib/api/slidesio/assets.go
const MAX_SIDE = 3840;
const MAX_PIXELS = 100_000_000; // maxPixels there

export const assetUrl = (hash: string): string =>
  new URL(`${location.pathname.slice(location.pathname.lastIndexOf('/') + 1)}/assets/${hash}`, location.href).href;

// imageFiles are the images among what was dropped, pasted or chosen.
export const imageFiles = (data: { files: FileList | null } | null): File[] =>
  Array.from(data?.files ?? []).filter((f) => f.type.startsWith('image/'));

// sniff tells the format from the bytes; a name or type may be wrong.
const sniff = (b: Uint8Array): string => {
  const starts = (...head: number[]): boolean => head.every((v, i) => b[i] === v);
  if (starts(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)) return 'image/png';
  if (starts(0xff, 0xd8, 0xff)) return 'image/jpeg';
  if (starts(0x47, 0x49, 0x46, 0x38)) return 'image/gif';
  return '';
};

// jpegTells: a photo with camera data (Exif, XMP, IPTC, further pictures) -
// where it was taken, and that it is to be turned, which not every program
// heeds. What cannot be followed counts as such.
export const jpegTells = (b: Uint8Array): boolean => {
  let i = 2;
  while (i + 3 < b.length) {
    if (b[i] !== 0xff) return true;
    const marker = b[i + 1];
    if (marker === 0xff) {
      i++; // padding
      continue;
    }
    if (marker === 0xda) return false; // the picture itself
    if (marker === 0xe1 || marker === 0xed) return true;
    if (marker === 0xe2 && b[i + 4] === 0x4d && b[i + 5] === 0x50 && b[i + 6] === 0x46) return true; // MPF
    i += 2 + b[i + 2] * 256 + b[i + 3];
  }
  return true;
};

// plainPng leaves out the texts and camera data of a PNG, and what comes
// after its end. The picture stays as it is, moving ones too.
export const plainPng = (b: Uint8Array): Uint8Array<ArrayBuffer> => {
  const view = new DataView(b.buffer, b.byteOffset, b.byteLength);
  const out = new Uint8Array(b.length);
  out.set(b.subarray(0, 8));
  let n = 8;
  for (let i = 8; i + 12 <= b.length; ) {
    const end = i + 12 + view.getUint32(i);
    if (end > b.length) break; // cut off
    const type = String.fromCharCode(...b.subarray(i + 4, i + 8));
    if (!['eXIf', 'tEXt', 'zTXt', 'iTXt'].includes(type)) {
      out.set(b.subarray(i, end), n);
      n += end - i;
    }
    if (type === 'IEND') break;
    i = end;
  }
  return out.slice(0, n);
};

// fitted scales a size down (never up) into a box.
export const fitted = (w: number, h: number, maxW: number, maxH: number): { w: number; h: number } => {
  const k = Math.min(1, maxW / w, maxH / h);
  return { w: Math.max(1, Math.round(w * k)), h: Math.max(1, Math.round(h * k)) };
};

// prepareImage gives the file as it is where the server takes it, but for
// texts in it; else draws it again: other formats, photos with camera data,
// large files.
async function prepareImage(file: File): Promise<Blob> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  const format = sniff(bytes);
  const source = new Blob([format === 'image/png' ? plainPng(bytes) : bytes], { type: format || file.type });

  const url = URL.createObjectURL(source);
  try {
    const img = new Image();
    img.src = url;
    try {
      await img.decode(); // also tells a damaged file
    } catch {
      throw new ImageError(t('slides.image.unreadable', 'The browser cannot read "{{name}}".', { name: file.name }));
    }
    const fits = source.size <= MAX_BYTES && img.naturalWidth * img.naturalHeight <= MAX_PIXELS;
    if (fits && format && !(format === 'image/jpeg' && jpegTells(bytes))) return source;
    // Drawing would keep only the first picture of an animation.
    if (format === 'image/gif') throw new ImageError(t('slides.image.gif', 'This GIF is too large. Up to 4 MB work.'));

    const type = format === 'image/jpeg' ? 'image/jpeg' : 'image/png';
    let side = MAX_SIDE;
    for (let i = 0; i < 6; i++, side *= 0.7) {
      // An SVG may come without a size of its own.
      const { w, h } = fitted(img.naturalWidth || 1200, img.naturalHeight || 900, side, side);
      const canvas = document.createElement('canvas');
      canvas.width = w;
      canvas.height = h;
      canvas.getContext('2d')?.drawImage(img, 0, 0, w, h);
      const blob = await new Promise<Blob | null>((done) => canvas.toBlob(done, type, 0.9));
      if (blob && blob.size <= MAX_BYTES) return blob;
    }
    throw new ImageError(t('slides.image.tooLarge', '"{{name}}" is too large.', { name: file.name }));
  } finally {
    URL.revokeObjectURL(url);
  }
}

export async function uploadImage(file: File): Promise<StoredImage> {
  const body = await prepareImage(file);
  let res: Response;
  try {
    res = await fetch(assetUrl('').replace(/\/$/, ''), { method: 'POST', body, headers: { 'Content-Type': body.type }, credentials: 'same-origin' });
  } catch {
    throw new ImageError(t('slides.image.notSent', 'The image could not be sent. Try again when you are connected.'));
  }
  if (res.ok) return (await res.json()) as StoredImage;
  switch (res.status) {
    case 403:
      throw new ImageError(t('slides.image.forbidden', 'You may not add images here.'));
    case 413:
      throw new ImageError(t('slides.image.tooLarge', '"{{name}}" is too large.', { name: file.name }));
    case 507:
      throw new ImageError(t('slides.image.full', 'The images of this presentation take too much space together.'));
    default:
      throw new ImageError(t('slides.image.failed', '"{{name}}" could not be added.', { name: file.name }));
  }
}
