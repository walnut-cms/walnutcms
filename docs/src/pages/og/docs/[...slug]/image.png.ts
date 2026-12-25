import type { APIRoute, InferGetStaticPropsType } from 'astro';
import { generateOGImage } from 'fumadocs-ui/og/takumi';
import { appName } from '@/lib/shared';
import { getPagePaths } from '@/lib/source';

export const getStaticPaths = getPagePaths;

export const GET: APIRoute<InferGetStaticPropsType<typeof getStaticPaths>> = ({ props: { page } }) =>
  generateOGImage({
    title: page.data.title,
    description: page.data.description,
    site: appName,
    width: 1200,
    height: 630,
    format: 'png',
  });
