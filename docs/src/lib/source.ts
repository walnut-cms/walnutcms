import { toFumadocsSource } from '@fumadocs/astro/source';
import { getCollection } from 'astro:content';
import { flattenTree, type Folder } from 'fumadocs-core/page-tree';
import { type InferPageType, loader } from 'fumadocs-core/source';
import { lucideIconsPlugin } from 'fumadocs-core/source/lucide-icons';
import { openapi } from './openapi';
import { docsImageRoute, docsRoute } from './shared';

export const source = loader(
  {
    docs: toFumadocsSource(await getCollection('docs'), await getCollection('meta')),
    openapi: await openapi.staticSource({
      baseDir: 'reference/endpoints',
      per: 'operation',
      groupBy: 'tag',
      meta: true,
    }),
  },
  {
    baseUrl: docsRoute,
    plugins: [lucideIconsPlugin(), openapi.loaderPlugin()],
  },
);

export type Page = InferPageType<typeof source>;

/** `getStaticPaths()` of a route that has one file per page. */
export function getPagePaths() {
  return source.getPages().map((page) => ({
    params: { slug: decodeURI(page.slugs.join('/')) },
    props: { page },
  }));
}

export function getPageImageUrl(page: Page) {
  return `${docsImageRoute}/${page.slugs.join('/')}/image.png`;
}

export function getSections() {
  return source.getPageTree().children.flatMap((node) => {
    if (node.type !== 'folder') return [];
    const pages = flattenTree([node]).flatMap((item) => source.getNodePage(item) ?? []);
    return [{ name: String(node.name), url: getSectionUrl(node), pages }];
  });
}

/** A tab's landing page is its first one. */
export function getSectionUrl(folder: Folder) {
  return flattenTree([folder])[0].url;
}

/** What search engines show for a page. Titles such as "Overview" need their section. */
export function getPageMetadata(page: Page) {
  const title = page.data.title ?? '';
  const section = getSections().find(({ pages }) => pages.some(({ url }) => url === page.url));
  const fullTitle = !section || title.toLowerCase().includes(section.name.toLowerCase()) ? title : `${title} - ${section.name}`;

  let description = page.data.description;
  if (page.type === 'openapi') {
    const { path, method } = page.data.getOpenAPIPageProps().operations?.[0] ?? {};
    // The first paragraph, as plain text.
    const summary = description?.split(/\n\s*\n/)[0].replace(/\s+/g, ' ').replaceAll('`', '').trim();
    description = `${method?.toUpperCase()} ${path}: ${summary || title}`;
  }

  return { title: fullTitle, description, section };
}
