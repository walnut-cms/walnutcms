import sitemap from '@astrojs/sitemap';
import { defineConfig } from 'astro/config';
import { fileURLToPath } from 'node:url';

export default defineConfig({
  site: 'https://walnutcms.com',
  trailingSlash: 'never',
  // /get-started only redirects to the docs.
  integrations: [sitemap({ filter: page => !page.endsWith('/get-started') })],
  vite: {
    server: {
      fs: { allow: ['.', fileURLToPath(new URL('../docs/public/screenshots', import.meta.url))] },
    },
  },
});
