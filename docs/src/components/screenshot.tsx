import { ImageZoom } from 'fumadocs-ui/components/image-zoom';
import manifest from '@/screenshots.json';

type ScreenshotName = keyof typeof manifest;

/**
 * A dashboard screenshot in the reader's current theme, from
 * public/screenshots. Regenerate the files with scripts/screenshots/cli.mjs.
 */
export function Screenshot({
  name,
  alt,
  caption,
}: {
  name: ScreenshotName;
  alt: string;
  caption?: string;
}) {
  const { width, height } = manifest[name];
  const image = {
    alt,
    width,
    height,
    sizes: '(min-width: 1024px) 860px, 100vw',
    className: 'block h-auto w-full',
    // Also stops the browser from downloading the other theme's image.
    loading: 'lazy' as const,
  };
  return (
    <figure className="not-prose my-6">
      <div className="overflow-hidden rounded-xl border">
        <div className="dark:hidden">
          <ImageZoom {...image} src={`/screenshots/${name}-light.webp`} />
        </div>
        <div className="hidden dark:block">
          <ImageZoom {...image} src={`/screenshots/${name}-dark.webp`} />
        </div>
      </div>
      {caption ? (
        <figcaption className="mt-2 text-center text-xs text-fd-muted-foreground">{caption}</figcaption>
      ) : null}
    </figure>
  );
}
