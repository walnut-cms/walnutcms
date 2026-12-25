import { readdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { promisify } from 'node:util';
import zlib from 'node:zlib';
import type { Plugin } from 'vite';

const brotli = promisify(zlib.brotliCompress);
const gzip = promisify(zlib.gzip);

const COMPRESSIBLE = /\.(css|js|json|svg|wasm)$/u;
// Below this a compressed response saves nothing a packet would notice.
const MIN_BYTES = 1024;

/**
 * Replaces each built text or wasm file with its Brotli and gzip forms. The
 * Go server embeds and sends those as they are (internal/embed/assets.go), so
 * the binary stays small and no request pays for compression. Brotli's
 * slowest setting would be too costly per request but runs once here.
 */
export function precompress(): Plugin {
  let outDir = '';
  return {
    name: 'precompress',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir);
    },
    async closeBundle() {
      const entries = await readdir(outDir, {
        recursive: true,
        withFileTypes: true,
      });
      await Promise.all(
        entries
          .filter((entry) => entry.isFile() && COMPRESSIBLE.test(entry.name))
          .map((entry) => compress(path.join(entry.parentPath, entry.name))),
      );
    },
  };
}

async function compress(file: string) {
  const content = await readFile(file);
  if (content.length < MIN_BYTES) return;
  const [br, gz] = await Promise.all([
    brotli(content, {
      params: {
        [zlib.constants.BROTLI_PARAM_QUALITY]:
          zlib.constants.BROTLI_MAX_QUALITY,
        [zlib.constants.BROTLI_PARAM_SIZE_HINT]: content.length,
      },
    }),
    gzip(content, { level: zlib.constants.Z_BEST_COMPRESSION }),
  ]);
  await Promise.all([
    writeFile(`${file}.br`, br),
    writeFile(`${file}.gz`, gz),
  ]);
  await rm(file);
}
