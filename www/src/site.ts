export const name = 'WalnutCMS';
export const title = 'WalnutCMS — A self-hosted headless CMS for multiple sites';
export const description =
  'Manage multiple sites from one self-hosted, open-source CMS. Model content, review drafts, and publish through REST or GraphQL with WalnutCMS.';

// Link the public repository only once it is available.
export const github = import.meta.env.PUBLIC_REPOSITORY_URL?.replace(/\/$/, '');
export const docsOrigin = (import.meta.env.PUBLIC_DOCS_ORIGIN || 'https://docs.walnutcms.com').replace(/\/$/, '');
export const docs = (path = '') => `${docsOrigin}/docs${path ? `/${path.replace(/^\//, '')}` : ''}`;
