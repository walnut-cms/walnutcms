import type { APIRoute } from 'astro';
import { getLLMFiles, renderLLMFile } from '@/lib/llms';

// llms.txt, llms-full.txt, and the Markdown copy of every page
export async function getStaticPaths() {
  const files = await getLLMFiles();
  return files.map((file) => ({ params: { path: decodeURI(file.slice(1)) } }));
}

export const GET: APIRoute = async ({ params }) =>
  new Response(await renderLLMFile(`/${params.path}`), {
    headers: { 'Content-Type': `text/${params.path?.endsWith('.md') ? 'markdown' : 'plain'}; charset=utf-8` },
  });
