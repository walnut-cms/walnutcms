import type { AssetTransform } from './api';

export type CropperTransformData = {
  x: number;
  y: number;
  width: number;
  height: number;
  rotate: number;
  scaleX: number;
  scaleY: number;
};

type ImageDimensions = {
  width: number;
  height: number;
};

const ROTATIONS = [0, 90, 180, 270] as const;

export type ImageRotation = (typeof ROTATIONS)[number];

function clamp(value: number, minimum: number, maximum: number) {
  return Math.min(maximum, Math.max(minimum, value));
}

function normalizeRotation(value: number): ImageRotation {
  const normalized = ((Math.round(value) % 360) + 360) % 360;
  return ROTATIONS.includes(normalized as ImageRotation)
    ? (normalized as ImageRotation)
    : 0;
}

function orientedDimensions(
  width: number,
  height: number,
  rotation: ImageRotation,
): ImageDimensions {
  return rotation === 90 || rotation === 270
    ? { width: height, height: width }
    : { width, height };
}

function cropBounds(
  data: CropperTransformData,
  sourceWidth?: number | null,
  sourceHeight?: number | null,
): ImageDimensions {
  if (sourceWidth && sourceHeight) {
    return orientedDimensions(
      sourceWidth,
      sourceHeight,
      normalizeRotation(data.rotate),
    );
  }

  return {
    width: Math.max(1, Math.ceil(Math.max(data.width, data.x + data.width))),
    height: Math.max(1, Math.ceil(Math.max(data.height, data.y + data.height))),
  };
}

export function normalizeCropperTransform(
  data: CropperTransformData,
  sourceWidth?: number | null,
  sourceHeight?: number | null,
): AssetTransform {
  const bounds = cropBounds(data, sourceWidth, sourceHeight);
  const rotation = normalizeRotation(data.rotate);
  const x = clamp(Math.round(data.x), 0, Math.max(0, bounds.width - 1));
  const y = clamp(Math.round(data.y), 0, Math.max(0, bounds.height - 1));
  const width = clamp(Math.round(data.width), 1, bounds.width - x);
  const height = clamp(Math.round(data.height), 1, bounds.height - y);
  const flipHorizontal = data.scaleX < 0;
  const flipVertical = data.scaleY < 0;
  const rotatedQuarterTurn = rotation === 90 || rotation === 270;

  return {
    crop: { x, y, width, height },
    rotation,
    flip_horizontal: rotatedQuarterTurn ? flipVertical : flipHorizontal,
    flip_vertical: rotatedQuarterTurn ? flipHorizontal : flipVertical,
  };
}
