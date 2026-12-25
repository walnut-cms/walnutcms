import { describe, expect, it } from 'vitest';
import type { AssetTransform } from '@/lib/api';
import { PlanError, planOutput, THUMBNAIL_TRANSFORM } from './plan';

// Mirrors TestPlanOutputMatchesBrowserRendererCases in
// internal/imageprocessing/image_test.go. Both renderers must agree exactly.
const cases: Array<{
  name: string;
  width: number;
  height: number;
  transform: AssetTransform;
  want: { width: number; height: number } | PlanError['code'];
}> = [
  {
    name: 'identity',
    width: 1200,
    height: 800,
    transform: {},
    want: { width: 1200, height: 800 },
  },
  {
    name: 'thumbnail landscape',
    width: 4000,
    height: 3000,
    transform: THUMBNAIL_TRANSFORM,
    want: { width: 480, height: 360 },
  },
  {
    name: 'thumbnail portrait',
    width: 3000,
    height: 4000,
    transform: THUMBNAIL_TRANSFORM,
    want: { width: 360, height: 480 },
  },
  {
    name: 'thumbnail truncates',
    width: 1000,
    height: 333,
    transform: THUMBNAIL_TRANSFORM,
    want: { width: 480, height: 159 },
  },
  {
    name: 'thumbnail never upscales',
    width: 40,
    height: 20,
    transform: THUMBNAIL_TRANSFORM,
    want: { width: 40, height: 20 },
  },
  {
    name: 'width only rounds height',
    width: 1001,
    height: 667,
    transform: { width: 500 },
    want: { width: 500, height: 333 },
  },
  {
    name: 'height only',
    width: 1600,
    height: 900,
    transform: { height: 450 },
    want: { width: 800, height: 450 },
  },
  {
    name: 'rotation swaps axes',
    width: 1600,
    height: 900,
    transform: { rotation: 90, width: 300 },
    want: { width: 300, height: 533 },
  },
  {
    name: 'crop then fit',
    width: 2400,
    height: 1600,
    transform: {
      crop: { x: 0, y: 125, width: 2400, height: 1350 },
      width: 1600,
    },
    want: { width: 1600, height: 900 },
  },
  {
    name: 'crop uses rotated space',
    width: 900,
    height: 1600,
    transform: {
      rotation: 270,
      crop: { x: 100, y: 0, width: 1500, height: 900 },
    },
    want: { width: 1500, height: 900 },
  },
  {
    name: 'crop outside',
    width: 100,
    height: 100,
    transform: { crop: { x: 90, y: 0, width: 20, height: 10 } },
    want: 'invalid_crop',
  },
  {
    name: 'edge limit',
    width: 10000,
    height: 100,
    transform: {},
    want: 'invalid_output',
  },
  {
    name: 'requested edge limit',
    width: 100,
    height: 100,
    transform: { width: 8193 },
    want: 'invalid_output',
  },
  {
    name: 'rotation',
    width: 100,
    height: 100,
    transform: { rotation: 45 as AssetTransform['rotation'] },
    want: 'invalid_rotation',
  },
];

describe('planOutput', () => {
  it.each(cases)('$name', ({ width, height, transform, want }) => {
    if (typeof want === 'string') {
      expect(() => planOutput(width, height, transform)).toThrow(
        new PlanError(want),
      );
      return;
    }
    expect(planOutput(width, height, transform)).toEqual(want);
  });
});
