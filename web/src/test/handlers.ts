import { HttpResponse, http } from 'msw';
import type {
  APIBehavior,
  APICachePolicy,
  APIMode,
  Form,
  FormEmailOptions,
  SiteEmailSettings,
} from '@/lib/api';
import { contentHandlers, resetContentMockState } from './handlers/content';
import { pluginHandlers, resetPluginMockState } from './handlers/plugins';

const siteSummary = {
  id: 'site-1',
  name: 'Primary Site',
  domain: 'example.com',
  description: 'Primary site',
  logo_url: '',
  storage_provider: 'r2' as const,
  is_active: true,
  ai_available: true,
  role: 'super_admin',
  permissions: [],
  created_at: '2026-01-01T00:00:00Z',
};

const siteDetails = {
  ...siteSummary,
  r2_bucket: 'site-bucket',
  r2_endpoint: 'https://r2.example.com',
  r2_public_url: 'https://cdn.example.com',
  s3_bucket: '',
  s3_region: '',
  s3_endpoint: '',
  s3_is_private: false,
  cloudfront_url: '',
  public_api_base_url: 'http://localhost:8080/api/v1/site-1',
  public_rest_base_url: 'http://localhost:8080/api/v1/site-1',
  public_graphql_url: 'http://localhost:8080/api/v1/site-1/graphql',
  api_mode_override: null,
  effective_api_mode: 'rest',
  api_access_mode: 'public',
  agent_access_enabled: true,
  agent_publish_enabled: false,
};

const form: Form = {
  id: 'form-1',
  site_id: 'site-1',
  name: 'Contact',
  slug: 'contact',
  description: 'Contact form',
  is_active: true,
  schema: {
    fields: [
      { key: 'name', label: 'Name', type: 'text', required: true },
      { key: 'email', label: 'Email', type: 'email', required: true },
      { key: 'message', label: 'Message', type: 'textarea' },
      { key: 'consent', label: 'Consent', type: 'checkbox' },
    ],
  },
  settings: {},
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  response_count: 1,
  unread_count: 1,
};

const formEmailOptions: FormEmailOptions = {
  sender: { available: true, own: false, from_email: 'noreply@example.com' },
  roles: [
    { key: 'editor', name: 'Editor' },
    { key: 'site_admin', name: 'Site Admin' },
  ],
  people: [
    {
      id: 'user-1',
      name: 'Admin',
      email: 'admin@example.com',
      role: 'site_admin',
    },
    {
      id: 'user-2',
      name: 'Grace',
      email: 'grace@example.com',
      role: 'editor',
    },
    {
      id: 'user-3',
      name: 'Linus',
      email: 'linus@example.com',
      role: 'editor',
    },
  ],
};

const siteEmail: SiteEmailSettings = {
  available: true,
  use_own: false,
  system_from_email: 'noreply@example.com',
  config: {},
  config_status: { is_configured: false, missing: [] },
  auto_replies: false,
};

let apiBehavior: APIBehavior = { default_mode: 'rest' };
const initialApiCachePolicies: APICachePolicy[] = [
  {
    id: 'policy-global-default',
    site_id: null,
    name: 'Global default',
    method: '*',
    path_pattern: '*',
    graphql_operation_name: null,
    cache_enabled: true,
    browser_max_age_seconds: 60,
    shared_max_age_seconds: 3600,
    stale_while_revalidate_seconds: 600,
    server_ttl_seconds: 3600,
    priority: 0,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];
let apiCachePolicies = structuredClone(initialApiCachePolicies);
export function resetMockState() {
  resetContentMockState();
  resetPluginMockState();
  apiBehavior = { default_mode: 'rest' };
  apiCachePolicies = structuredClone(initialApiCachePolicies);
}

export const defaultHandlers = [
  ...contentHandlers,
  ...pluginHandlers,
  http.get('/api/settings/public', () =>
    HttpResponse.json({
      registration_enabled: true,
      require_email_verification: false,
      require_admin_approval: false,
      site_name: 'WalnutCMS',
    }),
  ),
  http.get('/api/auth/me', () =>
    HttpResponse.json(
      {
        id: 'user-1',
        email: 'admin@example.com',
        name: 'Admin',
        role: 'super_admin',
        is_verified: true,
        is_approved: true,
        is_active: true,
        must_change_password: false,
      },
      { status: 200 },
    ),
  ),
  http.post('/api/auth/login', async ({ request }) => {
    const body = (await request.json()) as {
      email?: string;
      password?: string;
    };
    if (
      body.email === 'admin@example.com' &&
      body.password === 'correct-horse-battery'
    ) {
      return HttpResponse.json({
        user: {
          id: 'user-1',
          email: 'admin@example.com',
          name: 'Admin',
          role: 'super_admin',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: false,
        },
        session: {
          id: 'session-current',
          key_thumbprint: 'test-device-key-thumbprint',
          expires_at: '2026-08-22T00:00:00Z',
        },
      });
    }

    return HttpResponse.json(
      {
        error: {
          code: 'invalid_credentials',
          message: 'Invalid email or password',
        },
      },
      { status: 401 },
    );
  }),
  http.post('/api/auth/logout', () =>
    HttpResponse.json({ message: 'Logged out successfully' }),
  ),
  http.get('/api/auth/sessions', () =>
    HttpResponse.json({
      data: [
        {
          id: 'session-current',
          device_name: 'Test browser',
          ip_address: '127.0.0.1',
          last_seen_at: '2026-07-23T00:00:00Z',
          expires_at: '2026-08-22T00:00:00Z',
          created_at: '2026-07-23T00:00:00Z',
          is_current: true,
        },
      ],
    }),
  ),
  http.delete(
    '/api/auth/sessions/:sessionId',
    () => new HttpResponse(null, { status: 204 }),
  ),
  http.get('/api/admin/agents/connections', () =>
    HttpResponse.json({ data: [] }),
  ),
  http.get('/api/admin/agents/all-connections', () =>
    HttpResponse.json({ data: [] }),
  ),
  http.post('/api/auth/change-password', () =>
    HttpResponse.json({ message: 'Password changed successfully' }),
  ),
  http.post('/api/auth/reauthenticate', () =>
    HttpResponse.json({ data: { message: 'Session confirmed' } }),
  ),
  http.post('/api/auth/register', async () => {
    return HttpResponse.json(
      {
        message:
          'If registration can be completed for this address, further instructions will be sent.',
      },
      { status: 202 },
    );
  }),
  http.post('/api/auth/forgot-password', () =>
    HttpResponse.json({
      message:
        'If an account exists with this email, you will receive a password reset link.',
    }),
  ),
  http.get('/api/admin/sites', () => HttpResponse.json([siteSummary])),
  http.post('/api/admin/users', async ({ request }) => {
    const body = (await request.json()) as {
      name?: string;
      email?: string;
      role?: string;
    };
    return HttpResponse.json(
      {
        id: 'user-new',
        email: body.email ?? 'new@example.com',
        name: body.name ?? 'New User',
        role: body.role ?? 'author',
        is_verified: true,
        is_approved: true,
        is_active: true,
        must_change_password: true,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      { status: 201 },
    );
  }),
  http.get('/api/admin/sites-management/:id', () =>
    HttpResponse.json({ data: siteDetails }),
  ),
  // Like the server, the update answers with the saved site record.
  http.put('/api/admin/sites-management/:id', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({ data: { ...siteDetails, ...body } });
  }),
  http.get('/api/admin/sites-management/:id/email', () =>
    HttpResponse.json(siteEmail),
  ),
  http.get('/api/admin/sites-management/:id/api-keys', () =>
    HttpResponse.json({ data: [] }),
  ),
  http.get('/api/admin/sites-management/:id/api-behavior', ({ params }) =>
    HttpResponse.json({
      data: {
        site_id: String(params.id),
        api_mode_override: siteDetails.api_mode_override,
        effective_api_mode: siteDetails.effective_api_mode,
        public_api_base_url: siteDetails.public_api_base_url,
        public_rest_base_url: siteDetails.public_rest_base_url,
        public_graphql_url: siteDetails.public_graphql_url,
      },
    }),
  ),
  http.put(
    '/api/admin/sites-management/:id/api-behavior',
    async ({ params, request }) => {
      const body = (await request.json()) as {
        api_mode_override?: string | null;
      };
      return HttpResponse.json({
        data: {
          site_id: String(params.id),
          api_mode_override: body.api_mode_override ?? null,
          effective_api_mode:
            body.api_mode_override || apiBehavior.default_mode,
          public_api_base_url: siteDetails.public_api_base_url,
          public_rest_base_url: siteDetails.public_rest_base_url,
          public_graphql_url: siteDetails.public_graphql_url,
        },
      });
    },
  ),
  http.delete('/api/admin/sites-management/:id', () =>
    HttpResponse.json({ data: {} }),
  ),
  http.get('/api/admin/site-1/assets/folders', () =>
    HttpResponse.json({ data: [] }),
  ),
  http.get('/api/admin/site-1/assets/stats', () =>
    HttpResponse.json({
      data: {
        total: 2,
        total_bytes: 2048,
        types: { image: 2, document: 0 },
        folders: [{ folder_id: null, count: 2 }],
      },
    }),
  ),
  http.get('/api/admin/site-1/audit-logs', () =>
    HttpResponse.json({
      data: [],
      meta: { total: 0, limit: 50, offset: 0, hasMore: false },
    }),
  ),
  http.get('/api/admin/roles', () =>
    HttpResponse.json({
      data: {
        roles: [
          {
            id: 'role-sa',
            key: 'super_admin',
            name: 'Super admin',
            description: 'Full access',
            is_system: true,
            permissions: ['users:view'],
            member_count: 1,
          },
          {
            id: 'role-admin',
            key: 'admin',
            name: 'Admin',
            description: 'Manage workspace',
            is_system: true,
            permissions: ['users:view'],
            member_count: 1,
          },
          {
            id: 'role-editor',
            key: 'editor',
            name: 'Editor',
            description: 'Manage content',
            is_system: true,
            permissions: [],
            member_count: 0,
          },
          {
            id: 'role-author',
            key: 'author',
            name: 'Author',
            description: 'Create drafts',
            is_system: true,
            permissions: [],
            member_count: 0,
          },
          {
            id: 'role-viewer',
            key: 'viewer',
            name: 'Viewer',
            description: 'Read only',
            is_system: true,
            permissions: [],
            member_count: 0,
          },
        ],
        permission_catalog: [
          {
            resource: 'Users',
            permissions: [{ key: 'users:view', label: 'View' }],
          },
        ],
      },
    }),
  ),
  http.get('/api/admin/site-1/assets', () =>
    HttpResponse.json({
      data: [
        {
          id: 'asset-1',
          site_id: 'site-1',
          filename: 'hero.png',
          storage_key: 'uploads/hero.png',
          url: 'https://cdn.example.com/hero.png',
          mime_type: 'image/png',
          size_bytes: 1024,
          width: 100,
          height: 100,
          alt_text: 'Hero',
          uploaded_by: 'admin@example.com',
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
      meta: {
        total: 1,
        limit: 50,
        offset: 0,
        hasMore: false,
      },
    }),
  ),
  http.post('/api/admin/site-1/assets', () =>
    HttpResponse.json({
      data: {
        id: 'asset-new',
        site_id: 'site-1',
        filename: 'upload.png',
        storage_key: 'uploads/upload.png',
        url: 'https://cdn.example.com/upload.png',
        mime_type: 'image/png',
        size_bytes: 1234,
        width: 100,
        height: 100,
        alt_text: '',
        uploaded_by: 'admin@example.com',
        created_at: '2026-01-01T00:00:00Z',
      },
    }),
  ),
  http.get('/api/admin/site-1/forms', () =>
    HttpResponse.json({
      data: [form],
    }),
  ),
  http.get('/api/admin/site-1/forms/email/options', () =>
    HttpResponse.json(formEmailOptions),
  ),
  http.get('/api/admin/site-1/forms/:formId', () =>
    HttpResponse.json({ data: form }),
  ),
  http.post('/api/admin/site-1/forms', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({
      data: {
        ...form,
        id: 'form-new',
        name: body.name,
        slug: body.slug ?? 'contact',
      },
    });
  }),
  http.put('/api/admin/site-1/forms/:formId', async ({ params, request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({
      data: {
        ...form,
        id: params.formId,
        name: body.name,
        is_active: body.is_active,
      },
    });
  }),
  http.delete('/api/admin/site-1/forms/:formId', () =>
    HttpResponse.json({ data: {} }),
  ),
  http.get('/api/admin/site-1/forms/form-1/responses', () =>
    HttpResponse.json({
      data: [
        {
          id: 'response-1',
          form_id: 'form-1',
          site_id: 'site-1',
          payload: {
            name: 'Ada',
            email: 'ada@example.com',
            consent: true,
          },
          meta: {},
          is_spam: false,
          submitted_at: '2026-01-01T00:00:00Z',
          read_at: null,
        },
      ],
      meta: {
        total: 1,
        limit: 20,
        offset: 0,
        hasMore: false,
      },
    }),
  ),
  http.put(
    '/api/admin/site-1/forms/form-1/responses/read',
    async ({ request }) => {
      const body = (await request.json()) as { ids?: string[]; all?: boolean };
      return HttpResponse.json({
        data: { updated: body.all ? 1 : (body.ids?.length ?? 0) },
      });
    },
  ),
  http.delete('/api/admin/site-1/forms/form-1/responses/:responseId', () =>
    HttpResponse.json({ data: {} }),
  ),
  http.delete(
    '/api/admin/site-1/forms/form-1/responses/bulk',
    async ({ request }) => {
      const body = (await request.json()) as { ids?: string[] };
      return HttpResponse.json({ data: { deleted: body.ids?.length ?? 0 } });
    },
  ),
  http.get('/api/admin/settings', () =>
    HttpResponse.json({
      site_name: 'WalnutCMS',
      registration_enabled: true,
      require_email_verification: false,
      require_admin_approval: false,
      default_user_role: 'author',
      allowed_origins: [],
      max_upload_size_mb: 50,
      audit_log_retention_days: 365,
      restrict_users_to_single_site: false,
    }),
  ),
  http.put('/api/admin/settings', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({ data: body });
  }),
  http.get('/api/admin/system/update', () =>
    HttpResponse.json({
      data: {
        supported: false,
        unsupported_reason: 'Managed updates are unavailable in tests.',
        current_version: 'dev',
        update_available: false,
        phase: 'idle',
        database_backup_required: true,
      },
    }),
  ),
  http.get('/api/admin/api-behavior', () =>
    HttpResponse.json({ data: apiBehavior }),
  ),
  http.put('/api/admin/api-behavior', async ({ request }) => {
    const body = (await request.json()) as { default_mode?: string };
    apiBehavior = {
      default_mode: (body.default_mode as APIMode) || apiBehavior.default_mode,
    };
    return HttpResponse.json({ data: apiBehavior });
  }),
  http.get('/api/admin/api-cache-policies', ({ request }) => {
    const url = new URL(request.url);
    const siteId = url.searchParams.get('site_id');
    const data = siteId
      ? apiCachePolicies.filter((policy) => policy.site_id === siteId)
      : apiCachePolicies;
    return HttpResponse.json({ data });
  }),
  http.post('/api/admin/api-cache-policies', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    const policy: APICachePolicy = {
      id: `policy-${apiCachePolicies.length + 1}`,
      site_id: (body.site_id as string | null | undefined) ?? null,
      name: String(body.name || 'New policy'),
      method: (body.method as APICachePolicy['method']) || 'GET',
      path_pattern: String(body.path_pattern || '*'),
      graphql_operation_name:
        (body.graphql_operation_name as string | null | undefined) ?? null,
      cache_enabled: Boolean(body.cache_enabled ?? true),
      browser_max_age_seconds: Number(body.browser_max_age_seconds ?? 60),
      shared_max_age_seconds: Number(body.shared_max_age_seconds ?? 3600),
      stale_while_revalidate_seconds: Number(
        body.stale_while_revalidate_seconds ?? 600,
      ),
      server_ttl_seconds: Number(body.server_ttl_seconds ?? 3600),
      priority: Number(body.priority ?? 0),
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    };
    apiCachePolicies = [...apiCachePolicies, policy];
    return HttpResponse.json({ data: policy }, { status: 201 });
  }),
  http.put('/api/admin/api-cache-policies/:id', async ({ params, request }) => {
    const body = (await request.json()) as Record<string, unknown>;
    apiCachePolicies = apiCachePolicies.map((policy) =>
      policy.id === params.id
        ? ({ ...policy, ...body } as APICachePolicy)
        : policy,
    );
    return HttpResponse.json({
      data: apiCachePolicies.find((policy) => policy.id === params.id),
    });
  }),
  http.delete('/api/admin/api-cache-policies/:id', ({ params }) => {
    apiCachePolicies = apiCachePolicies.filter(
      (policy) => policy.id !== params.id,
    );
    return new HttpResponse(null, { status: 204 });
  }),
  http.post('/api/admin/site-1/ai/generate', async ({ request }) => {
    const body = (await request.json()) as {
      operation?: string;
      field_key?: string;
    };

    if (body.operation === 'metadata') {
      return HttpResponse.json({
        data: {
          operation: 'metadata',
          suggestions: [],
          fields: {
            title: ['AI Generated Title'],
            excerpt: 'A concise generated excerpt.',
            meta_description: 'Generated SEO description.',
            slug: 'ai-generated-title',
          },
          taxonomy_term_ids: {
            tags: ['term-launch'],
          },
          outline: [],
          draft: {},
        },
      });
    }

    return HttpResponse.json({
      data: {
        operation: body.operation ?? 'rewrite',
        suggestions: [
          {
            id: 'suggestion-1',
            label: 'Option 1',
            text: `Generated ${body.field_key ?? 'content'} suggestion`,
          },
        ],
        fields: {},
        taxonomy_term_ids: {},
        outline: [],
        draft: {},
      },
    });
  }),
];
