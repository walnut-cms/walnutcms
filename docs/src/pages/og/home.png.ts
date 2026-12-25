import type { APIRoute } from 'astro';
import { generateOGImage } from 'fumadocs-ui/og/takumi';
import { appDescription, appName } from '@/lib/shared';

export const GET: APIRoute = () =>
  generateOGImage({
    title: `${appName} documentation`,
    description: appDescription,
    site: appName,
    width: 1200,
    height: 630,
    format: 'png',
  });
