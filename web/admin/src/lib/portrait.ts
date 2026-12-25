import { ApiError, describe } from '../api/client';
import { t } from '../i18n';

// A person's picture as the panel sends it: a teacher's portrait (spec
// 37.10, results/Portraits.tsx) and an employee's photo (spec 44, the
// Employees page), the same dark studio for everyone. A picture chosen in
// the browser is cropped to 3 by 4 (the middle, a little above) and sent as a
// JPEG of at most 960 by 1280.

const W = 960;
const H = 1280;
const MAX_BYTES = 512 * 1024;

/** What went wrong with a picture, in words: the API's codes, or the browser's own trouble. */
export function photoProblem(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === 'photo_too_large') return t('The picture is too large, even made smaller.');
    if (e.code === 'invalid_photo') return t('That isn’t a picture SATMAKON can use.');
    return describe(e);
  }
  return e instanceof Error ? e.message : t('The picture couldn’t be read.');
}

/** The picture cropped to 3 by 4 (the middle, a little above) as a JPEG of at most 960 by 1280 and 512 KB. */
export async function portraitJpeg(file: File): Promise<Blob> {
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file);
  } catch {
    throw new Error(t('That isn’t a picture the browser can open (JPEG, PNG or WebP).'));
  }
  const ratio = W / H;
  let sw = bitmap.width;
  let sh = bitmap.height;
  if (sw / sh > ratio) sw = Math.round(sh * ratio);
  else sh = Math.round(sw / ratio);
  const sx = Math.round((bitmap.width - sw) / 2);
  const sy = Math.round((bitmap.height - sh) * 0.35);
  const scale = Math.min(1, W / sw);
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(sw * scale);
  canvas.height = Math.round(sh * scale);
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error(t('The browser can’t draw the picture.'));
  ctx.imageSmoothingQuality = 'high';
  ctx.drawImage(bitmap, sx, sy, sw, sh, 0, 0, canvas.width, canvas.height);
  bitmap.close();
  for (const quality of [0.88, 0.8, 0.7, 0.6]) {
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/jpeg', quality));
    if (blob && blob.size <= MAX_BYTES) return blob;
  }
  throw new Error(t('The picture is too large, even made smaller.'));
}
