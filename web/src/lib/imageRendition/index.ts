import type { AssetTransform } from '@/lib/api';
import type { Size } from './plan';
import {
  BROWSER_RENDERABLE_TYPES,
  type RenderRequest,
  type RenderResponse,
  RenditionUnavailableError,
} from './render';

export { planOutput, THUMBNAIL_TRANSFORM } from './plan';
export { RenditionUnavailableError } from './render';

/**
 * Image renditions are produced in the browser so the server never decodes
 * pixels. Any failure here is reported as RenditionUnavailableError, and the
 * caller hands the work to the server's fallback renderer instead.
 */

const RENDER_TIMEOUT_MS = 120_000;

/**
 * How long a worker waits for another image. Ending a worker briefly blocks
 * the page, so a batch of uploads reuses them, and the codec memory they hold
 * is released soon after the last image.
 */
const IDLE_WORKER_MS = 5_000;

const idleWorkers: { worker: Worker; expiry: number }[] = [];

function takeWorker() {
  const idle = idleWorkers.pop();
  if (!idle) {
    return new Worker(new URL('./render.worker.ts', import.meta.url), {
      type: 'module',
    });
  }
  clearTimeout(idle.expiry);
  return idle.worker;
}

function keepWorker(worker: Worker) {
  worker.onmessage = null;
  worker.onerror = null;
  const expiry = window.setTimeout(() => {
    idleWorkers.splice(
      idleWorkers.findIndex((idle) => idle.worker === worker),
      1,
    );
    worker.terminate();
  }, IDLE_WORKER_MS);
  idleWorkers.push({ worker, expiry });
}

function isBitmap(source: Blob | ImageBitmap): source is ImageBitmap {
  return typeof ImageBitmap !== 'undefined' && source instanceof ImageBitmap;
}

export function browserCanRender(mimeType: string) {
  return (
    typeof Worker !== 'undefined' &&
    typeof OffscreenCanvas !== 'undefined' &&
    typeof createImageBitmap !== 'undefined' &&
    (BROWSER_RENDERABLE_TYPES as readonly string[]).includes(mimeType)
  );
}

export function renderImage(
  source: Blob | ImageBitmap,
  mimeType: string,
  transform: AssetTransform,
  expectedSource?: Size,
): Promise<Blob> {
  if (!browserCanRender(mimeType)) {
    if (isBitmap(source)) source.close();
    return Promise.reject(
      new RenditionUnavailableError(`browser cannot render ${mimeType}`),
    );
  }
  return new Promise<Blob>((resolve, reject) => {
    const worker = takeWorker();
    // A worker that timed out or crashed is not trusted with another image.
    const finish = (settle: () => void, reusable = false) => {
      clearTimeout(timeout);
      if (reusable) keepWorker(worker);
      else worker.terminate();
      settle();
    };
    const timeout = setTimeout(
      () =>
        finish(() =>
          reject(new RenditionUnavailableError('rendering timed out')),
        ),
      RENDER_TIMEOUT_MS,
    );
    worker.onmessage = (event: MessageEvent<RenderResponse>) => {
      const response = event.data;
      finish(
        () =>
          response.ok
            ? resolve(response.blob)
            : reject(new RenditionUnavailableError(response.message)),
        response.ok,
      );
    };
    worker.onerror = () =>
      finish(() =>
        reject(new RenditionUnavailableError('renderer failed to load')),
      );
    worker.postMessage(
      { source, mimeType, transform, expectedSource } satisfies RenderRequest,
      isBitmap(source) ? [source] : [],
    );
  });
}

/**
 * Decodes a stored original for rendering. It loads through an image element
 * (allowed by the CSP's img-src) with CORS so its pixels stay readable; storage
 * without CORS headers fails here and the server renders instead.
 */
export async function loadOriginal(url: string): Promise<ImageBitmap> {
  const image = new Image();
  image.crossOrigin = 'anonymous';
  image.src = url;
  try {
    await image.decode();
    return await createImageBitmap(image);
  } catch {
    throw new RenditionUnavailableError(
      'original image cannot be loaded in the browser',
    );
  }
}
