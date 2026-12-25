import type { AssetTransform } from '@/lib/api';

/**
 * Output planning shared with the server. This mirrors `PlanOutput` in
 * internal/imageprocessing/plan.go exactly: the server validates a browser
 * rendition by comparing its header with this plan, and its fallback renderer
 * resizes to the same dimensions.
 */

export const MAX_PIXELS = 40_000_000;
export const MAX_OUTPUT_EDGE = 8192;
export const THUMBNAIL_EDGE = 480;

export const THUMBNAIL_TRANSFORM: AssetTransform = {
  width: THUMBNAIL_EDGE,
  height: THUMBNAIL_EDGE,
};

export type PlanErrorCode =
  | 'invalid_crop'
  | 'invalid_output'
  | 'invalid_rotation';

export class PlanError extends Error {
  readonly code: PlanErrorCode;

  constructor(code: PlanErrorCode) {
    super(code);
    this.name = 'PlanError';
    this.code = code;
  }
}

export type Size = { width: number; height: number };

function withinPixelLimit(width: number, height: number) {
  return width > 0 && height > 0 && width * height <= MAX_PIXELS;
}

function planFit(
  sourceWidth: number,
  sourceHeight: number,
  width: number,
  height: number,
): Size {
  if (
    width < 0 ||
    height < 0 ||
    width > MAX_OUTPUT_EDGE ||
    height > MAX_OUTPUT_EDGE
  ) {
    throw new PlanError('invalid_output');
  }
  if (width === 0 && height === 0) {
    return { width: sourceWidth, height: sourceHeight };
  }
  // A single requested edge is honored exactly; the other edge keeps the
  // source aspect ratio.
  if (width === 0) {
    if (height >= sourceHeight)
      return { width: sourceWidth, height: sourceHeight };
    return {
      width: Math.max(1, Math.round((sourceWidth * height) / sourceHeight)),
      height,
    };
  }
  if (height === 0) {
    if (width >= sourceWidth)
      return { width: sourceWidth, height: sourceHeight };
    return {
      width,
      height: Math.max(1, Math.round((sourceHeight * width) / sourceWidth)),
    };
  }
  if (!withinPixelLimit(width, height)) throw new PlanError('invalid_output');
  const maxWidth = Math.min(width, sourceWidth);
  const maxHeight = Math.min(height, sourceHeight);
  if (sourceWidth <= maxWidth && sourceHeight <= maxHeight) {
    return { width: sourceWidth, height: sourceHeight };
  }
  const sourceAspect = sourceWidth / sourceHeight;
  if (sourceAspect > maxWidth / maxHeight) {
    return {
      width: maxWidth,
      height: Math.max(1, Math.trunc(maxWidth / sourceAspect)),
    };
  }
  return {
    width: Math.max(1, Math.trunc(maxHeight * sourceAspect)),
    height: maxHeight,
  };
}

/**
 * Exact output size of `transform` applied to an image displayed at
 * `width` x `height`: rotate clockwise, flip, crop in the rotated space, then
 * fit within the requested box without upscaling.
 */
export function planOutput(
  width: number,
  height: number,
  transform: AssetTransform,
): Size {
  const rotation = transform.rotation ?? 0;
  if (![0, 90, 180, 270].includes(rotation))
    throw new PlanError('invalid_rotation');
  const requestedWidth = transform.width ?? 0;
  const requestedHeight = transform.height ?? 0;
  if (
    requestedWidth < 0 ||
    requestedHeight < 0 ||
    requestedWidth > MAX_OUTPUT_EDGE ||
    requestedHeight > MAX_OUTPUT_EDGE ||
    (requestedWidth > 0 &&
      requestedHeight > 0 &&
      !withinPixelLimit(requestedWidth, requestedHeight))
  ) {
    throw new PlanError('invalid_output');
  }
  if (width <= 0 || height <= 0) throw new PlanError('invalid_output');

  let size: Size =
    rotation === 90 || rotation === 270
      ? { width: height, height: width }
      : { width, height };
  const crop = transform.crop;
  if (crop) {
    if (
      crop.x < 0 ||
      crop.y < 0 ||
      crop.width <= 0 ||
      crop.height <= 0 ||
      crop.x + crop.width > size.width ||
      crop.y + crop.height > size.height
    ) {
      throw new PlanError('invalid_crop');
    }
    size = { width: crop.width, height: crop.height };
  }
  size = planFit(size.width, size.height, requestedWidth, requestedHeight);
  if (
    !withinPixelLimit(size.width, size.height) ||
    size.width > MAX_OUTPUT_EDGE ||
    size.height > MAX_OUTPUT_EDGE
  ) {
    throw new PlanError('invalid_output');
  }
  return size;
}
