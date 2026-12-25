import type { APIRoute } from 'astro';
import { text } from '../llms';

export const GET: APIRoute = () =>
  new Response(text, { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });
