// @ts-check
import { satteri } from '@astrojs/markdown-satteri';
import fumadocs from '@fumadocs/astro';
import sitemap from '@astrojs/sitemap';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, fontProviders } from 'astro/config';

export default defineConfig({
  site: 'https://docs.walnutcms.com',
  trailingSlash: 'never',
  // The marketing site's dev server uses Astro's default port.
  server: { port: 3000 },
  // The docs have no root page; each sidebar tab has its own landing page.
  // public/_redirects does the same on the deployed site.
  redirects: { '/docs': '/docs/guides' },
  markdown: { processor: satteri({ features: { smartPunctuation: false } }) },
  integrations: [fumadocs({ components: './src/components/mdx-island.tsx' }), sitemap()],
  fonts: [
    {
      provider: fontProviders.fontsource(),
      name: 'Inter',
      cssVariable: '--font-inter',
      weights: ['100 900'],
      styles: ['normal'],
      subsets: ['latin'],
      fallbacks: ['sans-serif'],
    },
  ],
  vite: { plugins: [tailwindcss()] },
});
