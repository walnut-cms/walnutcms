import { HttpResponse, http } from 'msw';
import type {
  BackupConfig,
  BackupRun,
  PluginDetail,
  PluginJob,
  PluginRunnerStatus,
  PluginSummary,
  RestoreRun,
} from '@/lib/api';

const pluginRunnerStatus: PluginRunnerStatus = {
  mode: 'external',
  configured: true,
  online: true,
  runners: [
    {
      id: 'runner-1',
      name: 'compose-plugin-runner',
      version: 'test',
      platform: 'linux-amd64',
      mode: 'container',
      isolation: {
        filesystem_fence: true,
        landlock_abi: 7,
        network_fence: 'deployment',
        process_fence: true,
        per_run_limits: true,
        secrets_fenced: true,
      },
      memory_mb: 256,
      max_runs: 2,
      egress: true,
      active_runs: 0,
      started_at: '2026-01-01T00:00:00Z',
      last_seen_at: '2026-01-01T00:00:00Z',
    },
  ],
  warnings: [],
};

function sidecarError(status: number, code: string, message: string) {
  return HttpResponse.json({ error: { code, message } }, { status });
}

type EmailConfig = {
  provider: string;
  region: string;
  from_email: string;
  from_name: string;
  reply_to_email: string;
  access_key_id_configured: boolean;
  secret_access_key_configured: boolean;
  resend_api_key_configured: boolean;
};

type PluginState = {
  plugins: PluginSummary[];
  emailConfig: EmailConfig;
  openAIConfig: {
    model: string;
    reasoning_effort: string;
    text_verbosity: string;
    max_output_tokens: number;
    timeout_seconds: number;
    api_key_configured: boolean;
  };
  backupConfig: BackupConfig;
};

function createPluginState(): PluginState {
  return {
    plugins: [
      {
        id: 'email.aws_ses',
        name: 'Email',
        description:
          'Account emails, such as invitations and password resets, through Amazon SES or Resend.',
        kind: 'builtin' as const,
        source: 'core',
        version: '1.0.0',
        managed: false,
        enabled: true,
        runtime_state: 'running',
        health_status: 'healthy',
        restart_count: 0,
        consecutive_failures: 0,
        capabilities: ['email.send'],
        config_status: {
          is_configured: true,
          missing: [],
        },
        approval_state: 'not_required',
      },
      {
        id: 'ai.openai',
        name: 'OpenAI',
        description:
          'AI content generation and structured metadata powered by OpenAI.',
        kind: 'builtin' as const,
        source: 'core',
        version: '1.0.0',
        managed: false,
        enabled: true,
        runtime_state: 'running',
        health_status: 'healthy',
        restart_count: 0,
        consecutive_failures: 0,
        capabilities: ['ai.generate', 'ai.structured_metadata'],
        config_status: {
          is_configured: true,
          missing: [],
        },
        approval_state: 'not_required',
      },
      {
        id: 'backup.object_storage',
        name: 'Backups',
        description:
          'Database backups and restore artifacts stored in S3-compatible object storage.',
        kind: 'builtin' as const,
        source: 'core',
        version: '1.0.0',
        managed: false,
        enabled: true,
        runtime_state: 'running',
        health_status: 'healthy',
        restart_count: 0,
        consecutive_failures: 0,
        capabilities: ['backup.create', 'backup.restore'],
        config_status: {
          is_configured: true,
          missing: [],
        },
        approval_state: 'not_required',
      },
    ],
    emailConfig: {
      provider: 'aws_ses',
      region: 'us-east-1',
      from_email: 'noreply@example.com',
      from_name: 'WalnutCMS',
      reply_to_email: 'support@example.com',
      access_key_id_configured: true,
      secret_access_key_configured: true,
      resend_api_key_configured: false,
    },
    openAIConfig: {
      model: 'gpt-5.5',
      reasoning_effort: 'low',
      text_verbosity: 'low',
      max_output_tokens: 1200,
      timeout_seconds: 45,
      api_key_configured: true,
    },
    backupConfig: {
      enabled: true,
      provider: 'r2',
      bucket: 'cms-backups',
      endpoint: 'https://r2.example.com',
      region: '',
      prefix: 'backups',
      schedule_value: 24,
      schedule_unit: 'hours',
      retention_value: 30,
      retention_unit: 'days',
      next_scheduled_at: '2026-01-02T00:00:00Z',
      access_key_configured: true,
      secret_key_configured: true,
      encryption_enabled: false,
      instance_paused: false,
      config_status: {
        is_configured: true,
        missing: [],
      },
      last_successful_backup: backupRun(),
    },
  };
}

let pluginState = createPluginState();
let pluginJobs: PluginJob[] = [];
const initialBackupRuns: BackupRun[] = [backupRun()];
let backupRuns = structuredClone(initialBackupRuns);
const initialRestoreRuns: RestoreRun[] = [
  {
    id: 'restore-1',
    backup_run_id: 'backup-1',
    status: 'succeeded',
    phase: '',
    progress_percent: 100,
    created_at: '2026-01-01T01:00:00Z',
    updated_at: '2026-01-01T01:00:00Z',
    completed_at: '2026-01-01T01:10:00Z',
  },
];
let restoreRuns = structuredClone(initialRestoreRuns);

function getPluginDetail(id: string): PluginDetail | undefined {
  const plugin = pluginState.plugins.find((item) => item.id === id);
  if (!plugin) {
    return undefined;
  }

  const globalConfig =
    id === 'email.aws_ses'
      ? { ...pluginState.emailConfig }
      : id === 'ai.openai'
        ? { ...pluginState.openAIConfig }
        : id === 'backup.object_storage'
          ? { ...pluginState.backupConfig }
          : undefined;

  return {
    ...plugin,
    global_config: globalConfig,
  };
}

export function resetPluginMockState() {
  pluginState = createPluginState();
  pluginJobs = [];
  backupRuns = structuredClone(initialBackupRuns);
  restoreRuns = structuredClone(initialRestoreRuns);
}

function backupRun(overrides: Partial<BackupRun> = {}): BackupRun {
  return {
    id: 'backup-1',
    trigger_source: 'scheduled',
    status: 'succeeded',
    protected: false,
    plugin_id: 'backup.object_storage',
    repository_id: 'repository-1',
    snapshot_id: 'snapshot-1',
    phase: '',
    progress_percent: 100,
    total_size_bytes: 4096,
    stored_size_bytes: 1024,
    database_size_bytes: 2048,
    site_count: 2,
    asset_count: 1,
    missing_file_count: 0,
    schema_version: 16,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    completed_at: '2026-01-01T00:05:00Z',
    ...overrides,
  };
}

export const pluginHandlers = [
  http.get('/api/admin/backups/config', () =>
    HttpResponse.json(pluginState.backupConfig),
  ),
  http.put('/api/admin/backups/config', async ({ request }) => {
    const {
      access_key: _accessKey,
      secret_key: _secretKey,
      encryption_password: _password,
      ...body
    } = (await request.json()) as Record<string, unknown>;
    pluginState.backupConfig = {
      ...pluginState.backupConfig,
      ...body,
      access_key_configured:
        String(_accessKey ?? '').trim().length > 0 ||
        pluginState.backupConfig.access_key_configured,
      secret_key_configured:
        String(_secretKey ?? '').trim().length > 0 ||
        pluginState.backupConfig.secret_key_configured,
      config_status: {
        is_configured: true,
        missing: [],
      },
    };
    pluginState.plugins = pluginState.plugins.map((plugin) =>
      plugin.id === 'backup.object_storage'
        ? {
            ...plugin,
            enabled:
              typeof body.enabled === 'boolean' ? body.enabled : plugin.enabled,
            config_status: {
              is_configured: true,
              missing: [],
            },
          }
        : plugin,
    );
    return HttpResponse.json(pluginState.backupConfig);
  }),
  http.get('/api/admin/backups', () =>
    HttpResponse.json({
      data: backupRuns,
      meta: {
        total: backupRuns.length,
        limit: 10,
        offset: 0,
        hasMore: false,
      },
    }),
  ),
  http.post('/api/admin/backups', () => {
    const run = backupRun({
      id: `backup-${backupRuns.length + 1}`,
      trigger_source: 'manual',
      status: 'pending',
      snapshot_id: '',
      progress_percent: 0,
      total_size_bytes: 0,
      stored_size_bytes: 0,
      database_size_bytes: 0,
      site_count: 0,
      asset_count: 0,
      created_at: '2026-01-01T02:00:00Z',
      updated_at: '2026-01-01T02:00:00Z',
      completed_at: undefined,
    });
    backupRuns = [run, ...backupRuns];
    return HttpResponse.json(run, { status: 202 });
  }),
  http.get('/api/admin/backups/restores', () =>
    HttpResponse.json({
      data: restoreRuns,
      meta: {
        total: restoreRuns.length,
        limit: 5,
        offset: 0,
        hasMore: false,
      },
    }),
  ),
  http.delete('/api/admin/backups/:id', ({ params }) => {
    backupRuns = backupRuns.filter((run) => run.id !== params.id);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post('/api/admin/backups/activate', () => {
    if (!pluginState.backupConfig.instance_paused) {
      return HttpResponse.json(
        {
          error: { code: 'conflict', message: 'this server is already active' },
        },
        { status: 409 },
      );
    }
    pluginState.backupConfig = {
      ...pluginState.backupConfig,
      instance_paused: false,
    };
    return new HttpResponse(null, { status: 204 });
  }),
  http.post('/api/admin/backups/:id/restore', ({ params }) => {
    const restoreRun: RestoreRun = {
      id: `restore-${restoreRuns.length + 1}`,
      backup_run_id: String(params.id),
      status: 'pending' as const,
      phase: '',
      progress_percent: 0,
      created_at: '2026-01-01T03:00:00Z',
      updated_at: '2026-01-01T03:00:00Z',
    };
    restoreRuns = [restoreRun, ...restoreRuns];
    return HttpResponse.json(restoreRun, { status: 202 });
  }),
  http.get('/api/admin/plugins', () => HttpResponse.json(pluginState.plugins)),
  http.post('/api/admin/plugins/sidecars/install', async ({ request }) => {
    const formData = await request.formData();
    const siteID = String(formData.get('site_id') ?? '').trim();
    const file = formData.get('package');
    if (!siteID || !(file instanceof File)) {
      return HttpResponse.json(
        {
          error: {
            code: 'bad_request',
            message: 'package file and site_id are required',
          },
        },
        { status: 400 },
      );
    }

    const plugin: PluginSummary = {
      id: 'sidecar.wp-migration',
      name: 'WordPress Migrator',
      description:
        'Imports WordPress WXR exports through the isolated sidecar plugin API.',
      kind: 'sidecar',
      source: 'package',
      version: '2.0.0',
      managed: true,
      enabled: false,
      runtime_state: 'disabled',
      health_status: 'inactive',
      restart_count: 0,
      consecutive_failures: 0,
      capabilities: ['content:import', 'media:import', 'network:public'],
      config_status: {
        is_configured: true,
        missing: [],
      },
      approval_state: 'pending',
      publisher: 'WalnutCMS',
      lifecycle: 'job',
      requested_permissions: [
        {
          id: 'content:import',
          title: 'Import content',
          description: 'Create and update entries and taxonomy terms.',
          risk: 'medium',
        },
        {
          id: 'media:import',
          title: 'Import media',
          description: 'Upload files into the media library.',
          risk: 'medium',
        },
        {
          id: 'network:public',
          title: 'Public internet',
          description: 'Download from public internet addresses.',
          risk: 'high',
        },
      ],
      granted_permissions: [],
      resources: { memory_mb: 256, timeout_minutes: 360 },
      site_id: siteID,
      package_checksum: 'sha256-test',
      installed_at: '2026-01-01T00:00:00Z',
      status_payload: {},
      import_job: {
        kind: 'wordpress_import',
        title: 'WordPress import',
        description:
          'Upload a WXR export; the sidecar imports it idempotently.',
        file: { field: 'wxr', label: 'WXR export file', accept: ['.xml'] },
        options: [
          { key: 'media_base_url', type: 'url', label: 'Media base URL' },
          {
            key: 'default_author',
            type: 'text',
            label: 'Default author email',
          },
          { key: 'author_map', type: 'text', label: 'Author map' },
          { key: 'include_pages', type: 'boolean', label: 'Include pages' },
        ],
      },
    };

    pluginState.plugins = [
      ...pluginState.plugins.filter((item) => item.id !== plugin.id),
      plugin,
    ];

    return HttpResponse.json(
      {
        data: getPluginDetail(plugin.id),
      },
      { status: 201 },
    );
  }),
  http.get('/api/admin/plugins/runner', () =>
    HttpResponse.json(pluginRunnerStatus),
  ),
  http.post('/api/admin/plugins/:id/approve', async ({ params, request }) => {
    const plugin = pluginState.plugins.find((item) => item.id === params.id);
    if (!plugin || plugin.kind !== 'sidecar') {
      return sidecarError(404, 'not_found', 'Plugin not found');
    }
    const body = (await request.json()) as {
      permissions: string[];
      enable?: boolean;
    };
    const requested = (plugin.requested_permissions ?? []).map(
      (permission) => permission.id,
    );
    if (
      body.permissions.length !== requested.length ||
      !requested.every((id) => body.permissions.includes(id))
    ) {
      return sidecarError(
        409,
        'approval_mismatch',
        'the plugin requests different permissions',
      );
    }
    pluginState.plugins = pluginState.plugins.map((item) =>
      item.id === plugin.id
        ? {
            ...item,
            approval_state: 'approved' as const,
            granted_permissions: requested,
            approved_at: '2026-01-01T00:00:00Z',
            enabled: body.enable ?? false,
            runtime_state: body.enable ? 'stopped' : 'disabled',
          }
        : item,
    );
    return HttpResponse.json(getPluginDetail(plugin.id));
  }),
  http.post('/api/admin/plugins/:id/revoke', ({ params }) => {
    const plugin = pluginState.plugins.find((item) => item.id === params.id);
    if (!plugin || plugin.kind !== 'sidecar') {
      return sidecarError(404, 'not_found', 'Plugin not found');
    }
    pluginState.plugins = pluginState.plugins.map((item) =>
      item.id === plugin.id
        ? {
            ...item,
            approval_state: 'pending' as const,
            granted_permissions: [],
            approved_at: undefined,
            enabled: false,
            runtime_state: 'disabled',
          }
        : item,
    );
    return HttpResponse.json(getPluginDetail(plugin.id));
  }),
  http.get('/api/admin/plugins/:id/runs', () => HttpResponse.json([])),
  http.get('/api/admin/plugins/:id', ({ params }) => {
    const pluginDetail = getPluginDetail(String(params.id));
    if (pluginDetail) {
      return HttpResponse.json(pluginDetail);
    }

    return HttpResponse.json(
      { error: 'not_found', message: 'Plugin not found' },
      { status: 404 },
    );
  }),
  http.put('/api/admin/plugins/:id', async ({ params, request }) => {
    const plugin = pluginState.plugins.find((item) => item.id === params.id);
    if (!plugin) {
      return HttpResponse.json(
        { error: 'not_found', message: 'Plugin not found' },
        { status: 404 },
      );
    }

    const body = (await request.json()) as { enabled?: boolean };
    if (body.enabled && plugin.approval_state === 'pending') {
      return sidecarError(
        409,
        'approval_required',
        "Approve the plugin's permissions before enabling it",
      );
    }
    if (body.enabled && !plugin.config_status.is_configured) {
      return HttpResponse.json(
        {
          error: {
            code: 'validation_error',
            message: 'An enabled plugin needs these settings',
            details: { missing: plugin.config_status.missing },
          },
        },
        { status: 400 },
      );
    }
    // An enabled job sidecar rests as stopped until a job starts its run.
    const enabledState =
      plugin.kind === 'sidecar'
        ? { runtime_state: 'stopped', health_status: 'inactive' }
        : { runtime_state: 'running', health_status: 'healthy' };
    pluginState.plugins = pluginState.plugins.map((item) =>
      item.id === params.id
        ? {
            ...item,
            enabled: body.enabled ?? item.enabled,
            ...(body.enabled
              ? enabledState
              : { runtime_state: 'disabled', health_status: 'inactive' }),
          }
        : item,
    );

    const updatedPlugin = pluginState.plugins.find(
      (item) => item.id === params.id,
    );
    const globalConfig =
      params.id === 'email.aws_ses'
        ? pluginState.emailConfig
        : params.id === 'ai.openai'
          ? pluginState.openAIConfig
          : pluginState.backupConfig;

    return HttpResponse.json({
      ...updatedPlugin,
      global_config: globalConfig,
    });
  }),
  http.put('/api/admin/plugins/:id/config', async ({ params, request }) => {
    if (params.id === 'ai.openai') {
      const body = (await request.json()) as {
        model?: string;
        reasoning_effort?: string;
        text_verbosity?: string;
        max_output_tokens?: number;
        timeout_seconds?: number;
        api_key?: string;
      };

      pluginState.openAIConfig = {
        model: body.model ?? pluginState.openAIConfig.model,
        reasoning_effort:
          body.reasoning_effort ?? pluginState.openAIConfig.reasoning_effort,
        text_verbosity:
          body.text_verbosity ?? pluginState.openAIConfig.text_verbosity,
        max_output_tokens:
          body.max_output_tokens ?? pluginState.openAIConfig.max_output_tokens,
        timeout_seconds:
          body.timeout_seconds ?? pluginState.openAIConfig.timeout_seconds,
        api_key_configured:
          (body.api_key?.trim()?.length ?? 0) > 0 ||
          pluginState.openAIConfig.api_key_configured,
      };

      pluginState.plugins = pluginState.plugins.map((plugin) =>
        plugin.id === 'ai.openai'
          ? {
              ...plugin,
              config_status: {
                is_configured: pluginState.openAIConfig.api_key_configured,
                missing: pluginState.openAIConfig.api_key_configured
                  ? []
                  : ['api_key'],
              },
            }
          : plugin,
      );

      return HttpResponse.json(getPluginDetail('ai.openai'));
    }

    if (params.id !== 'email.aws_ses') {
      return HttpResponse.json(
        { error: 'not_found', message: 'Plugin not found' },
        { status: 404 },
      );
    }

    const body = (await request.json()) as {
      provider?: string;
      region?: string;
      from_email?: string;
      from_name?: string;
      reply_to_email?: string;
      access_key_id?: string;
      secret_access_key?: string;
      resend_api_key?: string;
    };

    pluginState.emailConfig = {
      provider: body.provider ?? pluginState.emailConfig.provider,
      region: body.region ?? pluginState.emailConfig.region,
      from_email: body.from_email ?? pluginState.emailConfig.from_email,
      from_name: body.from_name ?? pluginState.emailConfig.from_name,
      reply_to_email:
        body.reply_to_email ?? pluginState.emailConfig.reply_to_email,
      access_key_id_configured:
        (body.access_key_id?.trim()?.length ?? 0) > 0 ||
        pluginState.emailConfig.access_key_id_configured,
      secret_access_key_configured:
        (body.secret_access_key?.trim()?.length ?? 0) > 0 ||
        pluginState.emailConfig.secret_access_key_configured,
      resend_api_key_configured:
        (body.resend_api_key?.trim()?.length ?? 0) > 0 ||
        pluginState.emailConfig.resend_api_key_configured,
    };

    const { provider, ...config } = pluginState.emailConfig;
    const required: (keyof typeof config)[] = [
      'from_email',
      'from_name',
      ...(provider === 'resend'
        ? (['resend_api_key_configured'] as const)
        : ([
            'region',
            'access_key_id_configured',
            'secret_access_key_configured',
          ] as const)),
    ];
    const missing = required
      .filter((field) => !config[field])
      .map((field) => field.replace('_configured', ''));
    pluginState.plugins[0] = {
      ...pluginState.plugins[0],
      config_status: { is_configured: missing.length === 0, missing },
    };

    return HttpResponse.json(getPluginDetail('email.aws_ses'));
  }),
  http.delete('/api/admin/plugins/:id', ({ params }) => {
    const plugin = pluginState.plugins.find((item) => item.id === params.id);
    if (!plugin) {
      return HttpResponse.json(
        {
          error: {
            code: 'not_found',
            message: 'Plugin not found',
          },
        },
        { status: 404 },
      );
    }
    if (plugin.kind !== 'sidecar') {
      return HttpResponse.json(
        {
          error: {
            code: 'bad_request',
            message: `${plugin.id} is not a sidecar`,
          },
        },
        { status: 400 },
      );
    }

    pluginState.plugins = pluginState.plugins.filter(
      (item) => item.id !== plugin.id,
    );
    pluginJobs = pluginJobs.filter((job) => job.plugin_id !== plugin.id);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get('/api/admin/plugins/:id/jobs', ({ params }) =>
    HttpResponse.json(pluginJobs.filter((job) => job.plugin_id === params.id)),
  ),
  http.post('/api/admin/plugins/:id/jobs', async ({ params, request }) => {
    const formData = await request.formData();
    const file = formData.get('wxr');
    if (!(file instanceof File)) {
      return HttpResponse.json(
        { error: { code: 'bad_request', message: 'wxr file is required' } },
        { status: 400 },
      );
    }
    const active = pluginJobs.some(
      (job) =>
        job.plugin_id === params.id &&
        (job.status === 'pending' || job.status === 'running'),
    );
    if (active) {
      return HttpResponse.json(
        {
          error: {
            code: 'conflict',
            message: 'a job is already pending or running',
          },
        },
        { status: 409 },
      );
    }

    const job: PluginJob = {
      id: `job-${pluginJobs.length + 1}`,
      plugin_id: String(params.id),
      site_id: 'site-1',
      kind: 'wordpress_import',
      status: 'pending',
      payload: {
        include_pages: formData.get('include_pages') === 'true',
        author_map: String(formData.get('author_map') ?? ''),
        default_author: String(formData.get('default_author') ?? ''),
        media_base_url: String(formData.get('media_base_url') ?? ''),
      },
      file_name: file.name,
      file_size: file.size,
      attempts: 0,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    };
    pluginJobs = [job, ...pluginJobs];
    return HttpResponse.json(job, { status: 201 });
  }),
  http.delete('/api/admin/plugins/:id/jobs/:jobId', ({ params }) => {
    const job = pluginJobs.find(
      (item) => item.id === params.jobId && item.plugin_id === params.id,
    );
    if (!job) {
      return HttpResponse.json(
        { error: { code: 'not_found', message: 'Job not found' } },
        { status: 404 },
      );
    }
    if (job.status !== 'pending' && job.status !== 'running') {
      return HttpResponse.json(
        {
          error: {
            code: 'conflict',
            message: 'only pending or running jobs can be canceled',
          },
        },
        { status: 409 },
      );
    }
    pluginJobs = pluginJobs.map((item) =>
      item.id === job.id ? { ...item, status: 'canceled' as const } : item,
    );
    return HttpResponse.json({ status: 'canceled' });
  }),
];
