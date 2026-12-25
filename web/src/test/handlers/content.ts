import { HttpResponse, http } from 'msw';
import type {
  ContentEntry,
  ContentEntryDetail,
  ContentType,
  ContentVersion,
  TaxonomyDefinition,
  TaxonomyTerm,
  WorkflowDefinition,
} from '@/lib/api';

const workflows: WorkflowDefinition[] = [
  {
    id: 'workflow-1',
    site_id: 'site-1',
    key: 'editorial_default',
    name: 'Editorial workflow',
    description: 'Default editorial workflow',
    is_system: true,
    stages: [
      {
        key: 'draft',
        name: 'Draft',
        position: 0,
        color: '#6b7280',
        is_initial: true,
        is_final: false,
      },
      {
        key: 'in_review',
        name: 'In review',
        position: 1,
        color: '#d97706',
        is_initial: false,
        is_final: false,
      },
      {
        key: 'scheduled',
        name: 'Scheduled',
        position: 2,
        color: '#0891b2',
        is_initial: false,
        is_final: false,
      },
      {
        key: 'published',
        name: 'Published',
        position: 3,
        color: '#15803d',
        is_initial: false,
        is_final: true,
      },
    ],
    transitions: [
      {
        key: 'submit_for_review',
        name: 'Submit for review',
        from_stage_key: 'draft',
        to_stage_key: 'in_review',
        allowed_roles: ['author', 'editor', 'admin', 'super_admin'],
      },
      {
        key: 'publish_from_review',
        name: 'Publish',
        from_stage_key: 'in_review',
        to_stage_key: 'published',
        allowed_roles: ['editor', 'admin', 'super_admin'],
      },
      {
        key: 'publish_from_draft',
        name: 'Publish',
        from_stage_key: 'draft',
        to_stage_key: 'published',
        allowed_roles: ['editor', 'admin', 'super_admin'],
      },
    ],
  },
];

const taxonomies: TaxonomyDefinition[] = [
  {
    id: 'taxonomy-categories',
    site_id: 'site-1',
    key: 'categories',
    name: 'Categories',
    description: 'System article categories',
    mode: 'hierarchical' as const,
    is_system: true,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'taxonomy-tags',
    site_id: 'site-1',
    key: 'tags',
    name: 'Tags',
    description: 'System article tags',
    mode: 'flat' as const,
    is_system: true,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

const taxonomyTerms: Record<string, TaxonomyTerm[]> = {
  categories: [
    {
      id: 'term-news',
      taxonomy_definition_id: 'taxonomy-categories',
      site_id: 'site-1',
      parent_id: null,
      name: 'News',
      slug: 'news',
      description: '',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'term-updates',
      taxonomy_definition_id: 'taxonomy-categories',
      site_id: 'site-1',
      parent_id: null,
      name: 'Updates',
      slug: 'updates',
      description: '',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ],
  tags: [
    {
      id: 'term-launch',
      taxonomy_definition_id: 'taxonomy-tags',
      site_id: 'site-1',
      parent_id: null,
      name: 'Launch',
      slug: 'launch',
      description: '',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ],
};

const articleContentType: ContentType = {
  id: 'content-type-article',
  site_id: 'site-1',
  workflow_definition_id: 'workflow-1',
  key: 'article',
  name: 'Article',
  description: 'Default long-form published content type',
  schema: {
    fields: [
      { key: 'title', label: 'Title', type: 'text', required: true },
      { key: 'excerpt', label: 'Excerpt', type: 'textarea' },
      { key: 'content', label: 'Content', type: 'rich_text', required: true },
      { key: 'featured_image', label: 'Featured image', type: 'media' },
      { key: 'meta_description', label: 'Meta description', type: 'text' },
    ],
  },
  title_field: 'title',
  slug_field: 'title',
  is_public: true,
  is_system: true,
  workflow: workflows[0],
  taxonomies: [
    {
      taxonomy_key: 'categories',
      taxonomy_definition: taxonomies[0],
      is_required: false,
      is_multiple: true,
      position: 0,
    },
    {
      taxonomy_key: 'tags',
      taxonomy_definition: taxonomies[1],
      is_required: false,
      is_multiple: true,
      position: 1,
    },
  ],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const initialContentEntries: ContentEntry[] = [
  {
    id: 'entry-1',
    site_id: 'site-1',
    content_type_id: 'content-type-article',
    slug: 'hello-world',
    display_title: 'Hello World',
    current_stage_key: 'draft',
    draft_version_id: 'version-2',
    published_version_id: null,
    scheduled_version_id: null,
    published_at: null,
    scheduled_at: null,
    is_archived: false,
    archived_at: null,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    content_type: articleContentType,
  },
  {
    id: 'entry-archived',
    site_id: 'site-1',
    content_type_id: 'content-type-article',
    slug: 'old-story',
    display_title: 'Old Story',
    current_stage_key: 'draft',
    draft_version_id: 'version-archived-1',
    published_version_id: null,
    scheduled_version_id: null,
    published_at: null,
    scheduled_at: null,
    is_archived: true,
    archived_at: '2026-01-03T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-03T00:00:00Z',
    content_type: articleContentType,
  },
];
let contentEntries = structuredClone(initialContentEntries);

const initialContentVersions: Record<string, ContentVersion[]> = {
  'entry-1': [
    {
      id: 'version-2',
      site_id: 'site-1',
      content_entry_id: 'entry-1',
      version_number: 2,
      transition_kind: 'save',
      stage_key: 'draft',
      document: {
        title: 'Hello World',
        excerpt: 'First post',
        content: { type: 'doc', content: [{ type: 'paragraph' }] },
        featured_image: 'asset-1',
        meta_description: 'First post',
      },
      taxonomy_snapshot: {
        categories: ['term-news'],
        tags: ['term-launch'],
      },
      created_at: '2026-01-02T00:00:00Z',
      user: {
        id: 'user-1',
        email: 'admin@example.com',
        name: 'Admin',
        role: 'super_admin',
        is_verified: true,
        is_approved: true,
        is_active: true,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    },
    {
      id: 'version-1',
      site_id: 'site-1',
      content_entry_id: 'entry-1',
      version_number: 1,
      transition_kind: 'save',
      stage_key: 'draft',
      document: {
        title: 'Hello World Draft',
        excerpt: 'Draft',
        content: { type: 'doc', content: [{ type: 'paragraph' }] },
      },
      taxonomy_snapshot: {
        categories: ['term-news'],
      },
      created_at: '2026-01-01T00:00:00Z',
    },
  ],
};
let contentVersions = structuredClone(initialContentVersions);

function getEntryDetail(entryId: string): ContentEntryDetail {
  const entry =
    contentEntries.find((item) => item.id === entryId) || contentEntries[0];
  const versions = contentVersions[entry.id] || [];
  const draftVersion = versions[0];
  return {
    entry,
    content_type: articleContentType,
    draft_version: draftVersion ?? null,
    published_version: entry.published_version_id
      ? (versions[0] ?? null)
      : null,
    scheduled_version: null,
    draft_taxonomies: {
      categories: taxonomyTerms.categories.filter((term) =>
        draftVersion?.taxonomy_snapshot?.categories?.includes(
          term.id as string,
        ),
      ),
      tags: taxonomyTerms.tags.filter((term) =>
        draftVersion?.taxonomy_snapshot?.tags?.includes(term.id as string),
      ),
    },
    published_taxonomies: {
      categories: taxonomyTerms.categories.filter(
        (term) =>
          entry.published_version_id &&
          versions[0]?.taxonomy_snapshot?.categories?.includes(
            term.id as string,
          ),
      ),
      tags: taxonomyTerms.tags.filter(
        (term) =>
          entry.published_version_id &&
          versions[0]?.taxonomy_snapshot?.tags?.includes(term.id as string),
      ),
    },
    scheduled_taxonomies: {},
    taxonomy_bindings: articleContentType.taxonomies ?? [],
  };
}

export function resetContentMockState() {
  contentEntries = structuredClone(initialContentEntries);
  contentVersions = structuredClone(initialContentVersions);
}

export const contentHandlers = [
  http.get('/api/admin/site-1/content/article/stats', () => {
    const stages: Record<string, number> = {};
    const live = contentEntries.filter((entry) => !entry.is_archived);
    for (const entry of live)
      stages[entry.current_stage_key] =
        (stages[entry.current_stage_key] ?? 0) + 1;
    return HttpResponse.json({
      data: {
        all: live.length,
        archived: contentEntries.length - live.length,
        stages,
      },
    });
  }),
  http.get('/api/admin/site-1/content-usage', () =>
    HttpResponse.json({ data: { used_ids: [], total: 0, entries: [] } }),
  ),
  http.get('/api/admin/site-1/assets/usage', () =>
    HttpResponse.json({ data: { used_ids: [], total: 0, entries: [] } }),
  ),
  http.get('/api/admin/site-1/authors', () =>
    HttpResponse.json({
      data: [
        { id: 'user-1', name: 'Admin' },
        { id: 'user-2', name: 'Ada Writer' },
      ],
      meta: { total: 2, limit: 50, offset: 0, hasMore: false },
    }),
  ),
  http.get('/api/admin/site-1/locales', () =>
    HttpResponse.json({
      data: [{ code: 'en', name: 'English', is_default: true, position: 0 }],
    }),
  ),
  http.get('/api/admin/site-1/content-types', () =>
    HttpResponse.json({ data: [articleContentType] }),
  ),
  http.get('/api/admin/site-1/content-types/article', () =>
    HttpResponse.json({ data: articleContentType }),
  ),
  http.post('/api/admin/site-1/content-types', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json(
      {
        data: {
          ...articleContentType,
          id: 'content-type-new',
          key: body.key,
          name: body.name,
          description: body.description,
          schema: body.schema,
          title_field: body.title_field,
          slug_field: body.slug_field,
          is_public: body.is_public,
          workflow: workflows[0],
          taxonomies: body.taxonomies,
        },
      },
      { status: 201 },
    );
  }),
  http.put('/api/admin/site-1/content-types/article', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({
      data: {
        ...articleContentType,
        ...body,
      },
    });
  }),
  http.delete('/api/admin/site-1/content-types/article', () =>
    HttpResponse.json({ data: {} }),
  ),
  http.get('/api/admin/site-1/workflows', () =>
    HttpResponse.json({ data: workflows }),
  ),
  http.put('/api/admin/site-1/workflows', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>[];
    return HttpResponse.json({ data: body });
  }),
  http.get('/api/admin/site-1/taxonomies', () =>
    HttpResponse.json({ data: taxonomies }),
  ),
  http.post('/api/admin/site-1/taxonomies', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json(
      {
        data: {
          id: 'taxonomy-new',
          site_id: 'site-1',
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
          is_system: false,
          ...body,
        },
      },
      { status: 201 },
    );
  }),
  http.put(
    '/api/admin/site-1/taxonomies/:taxonomyKey',
    async ({ params, request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      return HttpResponse.json({
        data: {
          ...(taxonomies.find(
            (taxonomy) => taxonomy.key === params.taxonomyKey,
          ) || taxonomies[0]),
          ...body,
          key: params.taxonomyKey,
        },
      });
    },
  ),
  http.delete('/api/admin/site-1/taxonomies/:taxonomyKey', () =>
    HttpResponse.json({ data: {} }),
  ),
  http.get('/api/admin/site-1/taxonomies/:taxonomyKey/terms', ({ params }) =>
    HttpResponse.json({
      data: taxonomyTerms[String(params.taxonomyKey)] || [],
    }),
  ),
  http.post(
    '/api/admin/site-1/taxonomies/:taxonomyKey/terms',
    async ({ params, request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      return HttpResponse.json(
        {
          data: {
            id: `term-${params.taxonomyKey}-new`,
            taxonomy_definition_id:
              params.taxonomyKey === 'categories'
                ? 'taxonomy-categories'
                : 'taxonomy-tags',
            site_id: 'site-1',
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
            ...body,
          },
        },
        { status: 201 },
      );
    },
  ),
  http.put(
    '/api/admin/site-1/taxonomies/:taxonomyKey/terms/:termId',
    async ({ params, request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      return HttpResponse.json({
        data: {
          id: params.termId,
          taxonomy_definition_id:
            params.taxonomyKey === 'categories'
              ? 'taxonomy-categories'
              : 'taxonomy-tags',
          site_id: 'site-1',
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
          ...body,
        },
      });
    },
  ),
  http.delete('/api/admin/site-1/taxonomies/:taxonomyKey/terms/:termId', () =>
    HttpResponse.json({ data: {} }),
  ),
  http.get('/api/admin/site-1/content/article', ({ request }) => {
    const url = new URL(request.url);
    const search = url.searchParams.get('search');
    const items = contentEntries.filter(
      (entry) =>
        !entry.is_archived &&
        (!search ||
          entry.display_title.toLowerCase().includes(search.toLowerCase()) ||
          entry.slug.toLowerCase().includes(search.toLowerCase())),
    );
    return HttpResponse.json({
      data: items,
      meta: {
        total: items.length,
        limit: 20,
        offset: 0,
        hasMore: false,
      },
    });
  }),
  http.get('/api/admin/site-1/content/article/:entryId', ({ params }) =>
    HttpResponse.json({ data: getEntryDetail(String(params.entryId)) }),
  ),
  http.post('/api/admin/site-1/content/article', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    const entry = {
      id: 'entry-new',
      site_id: 'site-1',
      content_type_id: 'content-type-article',
      slug: String(body.slug || 'new-entry'),
      display_title: String(
        (body.document as Record<string, unknown>)?.title || 'Untitled',
      ),
      current_stage_key: 'draft',
      draft_version_id: 'version-new-1',
      published_version_id: null,
      scheduled_version_id: null,
      published_at: null,
      scheduled_at: null,
      is_archived: false,
      archived_at: null,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
      content_type: articleContentType,
    };

    contentEntries = [...contentEntries, entry];
    contentVersions[entry.id] = [
      {
        id: 'version-new-1',
        site_id: 'site-1',
        content_entry_id: entry.id,
        version_number: 1,
        transition_kind: 'save',
        stage_key: 'draft',
        document: (body.document as Record<string, unknown>) || {},
        taxonomy_snapshot:
          (body.taxonomy_term_ids as Record<string, string[]>) || {},
        created_at: '2026-01-01T00:00:00Z',
      },
    ];

    return HttpResponse.json(
      { data: getEntryDetail(entry.id) },
      { status: 201 },
    );
  }),
  http.put(
    '/api/admin/site-1/content/article/:entryId',
    async ({ params, request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      const entryId = String(params.entryId);
      contentEntries = contentEntries.map((entry) =>
        entry.id === entryId
          ? {
              ...entry,
              slug: String(body.slug || entry.slug),
              display_title: String(
                (body.document as Record<string, unknown>)?.title ||
                  entry.display_title,
              ),
              current_stage_key: 'draft',
              updated_at: '2026-01-02T00:00:00Z',
            }
          : entry,
      );

      const versions = contentVersions[entryId] || [];
      contentVersions[entryId] = [
        {
          id: `version-${entryId}-${versions.length + 1}`,
          site_id: 'site-1',
          content_entry_id: entryId,
          version_number: versions.length + 1,
          transition_kind: 'save',
          stage_key: 'draft',
          document: (body.document as Record<string, unknown>) || {},
          taxonomy_snapshot:
            (body.taxonomy_term_ids as Record<string, string[]>) || {},
          created_at: '2026-01-02T00:00:00Z',
        },
        ...versions,
      ];

      return HttpResponse.json({ data: getEntryDetail(entryId) });
    },
  ),
  http.post(
    '/api/admin/site-1/content/article/:entryId/transitions/:transitionKey',
    ({ params }) => {
      const entryId = String(params.entryId);
      const transitionKey = String(params.transitionKey);
      contentEntries = contentEntries.map((entry) =>
        entry.id === entryId
          ? {
              ...entry,
              current_stage_key:
                transitionKey === 'submit_for_review'
                  ? 'in_review'
                  : transitionKey === 'publish_from_review' ||
                      transitionKey === 'publish_from_draft'
                    ? 'published'
                    : transitionKey === 'schedule_from_draft'
                      ? 'scheduled'
                      : entry.current_stage_key,
              published_version_id: transitionKey.startsWith('publish')
                ? entry.draft_version_id
                : entry.published_version_id,
              published_at: transitionKey.startsWith('publish')
                ? '2026-01-03T00:00:00Z'
                : entry.published_at,
            }
          : entry,
      );
      return HttpResponse.json({ data: getEntryDetail(entryId) });
    },
  ),
  http.get(
    '/api/admin/site-1/content/article/:entryId/versions',
    ({ params, request }) => {
      const url = new URL(request.url);
      const limit = Number(url.searchParams.get('limit') ?? 20);
      const offset = Number(url.searchParams.get('offset') ?? 0);
      const versions = contentVersions[String(params.entryId)] || [];
      return HttpResponse.json({
        data: versions
          .slice(offset, offset + limit)
          .map(
            ({
              id,
              version_number,
              transition_kind,
              stage_key,
              created_by,
              created_at,
            }) => ({
              id,
              version_number,
              transition_kind,
              stage_key,
              created_by,
              created_at,
            }),
          ),
        meta: {
          total: versions.length,
          limit,
          offset,
          hasMore: offset + limit < versions.length,
        },
      });
    },
  ),
  http.get(
    '/api/admin/site-1/content/article/:entryId/versions/compare',
    ({ request, params }) => {
      const url = new URL(request.url);
      const baseVersionId = url.searchParams.get('base_version_id');
      const targetVersionId = url.searchParams.get('target_version_id');
      const versions = contentVersions[String(params.entryId)] || [];
      const baseVersion =
        versions.find((version) => version.id === baseVersionId) ||
        versions[1] ||
        versions[0];
      const targetVersion =
        versions.find((version) => version.id === targetVersionId) ||
        versions[0];
      return HttpResponse.json({
        data: {
          base_version: baseVersion,
          target_version: targetVersion,
          changed_field_keys: ['title', 'excerpt'],
          changed_taxonomy_keys: ['categories'],
          base_taxonomies: { categories: taxonomyTerms.categories.slice(0, 1) },
          target_taxonomies: { categories: taxonomyTerms.categories },
        },
      });
    },
  ),
  http.post(
    '/api/admin/site-1/content/article/:entryId/versions/:versionId/restore',
    ({ params }) =>
      HttpResponse.json({ data: getEntryDetail(String(params.entryId)) }),
  ),
  http.post(
    '/api/admin/site-1/content/article/:entryId/archive',
    ({ params }) => {
      contentEntries = contentEntries.map((entry) =>
        entry.id === params.entryId
          ? {
              ...entry,
              is_archived: true,
              archived_at: '2026-01-03T00:00:00Z',
            }
          : entry,
      );
      return HttpResponse.json({ data: {} });
    },
  ),
  http.post(
    '/api/admin/site-1/content/article/:entryId/restore',
    ({ params }) => {
      contentEntries = contentEntries.map((entry) =>
        entry.id === params.entryId
          ? {
              ...entry,
              is_archived: false,
              archived_at: null,
            }
          : entry,
      );
      return HttpResponse.json({ data: {} });
    },
  ),
  http.delete('/api/admin/site-1/content/article/:entryId', ({ params }) => {
    contentEntries = contentEntries.filter(
      (entry) => entry.id !== params.entryId,
    );
    return HttpResponse.json({ data: {} });
  }),
  http.get('/api/admin/site-1/archive', () =>
    HttpResponse.json({
      data: contentEntries.filter((entry) => entry.is_archived),
      meta: {
        total: contentEntries.filter((entry) => entry.is_archived).length,
        limit: 20,
        offset: 0,
        hasMore: false,
      },
    }),
  ),
  http.get('/api/v1/site-1/content/article', () =>
    HttpResponse.json({
      data: contentEntries
        .filter((entry) => !entry.is_archived && entry.published_version_id)
        .map((entry) => ({
          id: entry.id,
          type_key: 'article',
          slug: entry.slug,
          display_title: entry.display_title,
          fields: contentVersions[entry.id]?.[0]?.document || {},
          taxonomies: {
            categories: taxonomyTerms.categories.slice(0, 1),
          },
          published_at: entry.published_at,
          updated_at: entry.updated_at,
        })),
      meta: {
        total: 1,
        limit: 10,
        offset: 0,
        hasMore: false,
      },
    }),
  ),
  http.get('/api/v1/site-1/content/article/:slug', ({ params }) =>
    HttpResponse.json({
      data: {
        id: 'entry-1',
        type_key: 'article',
        slug: params.slug,
        display_title: 'Hello World',
        fields: contentVersions['entry-1']?.[0]?.document || {},
        published_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-02T00:00:00Z',
      },
    }),
  ),
];
