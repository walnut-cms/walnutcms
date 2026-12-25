import { type RenderRequest, type RenderResponse, render } from './render';

// A worker renders one image at a time and may be handed another afterwards.
addEventListener('message', (event: MessageEvent<RenderRequest>) => {
  render(event.data).then(
    (blob) => postMessage({ ok: true, blob } satisfies RenderResponse),
    (error: unknown) =>
      postMessage({
        ok: false,
        message: error instanceof Error ? error.message : 'rendering failed',
      } satisfies RenderResponse),
  );
});
