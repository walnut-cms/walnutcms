import { readFile } from 'node:fs/promises';
import type { APIRoute } from 'astro';
import { openAPISpecPath } from '@/lib/openapi';

export const GET: APIRoute = async () =>
  new Response(await readFile(openAPISpecPath, 'utf8'), {
    headers: { 'Content-Type': 'application/yaml; charset=utf-8' },
  });
