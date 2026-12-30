/**
 * Shared query key factories. Any page that invalidates a query owned by
 * another feature must import the key from here instead of hardcoding the
 * literal, so cross-feature invalidation cannot silently drift.
 */
export const queryKeys = {
  contentDashboard: (siteId: string) => ['content-dashboard', siteId] as const,
  analytics: (siteId: string, range: number) =>
    ['analytics', siteId, range] as const,
  contentTypes: (siteId: string) => ['content-types', siteId] as const,
  workflows: (siteId: string) => ['workflows', siteId] as const,
  taxonomies: (siteId: string) => ['taxonomies', siteId] as const,
  taxonomyTerms: (siteId: string, taxonomyKey: string) =>
    ['taxonomy-terms', siteId, taxonomyKey] as const,
  assets: ['assets'] as const,
  assetStats: ['asset-stats'] as const,
  users: ['users'] as const,
  sites: ['sites'] as const,
  siteAPIKeys: (siteId: string) => ['api-keys', siteId] as const,
  site: (siteId: string | undefined) => ['site', siteId] as const,
  /** Every site's email setup; add the site ID for one. */
  siteEmail: ['site-email'] as const,
  formEmailOptions: ['form-email-options'] as const,
  siteLocales: (siteId: string) => ['site-locales', siteId] as const,
  managedSiteLocales: (siteId: string) =>
    ['managed-site-locales', siteId] as const,
  contentEntry: (siteId: string, typeKey: string, entryId: string) =>
    ['content-entry', siteId, typeKey, entryId] as const,
  translations: (kind: 'term' | 'asset' | 'form', siteId: string, id: string) =>
    ['translations', kind, siteId, id] as const,
  backupConfig: ['backup-config'] as const,
  plugins: ['plugins'] as const,
  plugin: (id: string | null) => ['plugin', id] as const,
  pluginRuns: (id: string) => ['plugin-runs', id] as const,
  pluginRunner: ['plugin-runner'] as const,
  systemUpdate: ['system-update'] as const,
};
