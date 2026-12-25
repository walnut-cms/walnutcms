import { readFile } from 'node:fs/promises';
import type { APIRoute } from 'astro';

export const GET: APIRoute = async () => {
  const license = await readFile('../LICENSE', 'utf8');
  return new Response(license, { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
};
