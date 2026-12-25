import { mergeConfig } from 'vite';
import { defineConfig } from 'vitest/config';
import viteConfig from './vite.config.ts';

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: 'happy-dom',
      pool: 'threads',
      testTimeout: 15000,
      setupFiles: ['./src/test/setup.ts'],
      globals: true,
      css: true,
      coverage: {
        provider: 'v8',
        reporter: ['text', 'html'],
      },
      include: ['src/**/*.test.ts', 'src/**/*.test.tsx'],
    },
  }),
);
