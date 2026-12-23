// Images of a presentation: made fit for the server here (PNG, JPEG or GIF,
// not too large), stored there under their hash, and shown from there.

export interface StoredImage {
  hash: string;
  width: number;
  height: number;
}

// ImageError is a message for the person who chose the image.
export class ImageError extends Error {}

const MAX_BYTES = 4_000_000; // maxAsset in lib/api/slidesio/assets.go
const MAX_SIDE = 3840;
const KEPT = ['image/png', 'image/jpeg', 'image/gif'];

export const assetUrl = (hash: string): string =>
  new URL(`${location.pathname.slice(location.pathname.lastIndexOf('/') + 1)}/assets/${hash}`, location.href).href;

// imageFiles are the images among what was dropped, pasted or chosen.
export const imageFiles = (data: { files: FileList | null } | null): File[] =>
  Array.from(data?.files ?? []).filter((f) => f.type.startsWith('image/'));

// hasExif: a photo with camera data - where it was taken, and that it is to
// be turned, which not every program heeds.
export const hasExif = (head: Uint8Array): boolean => {
  for (let i = 0; i + 5 < head.length; i++) {
    if (head[i] === 0x45 && head[i + 1] === 0x78 && head[i + 2] === 0x69 && head[i + 3] === 0x66 && head[i + 4] === 0 && head[i + 5] === 0) return true;
  }
  return false;
};

// fitted scales a size down (never up) into a box.
export const fitted = (w: number, h: number, maxW: number, maxH: number): { w: number; h: number } => {
  const k = Math.min(1, maxW / w, maxH / h);
  return { w: Math.max(1, Math.round(w * k)), h: Math.max(1, Math.round(h * k)) };
};

// prepareImage gives the file as it is where the server takes it, else draws
// it again: other formats, photos with camera data, large files.
async function prepareImage(file: File): Promise<Blob> {
  const exif = file.type === 'image/jpeg' && hasExif(new Uint8Array(await file.slice(0, 65536).arrayBuffer()));
  if (KEPT.includes(file.type) && file.size <= MAX_BYTES && !exif) return file;
  // Drawing would keep only the first picture of an animation.
  if (file.type === 'image/gif') throw new ImageError('This GIF is too large. Up to 4 MB work.');

  const url = URL.createObjectURL(file);
  try {
    const img = new Image();
    img.src = url;
    try {
      await img.decode();
    } catch {
      throw new ImageError(`The browser cannot read "${file.name}".`);
    }
    const type = file.type === 'image/jpeg' ? 'image/jpeg' : 'image/png';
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
    throw new ImageError(`"${file.name}" is too large.`);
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
    throw new ImageError('The image could not be sent. Try again when you are connected.');
  }
  if (res.ok) return (await res.json()) as StoredImage;
  switch (res.status) {
    case 403:
      throw new ImageError('You may not add images here.');
    case 413:
      throw new ImageError(`"${file.name}" is too large.`);
    case 507:
      throw new ImageError('The images of this presentation take too much space together.');
    default:
      throw new ImageError(`"${file.name}" could not be added.`);
  }
}
