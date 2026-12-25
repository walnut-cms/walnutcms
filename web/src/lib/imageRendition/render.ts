import type { AssetTransform } from '@/lib/api';
import { planOutput, type Size } from './plan';

/**
 * Renders a transform the way the server's fallback renderer does: rotate
 * clockwise, flip, crop in the rotated space, then resize to the shared plan,
 * re-encoding in the source format. Runs inside a dedicated worker.
 */

/** Formats the browser renders. GIF has no browser encoder and uses the server. */
export const BROWSER_RENDERABLE_TYPES = [
  'image/jpeg',
  'image/png',
  'image/webp',
  'image/avif',
] as const;

// Encoder settings match the server (internal/imageprocessing/image.go).
const JPEG_QUALITY = 0.85;
const WEBP_QUALITY = 82;
const AVIF_QUALITY = 60;

// Safari caps canvas area near 16.7 MP. Larger outputs use the server.
export const MAX_CANVAS_PIXELS = 16_777_216;

export type RenderRequest = {
  /** An uploaded file, or an original already decoded on the main thread. */
  source: Blob | ImageBitmap;
  mimeType: string;
  transform: AssetTransform;
  /** Display size the server recorded; decoding must agree with it. */
  expectedSource?: Size;
};

export type RenderResponse =
  | { ok: true; blob: Blob }
  | { ok: false; message: string };

/** The browser cannot produce this rendition; the server renders it instead. */
export class RenditionUnavailableError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'RenditionUnavailableError';
  }
}

function canvasContext(canvas: OffscreenCanvas) {
  const context = canvas.getContext('2d');
  if (!context) throw new RenditionUnavailableError('canvas is unavailable');
  context.imageSmoothingEnabled = true;
  context.imageSmoothingQuality = 'high';
  return context;
}

function createCanvas(size: Size) {
  if (size.width * size.height > MAX_CANVAS_PIXELS) {
    throw new RenditionUnavailableError(
      'rendition exceeds the browser canvas limit',
    );
  }
  return new OffscreenCanvas(size.width, size.height);
}

/** Draws the rotated, flipped, and cropped source at `target` size. */
function drawTransformed(
  bitmap: ImageBitmap,
  transform: AssetTransform,
  target: Size,
) {
  const rotation = transform.rotation ?? 0;
  const quarterTurn = rotation === 90 || rotation === 270;
  const rotated = quarterTurn
    ? { width: bitmap.height, height: bitmap.width }
    : { width: bitmap.width, height: bitmap.height };
  const crop = transform.crop ?? { x: 0, y: 0, ...rotated };

  const canvas = createCanvas(target);
  const context = canvasContext(canvas);
  // Canvas transforms compose so the last call applies to source pixels
  // first: rotate, then flip, then crop and scale into the target.
  context.scale(target.width / crop.width, target.height / crop.height);
  context.translate(-crop.x, -crop.y);
  if (transform.flip_horizontal) {
    context.translate(rotated.width, 0);
    context.scale(-1, 1);
  }
  if (transform.flip_vertical) {
    context.translate(0, rotated.height);
    context.scale(1, -1);
  }
  if (rotation === 90) {
    context.translate(bitmap.height, 0);
    context.rotate(Math.PI / 2);
  } else if (rotation === 180) {
    context.translate(bitmap.width, bitmap.height);
    context.rotate(Math.PI);
  } else if (rotation === 270) {
    context.translate(0, bitmap.width);
    context.rotate(-Math.PI / 2);
  }
  context.drawImage(bitmap, 0, 0);
  return canvas;
}

function halveToward(size: Size, target: Size): Size {
  return {
    width: Math.max(target.width, Math.ceil(size.width / 2)),
    height: Math.max(target.height, Math.ceil(size.height / 2)),
  };
}

/**
 * Produces the output canvas. Large reductions halve in steps so every draw
 * scales by at most 2x, which keeps browser resampling close to the server's
 * Lanczos filter and bounds intermediate canvas size.
 */
function renderCanvas(
  bitmap: ImageBitmap,
  transform: AssetTransform,
  output: Size,
) {
  const rotation = transform.rotation ?? 0;
  const quarterTurn = rotation === 90 || rotation === 270;
  const crop = transform.crop ?? {
    width: quarterTurn ? bitmap.height : bitmap.width,
    height: quarterTurn ? bitmap.width : bitmap.height,
  };
  let size = halveToward({ width: crop.width, height: crop.height }, output);
  let canvas = drawTransformed(bitmap, transform, size);
  while (size.width !== output.width || size.height !== output.height) {
    size = halveToward(size, output);
    const next = createCanvas(size);
    canvasContext(next).drawImage(canvas, 0, 0, size.width, size.height);
    canvas.width = 0;
    canvas = next;
  }
  return canvas;
}

async function encode(
  canvas: OffscreenCanvas,
  mimeType: string,
): Promise<Blob> {
  if (mimeType === 'image/jpeg' || mimeType === 'image/png') {
    const blob = await canvas.convertToBlob({
      type: mimeType,
      ...(mimeType === 'image/jpeg' ? { quality: JPEG_QUALITY } : {}),
    });
    if (blob.type !== mimeType)
      throw new RenditionUnavailableError(`browser cannot encode ${mimeType}`);
    return blob;
  }
  const pixels = canvasContext(canvas).getImageData(
    0,
    0,
    canvas.width,
    canvas.height,
  );
  if (mimeType === 'image/webp') {
    const { default: encodeWebP } = await import('@jsquash/webp/encode');
    return new Blob([await encodeWebP(pixels, { quality: WEBP_QUALITY })], {
      type: mimeType,
    });
  }
  if (mimeType === 'image/avif') {
    const { default: encodeAVIF } = await import('@jsquash/avif/encode');
    return new Blob([await encodeAVIF(pixels, { quality: AVIF_QUALITY })], {
      type: mimeType,
    });
  }
  throw new RenditionUnavailableError(`browser cannot encode ${mimeType}`);
}

export async function render(request: RenderRequest): Promise<Blob> {
  if (
    !(BROWSER_RENDERABLE_TYPES as readonly string[]).includes(request.mimeType)
  ) {
    throw new RenditionUnavailableError(
      `browser cannot render ${request.mimeType}`,
    );
  }
  let bitmap: ImageBitmap;
  if (request.source instanceof Blob) {
    try {
      bitmap = await createImageBitmap(request.source, {
        imageOrientation: 'from-image',
      });
    } catch {
      throw new RenditionUnavailableError('browser cannot decode this image');
    }
  } else {
    bitmap = request.source;
  }
  try {
    const expected = request.expectedSource;
    if (
      expected &&
      (bitmap.width !== expected.width || bitmap.height !== expected.height)
    ) {
      // Orientation metadata was read differently than on the server.
      throw new RenditionUnavailableError(
        'decoded size differs from the stored image',
      );
    }
    const output = planOutput(bitmap.width, bitmap.height, request.transform);
    const canvas = renderCanvas(bitmap, request.transform, output);
    const blob = await encode(canvas, request.mimeType);
    // The worker outlives this image, so release the pixels now.
    canvas.width = 0;
    return blob;
  } finally {
    bitmap.close();
  }
}
