import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { toast } from 'sonner';
import { describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Plugins } from './Plugins';

describe('Plugins page', () => {
  it('loads the global email plugin and saves its configuration', async () => {
    let submitted: Record<string, unknown> | undefined;
    server.use(
      http.put(
        '/api/admin/plugins/email.aws_ses/config',
        async ({ request }) => {
          submitted = (await request.json()) as Record<string, unknown>;
          return HttpResponse.json({
            id: 'email.aws_ses',
            name: 'Email',
            description:
              'Account emails, such as invitations and password resets, through Amazon SES or Resend.',
            kind: 'builtin',
            source: 'core',
            version: '1.0.0',
            managed: false,
            enabled: true,
            runtime_state: 'running',
            health_status: 'healthy',
            capabilities: ['email.send'],
            config_status: { is_configured: true, missing: [] },
            global_config: {
              provider: submitted.provider,
              region: submitted.region,
              from_email: submitted.from_email,
              from_name: submitted.from_name,
              reply_to_email: submitted.reply_to_email,
              access_key_id_configured: true,
              secret_access_key_configured: true,
            },
          });
        },
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    // The heading also renders before the signed-in user loads, so wait for
    // the tabs, which only a permitted user sees.
    expect(await screen.findByRole('tablist')).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'Plugins' }),
    ).toBeInTheDocument();
    expect(await screen.findByText('Backups')).toBeInTheDocument();

    const region = await screen.findByLabelText('AWS region');
    expect(region).toHaveValue('us-east-1');

    const fromEmail = screen.getByLabelText('From email');
    await user.clear(fromEmail);
    await user.type(fromEmail, 'deliveries@example.com');

    const accessKeyID = screen.getByLabelText('AWS access key ID');
    const secretAccessKey = screen.getByLabelText('AWS secret access key');
    // Stored credentials may be left blank.
    expect(accessKeyID).not.toBeRequired();
    expect(secretAccessKey).not.toBeRequired();
    expect(accessKeyID).toHaveValue('');
    expect(secretAccessKey).toHaveValue('');
    expect(accessKeyID).toHaveAttribute(
      'placeholder',
      'Leave blank to keep stored credential',
    );
    expect(secretAccessKey).toHaveAttribute(
      'placeholder',
      'Leave blank to keep stored credential',
    );
    await user.type(accessKeyID, 'AKIAUPDATED');
    await user.type(secretAccessKey, 'updated-secret');

    await user.click(
      screen.getByRole('button', { name: 'Save configuration' }),
    );

    await waitFor(() =>
      expect(submitted).toEqual({
        provider: 'aws_ses',
        region: 'us-east-1',
        from_email: 'deliveries@example.com',
        from_name: 'WalnutCMS',
        reply_to_email: 'support@example.com',
        access_key_id: 'AKIAUPDATED',
        secret_access_key: 'updated-secret',
      }),
    );
    expect(screen.queryByDisplayValue('AKIAUPDATED')).not.toBeInTheDocument();
    expect(
      screen.queryByDisplayValue('updated-secret'),
    ).not.toBeInTheDocument();
  });

  it('toggles the built-in email plugin', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    const toggle = await screen.findByRole('switch');
    expect(toggle).toHaveAttribute('aria-checked', 'true');

    await user.click(toggle);

    await waitFor(() =>
      expect(screen.getAllByText('Disabled').length).toBeGreaterThan(0),
    );
  });

  it('sends through Resend and shows only its settings', async () => {
    const submitted: Record<string, unknown>[] = [];
    server.events.on('request:start', async ({ request }) => {
      if (request.method === 'PUT') {
        submitted.push(await request.clone().json());
      }
    });
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    const provider = await screen.findByRole('combobox', { name: 'Provider' });
    expect(provider).toHaveTextContent('Amazon SES');
    await user.click(provider);
    await user.click(await screen.findByRole('option', { name: 'Resend' }));

    expect(screen.queryByLabelText('AWS region')).not.toBeInTheDocument();
    expect(
      screen.queryByLabelText('AWS secret access key'),
    ).not.toBeInTheDocument();
    await user.type(screen.getByLabelText('Resend API key'), 're_new');
    await user.click(
      screen.getByRole('button', { name: 'Save configuration' }),
    );

    await waitFor(() =>
      expect(submitted).toEqual([
        {
          provider: 'resend',
          from_email: 'noreply@example.com',
          from_name: 'WalnutCMS',
          reply_to_email: 'support@example.com',
          resend_api_key: 're_new',
        },
      ]),
    );
    const apiKey = await screen.findByLabelText('Resend API key');
    await waitFor(() =>
      expect(apiKey).toHaveAttribute(
        'placeholder',
        'Leave blank to keep stored credential',
      ),
    );
    expect(apiKey).toHaveValue('');
    server.events.removeAllListeners();
  });

  const emailPlugin = {
    id: 'email.aws_ses',
    name: 'Email',
    description: 'Emails',
    kind: 'builtin' as const,
    source: 'core',
    version: '1.1.0',
    managed: false,
    enabled: false,
    runtime_state: 'disabled',
    health_status: 'inactive',
    consecutive_failures: 0,
    capabilities: ['email.send'],
    config_status: {
      is_configured: false,
      missing: ['region', 'secret_access_key'],
    },
  };

  function mockEmailPlugin(plugin: Record<string, unknown>) {
    server.use(
      http.get('/api/admin/plugins', () => HttpResponse.json([plugin])),
      http.get('/api/admin/plugins/email.aws_ses', () =>
        HttpResponse.json({ ...plugin, global_config: {} }),
      ),
    );
  }

  it('keeps an unconfigured plugin off and names the missing fields', async () => {
    mockEmailPlugin(emailPlugin);
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    expect(await screen.findByRole('switch')).toBeDisabled();
    expect(
      await screen.findByText(
        'Complete and save these fields to turn this plugin on: AWS region, AWS secret access key.',
      ),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('combobox', { name: 'Provider' }));
    await user.click(await screen.findByRole('option', { name: 'Resend' }));
    expect(
      screen.getByText(
        'Complete and save these fields to turn this plugin on: Resend API key, From email, From name.',
      ),
    ).toBeInTheDocument();

    for (const label of ['Resend API key', 'From email', 'From name']) {
      expect(screen.getByLabelText(label)).toBeRequired();
    }
    expect(
      screen.getByLabelText('Reply-to email (optional)'),
    ).not.toBeRequired();

    // Reopening the card discards the unsaved choice.
    const card = screen.getByRole('button', { name: /Email/ });
    await user.click(card);
    await user.click(card);
    expect(
      await screen.findByRole('combobox', { name: 'Provider' }),
    ).toHaveTextContent('Amazon SES');
    expect(screen.getByText(/turn this plugin on: AWS region/)).toBeVisible();
  });

  it('links to the sites that send with their own setup', async () => {
    mockEmailPlugin({
      ...emailPlugin,
      own_email_sites: [
        { id: 'site-1', name: 'Acme' },
        { id: 'site-2', name: 'Blog' },
      ],
    });
    renderWithProviders(<Plugins />, { route: '/plugins' });

    expect(await screen.findByRole('link', { name: 'Acme' })).toHaveAttribute(
      'href',
      '/sites/site-1/email',
    );
    expect(screen.getByRole('link', { name: 'Blog' })).toBeInTheDocument();
  });

  it('lets an unconfigured plugin that is already on be turned off', async () => {
    const lastError = 'plugin not configured: region, secret_access_key';
    mockEmailPlugin({
      ...emailPlugin,
      enabled: true,
      runtime_state: 'failed',
      health_status: 'failed',
      last_error: lastError,
    });
    renderWithProviders(<Plugins />, { route: '/plugins' });

    expect(await screen.findByRole('switch')).toBeEnabled();
    expect(
      await screen.findByText(
        'This plugin is on but cannot run. Complete these fields or turn it off: AWS region, AWS secret access key.',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(lastError)).not.toBeInTheDocument();
  });

  it('names the fields the server found missing when it refuses a save', async () => {
    server.use(
      http.put('/api/admin/plugins/email.aws_ses/config', () =>
        HttpResponse.json(
          {
            error: {
              code: 'validation_error',
              message: 'An enabled plugin needs these settings: region',
              details: { missing: ['region'] },
            },
          },
          { status: 400 },
        ),
      ),
    );
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    await user.clear(await screen.findByLabelText('AWS region'));
    await user.click(
      screen.getByRole('button', { name: 'Save configuration' }),
    );
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'Complete these fields first: AWS region.',
      ),
    );
  });

  it('warns instead of reporting success when an enabled plugin fails to start', async () => {
    // Enabling records the desired state and returns the failed runtime
    // detail; the page must surface the failure, not success.
    const openAISummary = {
      id: 'ai.openai',
      name: 'OpenAI',
      description:
        'AI content generation and structured metadata powered by OpenAI.',
      kind: 'builtin' as const,
      source: 'core',
      version: '1.0.0',
      managed: false,
      enabled: false,
      runtime_state: 'disabled',
      health_status: 'inactive',
      capabilities: ['ai.generate', 'ai.structured_metadata'],
      config_status: { is_configured: true, missing: [] },
    };
    server.use(
      http.get('/api/admin/plugins', () => HttpResponse.json([openAISummary])),
      http.put('/api/admin/plugins/ai.openai', () =>
        HttpResponse.json({
          ...openAISummary,
          enabled: true,
          runtime_state: 'failed',
          health_status: 'failed',
          last_error: 'plugin ai.openai runtime error: invalid base URL',
          global_config: {},
        }),
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    await user.click(await screen.findByRole('button', { name: /OpenAI/ }));
    await user.click(await screen.findByRole('switch'));

    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        'OpenAI is enabled but failed to start',
        expect.objectContaining({
          description: expect.stringContaining('invalid base URL'),
        }),
      ),
    );
    expect(toast.success).not.toHaveBeenCalled();
  });

  it('saves the OpenAI plugin configuration without exposing the key', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    await user.click(await screen.findByText('OpenAI'));

    const model = await screen.findByLabelText('Model');
    await user.clear(model);
    await user.type(model, 'gpt-5.5');

    const apiKey = screen.getByLabelText('OpenAI API key');
    await user.type(apiKey, 'sk-updated');

    await user.click(
      screen.getByRole('button', { name: 'Save configuration' }),
    );

    await waitFor(() =>
      expect(screen.getByDisplayValue('gpt-5.5')).toBeInTheDocument(),
    );
    expect(screen.queryByDisplayValue('sk-updated')).not.toBeInTheDocument();
  });

  it('turns the services that run sidecars on and off', async () => {
    let enabled = false;
    let online = false;
    const status = () => ({
      mode: 'external',
      configured: true,
      online,
      runners: online
        ? [{ id: 'runner-1', name: 'compose-plugin-runner' }]
        : [],
      warnings:
        enabled && !online
          ? [
              {
                code: 'runner_offline',
                message:
                  'Sidecar plugins cannot run because no plugin runner is connected.',
              },
            ]
          : [],
      services: { enabled },
    });
    server.use(
      http.get('/api/admin/plugins/runner', () => HttpResponse.json(status())),
      http.put('/api/admin/plugins/runner', async ({ request }) => {
        enabled = ((await request.json()) as { enabled: boolean }).enabled;
        return HttpResponse.json(status());
      }),
      http.get('/api/admin/plugins', () =>
        HttpResponse.json([
          {
            id: 'sidecar.search',
            name: 'Search indexer',
            description: 'Keeps the search index up to date.',
            kind: 'sidecar',
            source: 'managed',
            version: '1.0.0',
            managed: true,
            enabled: true,
            lifecycle: 'service',
            approval_state: 'approved',
            runtime_state: 'stopped',
            health_status: 'unknown',
            capabilities: [],
            config_status: { is_configured: true, missing: [] },
          },
        ]),
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });
    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));

    expect(
      await screen.findByText('Sidecar plugins are off'),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Turn on' }));
    // The runner needs a moment to connect, which is not an error.
    expect(
      await screen.findByText('The plugin runner is starting.'),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/Sidecar plugins cannot run/),
    ).not.toBeInTheDocument();

    online = true;
    expect(
      await screen.findByText(/compose-plugin-runner is online/, undefined, {
        timeout: 5_000,
      }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Turn off' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent('Search indexer will stop.');
    await user.click(within(dialog).getByRole('button', { name: 'Turn off' }));
    expect(
      await screen.findByText('Sidecar plugins are off'),
    ).toBeInTheDocument();
  });

  it('shows the command where the dashboard cannot turn sidecars on', async () => {
    server.use(
      http.get('/api/admin/plugins/runner', () =>
        HttpResponse.json({
          mode: 'external',
          configured: true,
          online: false,
          runners: [],
          warnings: [],
          services: {
            enabled: false,
            command: 'sudo bash install.sh plugins on',
          },
        }),
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });
    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));

    expect(
      await screen.findByText('sudo bash install.sh plugins on'),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Turn on' }),
    ).not.toBeInTheDocument();
  });

  it('checks a runner that stays offline only now and then', async () => {
    let requests = 0;
    server.use(
      http.get('/api/admin/plugins/runner', () => {
        requests++;
        return HttpResponse.json({
          mode: 'external',
          configured: true,
          online: false,
          runners: [],
          warnings: [{ code: 'runner_offline', message: 'No runner.' }],
          services: { enabled: true },
        });
      }),
    );
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      renderWithProviders(<Plugins />, { route: '/plugins' });
      await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));
      expect(await screen.findByText('No runner.')).toBeInTheDocument();

      const before = requests;
      await vi.advanceTimersByTimeAsync(20_000);
      expect(requests).toBe(before);
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    ['off here', { enabled: false }],
    [
      'off on the server',
      { enabled: false, command: 'sudo bash install.sh plugins on' },
    ],
    ['on', { enabled: true }],
  ])(
    'says that a setting blocks sidecars that are %s',
    async (_name, services) => {
      server.use(
        http.get('/api/admin/plugins/runner', () =>
          HttpResponse.json({
            mode: 'disabled',
            configured: false,
            online: false,
            runners: [],
            warnings: [
              {
                code: 'runner_disabled',
                message: 'A setting blocks sidecars.',
              },
            ],
            services,
          }),
        ),
      );

      const user = userEvent.setup();
      renderWithProviders(<Plugins />, { route: '/plugins' });
      await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));

      expect(
        await screen.findByText('A setting blocks sidecars.'),
      ).toBeInTheDocument();
      expect(screen.queryByText(/Sidecar plugins are off/)).toBeNull();
      expect(screen.queryByRole('button', { name: 'Turn on' })).toBeNull();
      expect(
        screen.queryAllByRole('button', { name: 'Turn off' }),
      ).toHaveLength(services.enabled ? 1 : 0);
    },
  );

  it.each([
    [
      'weaker isolation',
      [
        { code: 'embedded_runner', message: 'Plugins share the CPU.' },
        { code: 'no_network_fence', message: 'Plugins open connections.' },
      ],
      /^Plugins are not fully isolated on this server\./,
    ],
    [
      'why sidecars cannot run',
      [
        {
          code: 'runner_misconfigured',
          message: 'PLUGIN_RUNNER_MAX_RUNS must be a number',
        },
      ],
      'PLUGIN_RUNNER_MAX_RUNS must be a number',
    ],
  ])('warns about %s in one line', async (_name, warnings, line) => {
    server.use(
      http.get('/api/admin/plugins/runner', () =>
        HttpResponse.json({
          mode: 'embedded',
          configured: true,
          online: true,
          runners: [{ id: 'runner-1', name: 'embedded' }],
          warnings,
        }),
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });
    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));

    expect(await screen.findByText(line)).toBeInTheDocument();
    expect(screen.queryByText('Plugins share the CPU.')).toBeNull();
    expect(screen.queryByText('Plugins open connections.')).toBeNull();
  });

  it('installs, approves, toggles, and uninstalls a sidecar package', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));
    expect(await screen.findByText('No sidecar plugins')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Install package' }));
    const file = new File(['plugin'], 'wp-migrator.cms-plugin.zip', {
      type: 'application/zip',
    });
    await user.upload(await screen.findByLabelText('Plugin package'), file);
    await user.click(screen.getByRole('combobox'));
    await user.click(
      await screen.findByRole('option', { name: 'Primary Site' }),
    );
    await user.click(screen.getByRole('button', { name: 'Install' }));

    // The install opens the permission review; nothing runs before approval.
    const review = await screen.findByRole('dialog', {
      name: 'Review permissions',
    });
    expect(within(review).getByText('Public internet')).toBeInTheDocument();
    expect(within(review).getByText('High risk')).toBeInTheDocument();
    await user.click(within(review).getByRole('button', { name: 'Cancel' }));

    expect(await screen.findByText('WordPress Migrator')).toBeInTheDocument();
    expect(screen.getByText('Needs approval')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'New import' })).toBeDisabled();
    expect(
      screen.queryByRole('switch', { name: 'Enable WordPress Migrator' }),
    ).toBeNull();

    await user.click(
      screen.getByRole('button', { name: 'Review permissions' }),
    );
    await user.click(
      await screen.findByRole('button', { name: 'Approve and enable' }),
    );
    await waitFor(() => expect(screen.getByText('Ready')).toBeInTheDocument());
    expect(screen.getByRole('button', { name: 'New import' })).toBeEnabled();

    await user.click(
      screen.getByRole('switch', { name: 'Enable WordPress Migrator' }),
    );
    await waitFor(() =>
      expect(screen.getByText('Disabled')).toBeInTheDocument(),
    );

    await user.click(screen.getByTitle('Permissions'));
    await user.click(
      await screen.findByRole('button', { name: 'Revoke approval' }),
    );
    await waitFor(() =>
      expect(screen.getByText('Needs approval')).toBeInTheDocument(),
    );

    await user.click(screen.getByTitle('Uninstall sidecar'));
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }));

    await waitFor(() =>
      expect(screen.queryByText('WordPress Migrator')).not.toBeInTheDocument(),
    );
    expect(await screen.findByText('No sidecar plugins')).toBeInTheDocument();
  });

  it('renders and submits the Ghost manifest import form', async () => {
    let submittedFileName = '';
    let submittedMediaBase = '';
    server.use(
      http.get('/api/admin/plugins', () =>
        HttpResponse.json([
          {
            id: 'sidecar.ghost-migration',
            name: 'Ghost Migrator',
            description: 'Imports Ghost exports.',
            kind: 'sidecar',
            source: 'package',
            version: '1.0.0',
            managed: true,
            enabled: true,
            runtime_state: 'stopped',
            health_status: 'inactive',
            capabilities: ['content:import'],
            config_status: { is_configured: true, missing: [] },
            approval_state: 'approved',
            lifecycle: 'job',
            granted_permissions: ['content:import'],
            import_job: {
              kind: 'ghost_import',
              title: 'Ghost import',
              description: 'Upload a Ghost export or backup.',
              file: {
                field: 'ghost_export',
                label: 'Ghost export or backup',
                accept: ['.json', '.zip'],
              },
              options: [
                {
                  key: 'media_base_url',
                  type: 'url',
                  label: 'Media base URL',
                },
              ],
            },
          },
        ]),
      ),
      http.get('/api/admin/plugins/sidecar.ghost-migration/jobs', () =>
        HttpResponse.json([]),
      ),
      http.post(
        '/api/admin/plugins/sidecar.ghost-migration/jobs',
        async ({ request }) => {
          const data = await request.formData();
          const file = data.get('ghost_export');
          submittedFileName = file instanceof File ? file.name : '';
          submittedMediaBase = String(data.get('media_base_url') ?? '');
          return HttpResponse.json(
            {
              id: 'ghost-job-1',
              plugin_id: 'sidecar.ghost-migration',
              site_id: 'site-1',
              kind: 'ghost_import',
              status: 'pending',
              payload: { media_base_url: submittedMediaBase },
              file_name: submittedFileName,
              file_size: 2,
              created_at: new Date().toISOString(),
              updated_at: new Date().toISOString(),
            },
            { status: 201 },
          );
        },
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });
    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));
    await user.click(await screen.findByRole('button', { name: 'New import' }));
    expect(await screen.findByText('Start Ghost import')).toBeInTheDocument();
    await user.upload(
      screen.getByLabelText('Ghost export or backup'),
      new File(['{}'], 'site.json', { type: 'application/json' }),
    );
    await user.type(
      screen.getByLabelText('Media base URL'),
      'https://ghost.example',
    );
    await user.click(screen.getByRole('button', { name: 'Start import' }));
    await waitFor(() => expect(submittedFileName).toBe('site.json'));
    expect(submittedMediaBase).toBe('https://ghost.example');
  });

  it('shows a job waiting for its run as queued, not ready', async () => {
    server.use(
      http.get('/api/admin/plugins', () =>
        HttpResponse.json([
          {
            id: 'sidecar.ghost-migration',
            name: 'Ghost Migrator',
            description: 'Imports Ghost exports.',
            kind: 'sidecar',
            source: 'package',
            version: '1.0.0',
            managed: true,
            enabled: true,
            runtime_state: 'stopped',
            health_status: 'inactive',
            capabilities: ['content:import'],
            config_status: { is_configured: true, missing: [] },
            approval_state: 'approved',
            lifecycle: 'job',
            granted_permissions: ['content:import'],
            has_active_job: true,
          },
        ]),
      ),
    );

    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });
    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));
    expect(await screen.findByText('Queued')).toBeInTheDocument();
    expect(screen.queryByText('Ready')).not.toBeInTheDocument();
  });

  it('keeps the review open when the permission request changed', async () => {
    server.use(
      http.post('/api/admin/plugins/sidecar.wp-migration/approve', () =>
        HttpResponse.json(
          {
            error: {
              code: 'approval_mismatch',
              message: 'the plugin requests different permissions',
            },
          },
          { status: 409 },
        ),
      ),
    );
    const user = userEvent.setup();
    renderWithProviders(<Plugins />, { route: '/plugins' });

    await user.click(await screen.findByRole('tab', { name: /Sidecar/ }));
    await user.click(screen.getByRole('button', { name: 'Install package' }));
    await user.upload(
      await screen.findByLabelText('Plugin package'),
      new File(['plugin'], 'wp-migrator.cms-plugin.zip'),
    );
    await user.click(screen.getByRole('combobox'));
    await user.click(
      await screen.findByRole('option', { name: 'Primary Site' }),
    );
    await user.click(screen.getByRole('button', { name: 'Install' }));
    await user.click(
      await screen.findByRole('button', { name: 'Approve and enable' }),
    );

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'The plugin changed what it asks for',
        expect.anything(),
      ),
    );
    expect(
      screen.getByRole('dialog', { name: 'Review permissions' }),
    ).toBeInTheDocument();
  });
});
