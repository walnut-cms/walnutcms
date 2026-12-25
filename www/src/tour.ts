import type { ImageMetadata } from 'astro';

// Real dashboard captures, shared with the docs. List every screen used here so
// the build does not copy the docs' other screenshots.
const captures = import.meta.glob<ImageMetadata>(
  '../../docs/public/screenshots/{content-editor,dashboard,sites,content-list,workflows,version-history,content-type-editor,assets,form-responses,analytics,webhooks,roles,audit-log}-{light,dark}.webp',
  { eager: true, import: 'default' },
);

function capture(name: string) {
  const [image, darkImage] = ['light', 'dark'].map(theme => {
    const file = captures[`../../docs/public/screenshots/${name}-${theme}.webp`];
    if (!file) throw new Error(`Missing screenshot: ${name}-${theme}.webp`);
    return file;
  });
  return { image, darkImage };
}

/** Screens used across the homepage. The product tour shows them in this order. */
export const screens = {
  editor: {
    ...capture('content-editor'), title: 'Content editor', guide: 'guides/editor',
    alt: 'Article draft in the rich text editor with scheduling and publishing controls',
    description: 'Write with rich text, preview a draft, and schedule it for publication.',
  },
  dashboard: {
    ...capture('dashboard'), title: 'Dashboard', guide: 'guides/dashboard',
    alt: 'WalnutCMS dashboard showing publication status, recent edits and activity on the Marketing site',
    description: 'See what’s live, what’s waiting for review, and where you left off.',
  },
  sites: {
    ...capture('sites'), title: 'Multiple sites', guide: 'guides/sites',
    alt: 'Two sites, Docs and Marketing, each with its own domain, storage and status',
    description: 'Run several sites from one installation. Each gets its own content, media, and API keys.',
  },
  list: {
    ...capture('content-list'), title: 'Content list', guide: 'guides/workflows',
    alt: 'Articles listed with their stage: draft, in review, scheduled or published',
    description: 'Filter entries by stage or author, and see what is ready to go out.',
  },
  workflow: {
    ...capture('workflows'), title: 'Editorial workflows', guide: 'guides/workflows',
    alt: 'Workflow transitions, each with its path between stages and the roles allowed to run it',
    description: 'Define the steps between draft and publication and who can move an entry forward.',
  },
  versions: {
    ...capture('version-history'), title: 'Version history', guide: 'guides/versions',
    alt: 'Comparison of version 1 and version 4 of an article with the added sentence highlighted',
    description: 'Compare edits and restore an earlier version. The live article stays up while you revise.',
  },
  types: {
    ...capture('content-type-editor'), title: 'Content types', guide: 'guides/content-types',
    alt: 'Fields of the Event content type, each shown with its key and type',
    description: 'Choose the fields, validation rules, and taxonomies for each type of content.',
  },
  media: {
    ...capture('assets'), title: 'Media library', guide: 'guides/media',
    alt: 'Site assets shown as an image grid',
    description: 'Organize files in folders, add alt text, and create cropped or resized image variants.',
  },
  forms: {
    ...capture('form-responses'), title: 'Forms', guide: 'guides/forms',
    alt: 'Responses to a contact form with their date, sender and topic',
    description: 'Collect submissions from any of your sites and read them in the dashboard.',
  },
  analytics: {
    ...capture('analytics'), title: 'Analytics', guide: 'guides/analytics',
    alt: 'Bar chart of public API requests over the last 30 days',
    description: 'Follow API traffic and publishing for each site, without tracking visitors.',
  },
  webhooks: {
    ...capture('webhooks'), title: 'Webhooks', guide: 'guides/webhooks',
    alt: 'Three webhook endpoints with the events they receive, their health and last result',
    description: 'Send signed events with retries, and rebuild your site when an entry is published.',
  },
  roles: {
    ...capture('roles'), title: 'Roles', guide: 'guides/users-and-roles',
    alt: 'Permission matrix with a column for each of the five built-in roles',
    description: 'Start with five built-in roles, or set each permission yourself.',
  },
  audit: {
    ...capture('audit-log'), title: 'Audit log', guide: 'guides/audit-log',
    alt: 'Audit log listing who created and moved entries, with the request, address and time',
    description: 'See who changed what, when, and from which address.',
  },
};

export type Slide = (typeof screens)[keyof typeof screens];
export const slides: Slide[] = Object.values(screens);
