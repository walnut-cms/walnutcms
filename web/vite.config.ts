import path from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';
import { dropUnusedIconWeights } from './vite/iconWeights.ts';
import { precompress } from './vite/precompress.ts';

const avifEncoders = path.resolve(
  import.meta.dirname,
  './node_modules/@jsquash/avif/codec/enc',
);

export default defineConfig({
  plugins: [react(), tailwindcss(), dropUnusedIconWeights(), precompress()],
  resolve: {
    alias: [
      { find: '@', replacement: path.resolve(import.meta.dirname, './src') },
      // The threaded AVIF encoder needs a cross-origin isolated page, which
      // the dashboard is not, so the plain one stands in for its 3.5 MB.
      {
        find: /^.*\/avif_enc_mt\.js$/,
        replacement: path.join(avifEncoders, 'avif_enc.js'),
      },
    ],
  },
  // jSquash codecs locate their .wasm files relative to their own modules,
  // which dependency pre-bundling would break. Image renderers run in module
  // workers that lazily import the codecs.
  optimizeDeps: {
    exclude: ['@jsquash/avif', '@jsquash/webp'],
  },
  worker: {
    format: 'es',
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
        timeout: 360_000,
        proxyTimeout: 360_000,
      },
      // AI app connections: OAuth discovery, the OAuth endpoints, and the
      // MCP server live at the origin root, where MCP clients expect them.
      '/.well-known/oauth-': 'http://localhost:8080',
      '/oauth/': 'http://localhost:8080',
      '/mcp': 'http://localhost:8080',
    },
  },
  build: {
    outDir: '../internal/embed/dist',
    emptyOutDir: true,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            // A group also captures the dependencies of the modules it
            // matches. Page catalogs are claimed first, one file each, so the
            // shared group does not bundle every page's text with i18n.
            {
              name: (id) =>
                `catalog-${path.basename(path.dirname(id))}-${path.basename(id, '.json')}`,
              test: /src[\\/]locales[\\/](?!en[\\/](common|errors|auth)\.json)/,
              priority: 40,
            },
            // React comes next so the editor group cannot pull it in: every
            // route imports React, and they would all then load the editor
            // chunk with it.
            {
              name: 'react',
              test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/,
              priority: 30,
            },
            {
              name: 'editor',
              test: /node_modules[\\/]@tiptap[\\/]/,
              priority: 20,
            },
            // Without this, every icon and small shared module becomes its own
            // ~1 KB file and a page loads dozens of them, which queue over
            // HTTP/1.1 when no proxy sits in front of the binary.
            {
              name: 'shared',
              test: /(@phosphor-icons|src[\\/](components[\\/]ui|hooks|lib))[\\/]/,
              minShareCount: 3,
              priority: 10,
            },
          ],
        },
      },
    },
  },
});
