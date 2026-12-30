import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Settings } from './Settings';

function renderSettings(section = 'general') {
  return renderWithProviders(
    <Routes>
      <Route path="/settings/:section?" element={<Settings />} />
    </Routes>,
    { route: `/settings/${section}` },
  );
}

const savedSettings = {
  site_name: 'WalnutCMS',
  registration_enabled: true,
  require_email_verification: true,
  require_admin_approval: false,
  default_user_role: 'author',
  allowed_origins: [],
  max_upload_size_mb: 50,
  audit_log_retention_days: 365,
  api_usage_retention_days: 90,
  email_outbox_retention_days: 7,
  restrict_users_to_single_site: false,
  session_lifetime_days: 30,
  two_factor_requirement: 'off',
};

/** Serves settings and records each saved payload. */
function mockSettingsAPI() {
  let stored: Record<string, unknown> = { ...savedSettings };
  const saved: Record<string, unknown>[] = [];
  server.use(
    http.get('/api/admin/settings', () => HttpResponse.json(stored)),
    http.put('/api/admin/settings', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      saved.push(body);
      stored = { ...stored, ...body };
      return HttpResponse.json({ data: body });
    }),
  );
  return saved;
}

describe('Settings page', () => {
  beforeEach(() => {
    server.use(
      http.get('/api/admin/system/rollback/releases', () =>
        HttpResponse.json({ data: [] }),
      ),
      http.get('/api/admin/system/rollback/targets', () =>
        HttpResponse.json({
          data: { targets: [], schema_contract: 1, migration_head: 20 },
        }),
      ),
      http.get('/api/admin/system/release/options', () =>
        HttpResponse.json({ data: { activations: [], recovery_points: [] } }),
      ),
    );
  });

  it('saves a card on its own with only the changed setting', async () => {
    const saved = mockSettingsAPI();
    const user = userEvent.setup();
    renderSettings('general');

    const instanceName = await screen.findByLabelText('Instance name');
    await waitFor(() => expect(instanceName).toHaveValue('WalnutCMS'));
    expect(
      screen.getByRole('heading', { level: 2, name: 'General' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Backups/ })).toHaveAttribute(
      'href',
      '/settings/backups',
    );

    const save = screen.getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled();

    await user.clear(instanceName);
    await user.type(instanceName, 'Studio 2');
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
    await user.click(save);

    await waitFor(() => expect(saved).toEqual([{ site_name: 'Studio 2' }]));
    await waitFor(() => expect(save).toBeDisabled());
    expect(instanceName).toHaveValue('Studio 2');
  });

  function mockEmailPlugin(state: Record<string, unknown>) {
    server.use(
      http.get('/api/admin/plugins/email.aws_ses', () =>
        HttpResponse.json({
          id: 'email.aws_ses',
          name: 'Email',
          kind: 'builtin',
          enabled: false,
          runtime_state: 'disabled',
          config_status: { is_configured: false, missing: ['region'] },
          ...state,
        }),
      ),
    );
  }

  it('locks email verification until the email plugin works', async () => {
    server.use(
      http.get('/api/admin/settings', () =>
        HttpResponse.json({
          ...savedSettings,
          require_email_verification: undefined,
        }),
      ),
    );
    mockEmailPlugin({});
    renderSettings('access');

    expect(await screen.findByText('Disabled')).toBeInTheDocument();
    const verification = screen.getByRole('switch', {
      name: 'Require email verification',
    });
    await waitFor(() => expect(verification).toBeDisabled());
    expect(verification).not.toBeChecked();
    expect(
      screen.getByText(/Set up the email plugin and turn it on first\./),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/Email verification is on, but/),
    ).not.toBeInTheDocument();
  });

  it('warns when verification is on without a working email plugin and can turn it off', async () => {
    const saved = mockSettingsAPI();
    mockEmailPlugin({
      enabled: true,
      runtime_state: 'failed',
      config_status: { is_configured: true, missing: [] },
    });
    const user = userEvent.setup();
    renderSettings('access');

    expect(await screen.findByText('Needs attention')).toBeInTheDocument();
    const warning =
      /Email verification is on, but the email plugin cannot send/;
    expect(await screen.findByText(warning)).toBeInTheDocument();
    const verification = screen.getByRole('switch', {
      name: 'Require email verification',
    });
    await user.click(verification);
    expect(screen.queryByText(warning)).not.toBeInTheDocument();
    // The edit is not saved yet, so it can be undone.
    expect(verification).toBeEnabled();

    await user.click(screen.getAllByRole('button', { name: /^Save/ })[0]);
    await waitFor(() =>
      expect(saved).toEqual([{ require_email_verification: false }]),
    );
    await waitFor(() => expect(verification).toBeDisabled());
  });

  it('allows email verification once the email plugin runs', async () => {
    renderSettings('access');
    expect(await screen.findByText('Ready')).toBeInTheDocument();
    expect(
      screen.getByRole('switch', { name: 'Require email verification' }),
    ).toBeEnabled();
  });

  it('keeps unsaved edits when switching sections and marks them in the nav', async () => {
    mockSettingsAPI();
    const user = userEvent.setup();
    renderSettings('general');

    const instanceName = await screen.findByLabelText('Instance name');
    await waitFor(() => expect(instanceName).toHaveValue('WalnutCMS'));
    await user.type(instanceName, ' HQ');

    const generalLink = screen.getByRole('link', { name: /General/ });
    expect(generalLink).toHaveTextContent('(unsaved changes)');

    await user.click(screen.getByRole('link', { name: /Uploads/ }));
    expect(
      await screen.findByLabelText('Maximum file size'),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('link', { name: /General/ }));
    expect(await screen.findByLabelText('Instance name')).toHaveValue(
      'WalnutCMS HQ',
    );

    await user.click(screen.getByRole('button', { name: 'Discard' }));
    expect(screen.getByLabelText('Instance name')).toHaveValue('WalnutCMS');
    expect(screen.getByRole('link', { name: /General/ })).not.toHaveTextContent(
      '(unsaved changes)',
    );
  });

  it('refuses out-of-range retention before saving', async () => {
    const saved = mockSettingsAPI();
    const user = userEvent.setup();
    renderSettings('retention');

    const usage = await screen.findByLabelText('API usage history');
    await waitFor(() => expect(usage).toHaveValue(90));
    await user.clear(usage);
    await user.type(usage, '30');

    expect(
      screen.getByText('Enter a number from 90 to 730.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

    await user.clear(usage);
    await user.type(usage, '180');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(saved).toEqual([{ api_usage_retention_days: 180 }]),
    );
  });

  it('requires two-factor for admins and warns an admin without it', async () => {
    const saved = mockSettingsAPI();
    const user = userEvent.setup();
    renderSettings('security');

    const requirement = await screen.findByRole('combobox', {
      name: 'Required for',
    });
    await waitFor(() => expect(requirement).toHaveTextContent('Optional'));
    await user.click(requirement);
    await user.click(
      screen.getByRole('option', { name: 'Admins and super admins' }),
    );

    expect(
      screen.getByText(/This includes you, and you have not set up/),
    ).toBeInTheDocument();

    const twoFactorCard = screen
      .getByRole('heading', { name: 'Two-factor authentication' })
      .closest('[data-slot="settings-card"]') as HTMLElement;
    await user.click(
      within(twoFactorCard).getByRole('button', { name: 'Save' }),
    );
    await waitFor(() =>
      expect(saved).toEqual([{ two_factor_requirement: 'admins' }]),
    );
  });

  it('adds a validated origin to the allowed list', async () => {
    const saved = mockSettingsAPI();
    const user = userEvent.setup();
    renderSettings('api');

    expect(await screen.findByText('No origins listed')).toBeInTheDocument();
    const input = screen.getByLabelText('Add an origin');
    await waitFor(() => expect(input).toBeEnabled());

    await user.type(input, 'https://app.example.com/path');
    await user.click(screen.getByRole('button', { name: 'Add origin' }));
    expect(
      screen.getByText(/Use only the scheme, host and port/),
    ).toBeInTheDocument();

    await user.clear(input);
    await user.type(input, 'HTTPS://App.Example.com:443');
    await user.click(screen.getByRole('button', { name: 'Add origin' }));
    expect(
      within(screen.getByRole('list', { name: 'Allowed origins' })).getByText(
        'https://app.example.com',
      ),
    ).toBeInTheDocument();

    const originsCard = screen
      .getByRole('heading', { name: 'Allowed origins' })
      .closest('[data-slot="settings-card"]') as HTMLElement;
    await user.click(within(originsCard).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(saved).toEqual([{ allowed_origins: ['https://app.example.com'] }]),
    );
  });

  it('hides super admin sections from admins', async () => {
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-2',
          email: 'admin@example.com',
          name: 'Admin',
          role: 'admin',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: false,
        }),
      ),
    );
    renderSettings('backups');

    expect(
      await screen.findByRole('heading', { level: 2, name: 'General' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: /Backups/ }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: /Updates/ }),
    ).not.toBeInTheDocument();
  });

  it('expands backup and restore errors independently and copies the original message', async () => {
    const user = userEvent.setup();
    const reason =
      'PostgreSQL client check failed: run pg_dump --version: exec: "pg_dump": executable file not found in %PATH%';
    const created_at = '2026-01-02T03:04:05Z';
    const backup = {
      trigger_source: 'manual',
      total_size_bytes: 0,
      stored_size_bytes: 0,
      missing_file_count: 0,
      created_at,
    };
    const page = (items: unknown[]) => HttpResponse.json({ data: items });
    server.use(
      http.get('/api/admin/backups', () =>
        page([
          {
            ...backup,
            id: 'backup-failed',
            status: 'failed',
            error_message: reason,
          },
          {
            ...backup,
            id: 'backup-no-details',
            status: 'failed',
            error_message: '  ',
          },
          {
            ...backup,
            id: 'backup-ok',
            status: 'succeeded',
            error_message: 'stale reason',
          },
        ]),
      ),
      http.get('/api/admin/backups/restores', () =>
        page([
          {
            id: 'restore-failed',
            backup_run_id: 'backup-ok',
            status: 'failed',
            error_message: 'pg_restore is missing',
            created_at,
          },
        ]),
      ),
    );

    renderSettings('backups');

    const findToggle = async (name: string) => {
      const heading = await screen.findByRole('heading', { name });
      const card = heading.closest(
        '[data-slot="settings-card"]',
      ) as HTMLElement;
      return within(card).findByRole('button', {
        name: 'Failed',
        expanded: false,
      });
    };
    const backupToggle = await findToggle('Backup history');
    const restoreToggle = await findToggle('Restore history');
    expect(screen.queryByText(reason)).not.toBeInTheDocument();
    expect(screen.queryByText('pg_restore is missing')).not.toBeInTheDocument();
    expect(screen.queryByText('stale reason')).not.toBeInTheDocument();

    await user.click(backupToggle);
    expect(backupToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('The server couldn’t find pg_dump.')).toBeVisible();
    expect(screen.getByText(reason)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Copy error' }));
    expect(await navigator.clipboard.readText()).toBe(reason);

    restoreToggle.focus();
    await user.keyboard('{Enter}');
    expect(screen.getByText('Error details')).toBeVisible();
    expect(screen.getByText('pg_restore is missing')).toBeVisible();
    await user.click(backupToggle);
    expect(screen.queryByText(reason)).not.toBeInTheDocument();
    expect(screen.getByText('pg_restore is missing')).toBeVisible();
  });

  it('blocks saving when backups are enabled without credentials', async () => {
    server.use(
      http.get('/api/admin/backups/config', () =>
        HttpResponse.json({
          enabled: false,
          provider: 'r2',
          bucket: 'cms-backups',
          endpoint: 'https://r2.example.com',
          region: '',
          prefix: 'backups',
          schedule_value: 24,
          schedule_unit: 'hours',
          retention_value: 30,
          retention_unit: 'days',
          access_key_configured: false,
          secret_key_configured: false,
          config_status: {
            is_configured: false,
            missing: ['access_key', 'secret_key'],
          },
        }),
      ),
    );

    const user = userEvent.setup();
    renderSettings('backups');

    const saveBackupButton = await screen.findByRole('button', {
      name: /Save backup settings/i,
    });
    // Nothing has changed yet, so there is nothing to save.
    expect(saveBackupButton).toBeDisabled();

    const backupToggle = await screen.findByRole('switch', {
      name: /Enable scheduled backups/i,
    });
    await user.click(backupToggle);

    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
    expect(saveBackupButton).toBeDisabled();
    // Missing fields are named by their labels, joined for the dashboard locale.
    expect(screen.getByText('Access key and Secret key')).toBeInTheDocument();

    await user.type(screen.getByLabelText('Access key'), 'key');
    await user.type(screen.getByLabelText('Secret key'), 'secret');
    await waitFor(() => expect(saveBackupButton).toBeEnabled());
  });

  it('needs a confirmed backup password and warns that it cannot be recovered', async () => {
    let saved: Record<string, unknown> | undefined;
    server.use(
      http.put('/api/admin/backups/config', async ({ request }) => {
        saved = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json({});
      }),
    );
    const user = userEvent.setup();
    renderSettings('backups');

    await user.click(
      await screen.findByRole('switch', { name: /Password protection/i }),
    );
    const save = screen.getByRole('button', { name: /Save backup settings/i });
    expect(save).toBeDisabled();
    expect(
      screen.getByText('Enter a password to turn on protection.'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('A lost password means lost backups'),
    ).toBeInTheDocument();

    await user.type(screen.getByLabelText('Password'), 'too short');
    expect(screen.getByText('Use at least 15 characters.')).toBeInTheDocument();
    await user.type(screen.getByLabelText('Password'), ' but now long');
    await user.type(screen.getByLabelText('Confirm password'), 'different');
    expect(screen.getByText('The passwords don’t match.')).toBeInTheDocument();
    expect(save).toBeDisabled();

    await user.clear(screen.getByLabelText('Confirm password'));
    await user.type(
      screen.getByLabelText('Confirm password'),
      'too short but now long',
    );
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await waitFor(() =>
      expect(saved).toMatchObject({
        encryption_enabled: true,
        encryption_password: 'too short but now long',
      }),
    );
    expect(saved).not.toHaveProperty('encryption_password_confirm');
  });

  it('warns that turning password protection off exposes every backup', async () => {
    const config = {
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
      access_key_configured: true,
      secret_key_configured: true,
      encryption_enabled: true,
      instance_paused: false,
      config_status: { is_configured: true, missing: [] },
    };
    server.use(
      http.get('/api/admin/backups/config', () => HttpResponse.json(config)),
    );
    const user = userEvent.setup();
    renderSettings('backups');

    const toggle = await screen.findByRole('switch', {
      name: /Password protection/i,
    });
    await waitFor(() => expect(toggle).toBeChecked());
    // A saved password is kept without typing it again.
    expect(screen.getByLabelText('Password')).toHaveValue('');
    expect(
      screen.getByRole('button', { name: /Save backup settings/i }),
    ).toBeDisabled();

    await user.click(toggle);
    expect(screen.getByText(/Saving removes the password/)).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: /Save backup settings/i }),
    ).toBeEnabled();
  });

  it('reviews an update plan and binds confirmation to its exact digest', async () => {
    let applyRequests = 0;
    let requestedVersion = '';
    let confirmedPlan: unknown;
    server.use(
      http.get('/api/admin/system/update', () =>
        HttpResponse.json({
          data: {
            supported: true,
            installation_mode: 'native',
            current_version: 'v1.2.0',
            update_available: false,
            phase: 'idle',
            database_backup_required: true,
          },
        }),
      ),
      http.post('/api/admin/system/update/check', () =>
        HttpResponse.json({
          data: {
            supported: true,
            installation_mode: 'native',
            current_version: 'v1.2.0',
            latest_version: 'v1.3.0',
            update_available: true,
            phase: 'available',
            database_backup_required: true,
            estimated_downtime_seconds: 60,
          },
        }),
      ),
      http.post('/api/admin/system/rollback/plan', async ({ request }) => {
        const body = (await request.json()) as { target_version: string };
        requestedVersion = body.target_version;
        return HttpResponse.json({
          data: {
            id: 'reviewed-plan',
            digest: 'reviewed-digest',
            action: 'upgrade',
            target_version: 'v1.3.0',
            schema_contract: 1,
            estimated_asset_bytes: 1024,
            expires_at: '2099-01-01T00:00:00Z',
          },
        });
      }),
      http.post('/api/admin/system/rollback/apply', async ({ request }) => {
        applyRequests += 1;
        confirmedPlan = await request.json();
        return HttpResponse.json({
          data: {
            supported: true,
            installation_mode: 'native',
            current_version: 'v1.2.0',
            latest_version: 'v1.3.0',
            update_available: true,
            phase: 'downloading',
            job_id: 'job-1',
            database_backup_required: true,
          },
        });
      }),
    );

    const user = userEvent.setup();
    renderSettings('updates');
    await user.click(
      await screen.findByRole('button', { name: 'Check for updates' }),
    );
    await user.click(
      await screen.findByRole('button', { name: 'Review update to v1.3.0' }),
    );
    const confirmation = await screen.findByRole('button', {
      name: 'Confirm upgrade',
    });
    expect(requestedVersion).toBe('v1.3.0');
    expect(applyRequests).toBe(0);
    expect(
      screen.getByText(/Only missing forward migrations will run/),
    ).toBeInTheDocument();
    await user.click(confirmation);

    await waitFor(() => expect(applyRequests).toBe(1));
    expect(confirmedPlan).toEqual({
      plan_id: 'reviewed-plan',
      digest: 'reviewed-digest',
    });
    expect(await screen.findByText('Update in progress')).toBeInTheDocument();
  });

  it('keeps an in-progress update check disabled after reload', async () => {
    server.use(
      http.get('/api/admin/system/update', () =>
        HttpResponse.json({
          data: {
            supported: true,
            installation_mode: 'native',
            current_version: 'v1.2.0',
            update_available: false,
            phase: 'checking',
            database_backup_required: true,
          },
        }),
      ),
    );

    renderSettings('updates');

    expect(
      await screen.findByRole('button', { name: 'Checking...' }),
    ).toBeDisabled();
    expect(
      screen.getByText('Checking', { selector: '[data-slot="status-badge"]' }),
    ).toBeInTheDocument();
  });

  it('shows why an unsafe rollback target cannot be selected', async () => {
    server.use(
      http.get('/api/admin/system/update', () =>
        HttpResponse.json({
          data: {
            supported: true,
            current_version: 'v2.2.0',
            phase: 'idle',
            update_available: false,
          },
        }),
      ),
      http.get('/api/admin/system/rollback/targets', () =>
        HttpResponse.json({
          data: {
            schema_contract: 1,
            migration_head: 22,
            targets: [
              {
                version: 'v2.0.0',
                eligible: false,
                blocking_reasons: [
                  'This release cannot write rich_text_v2 safely.',
                ],
              },
            ],
          },
        }),
      ),
    );
    renderSettings('updates');
    expect(
      await screen.findByRole('button', { name: 'Review rollback' }),
    ).toBeDisabled();
    expect(
      screen.getByText('This release cannot write rich_text_v2 safely.'),
    ).toBeInTheDocument();
  });

  it('checks a release that was never installed and marks local recovery points', async () => {
    let requested: unknown;
    server.use(
      http.get('/api/admin/system/rollback/targets', () =>
        HttpResponse.json({
          data: {
            current_version: 'v2.2.0',
            migration_head: 1,
            schema_contract: 1,
            compatibility_generation: 1,
            targets: [
              {
                version: 'v2.1.0',
                build_commit: 'abc',
                eligible: true,
                blocking_reasons: [],
              },
            ],
          },
        }),
      ),
      http.get('/api/admin/system/rollback/releases', () =>
        HttpResponse.json({
          data: ['v2.1.0', 'v2.0.0-beta.1', 'v1.9.0'].map((version) => ({
            version,
            channel: version.includes('-') ? 'beta' : 'stable',
            published_at: '2026-01-01T00:00:00Z',
          })),
        }),
      ),
      http.get('/api/admin/system/update', () =>
        HttpResponse.json({
          data: {
            supported: true,
            current_version: 'v2.2.0',
            phase: 'idle',
            update_available: false,
          },
        }),
      ),
      http.get('/api/admin/system/release/options', () =>
        HttpResponse.json({
          data: {
            activations: [],
            recovery_points: [
              {
                operation_id: 'point-1',
                source_version: 'v2.1.0',
                timeline_id: 'timeline',
                created_at: '2026-01-01T00:00:00Z',
                verified_at: '2026-01-01T00:05:00Z',
                off_host: false,
              },
            ],
          },
        }),
      ),
      http.post('/api/admin/system/rollback/plan', async ({ request }) => {
        requested = await request.json();
        return HttpResponse.json(
          {
            error: {
              code: 'rollback_blocked',
              message: 'rollback to v1.9.0 is unavailable',
            },
          },
          { status: 422 },
        );
      }),
    );
    const user = userEvent.setup();
    renderSettings('updates');
    expect(
      await screen.findByText(/Stored on this server only/),
    ).toBeInTheDocument();
    await user.click(
      await screen.findByRole('combobox', { name: 'Published version' }),
    );
    // v2.1.0 already has its own row in the rollback list.
    expect(
      screen.queryByRole('option', { name: /v2\.1\.0/ }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole('option', { name: /v2\.0\.0-beta\.1/ }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('option', { name: /v1\.9\.0/ }));
    await user.click(screen.getByRole('button', { name: 'Check version' }));
    await waitFor(() =>
      expect(requested).toEqual({ target_version: 'v1.9.0' }),
    );
  });

  it.each(['confirm', 'cancel'] as const)(
    'requires a separate reviewed timeline decision to %s a restore',
    async (decision) => {
      let confirmation: unknown;
      let cancellation: unknown;
      const status = {
        supported: true,
        current_version: 'v2.2.0',
        phase: 'restore_review',
        action: 'restore',
        operation_id: 'restore-1',
        restore_digest: 'candidate-digest',
        recovery_created_at: '2026-01-01T00:00:00Z',
        update_available: false,
      };
      server.use(
        http.get('/api/admin/system/update', () =>
          HttpResponse.json({ data: status }),
        ),
        http.post('/api/admin/system/recovery/confirm', async ({ request }) => {
          confirmation = await request.json();
          return HttpResponse.json({ data: { ...status, phase: 'fencing' } });
        }),
        http.post('/api/admin/system/recovery/cancel', async ({ request }) => {
          cancellation = await request.json();
          return HttpResponse.json({ data: { ...status, phase: 'idle' } });
        }),
      );
      const user = userEvent.setup();
      renderSettings('updates');
      expect(
        await screen.findByRole('button', { name: 'Check for updates' }),
      ).toBeDisabled();
      await user.click(
        await screen.findByRole('button', { name: 'Review timeline switch' }),
      );
      expect(
        screen.getByText(/will leave the active dataset/),
      ).toBeInTheDocument();
      expect(confirmation).toBeUndefined();
      expect(cancellation).toBeUndefined();
      if (decision === 'confirm') {
        await user.click(
          screen.getByRole('button', { name: 'Confirm timeline restore' }),
        );
        await waitFor(() =>
          expect(confirmation).toEqual({
            operation_id: 'restore-1',
            digest: 'candidate-digest',
          }),
        );
        expect(cancellation).toBeUndefined();
      } else {
        await user.click(
          screen.getByRole('button', { name: 'Keep current timeline' }),
        );
        await waitFor(() =>
          expect(cancellation).toEqual({ operation_id: 'restore-1' }),
        );
        expect(confirmation).toBeUndefined();
      }
    },
  );

  it.each([
    ['upgrade', false, 'Updated', 'Latest version'],
    ['rollback', true, 'Rolled back', 'Latest version'],
  ])(
    'fills in the release check after a finished %s',
    async (action, update_available, badge, label) => {
      const finished = {
        supported: true,
        current_version: 'v1.2.0',
        action,
        phase: 'complete',
        operation_id: 'operation-1',
        update_available: false,
      };
      let requests = 0;
      server.use(
        http.get('/api/admin/system/update', () => {
          requests += 1;
          return HttpResponse.json({
            data:
              requests === 1
                ? finished
                : {
                    ...finished,
                    update_available,
                    latest_version: 'v1.3.0',
                    checked_at: '2026-01-01T00:00:00Z',
                  },
          });
        }),
      );
      renderSettings('updates');
      expect(await screen.findByText('Unknown')).toBeInTheDocument();
      expect(
        await screen.findByText('v1.3.0', undefined, { timeout: 8000 }),
      ).toBeInTheDocument();
      expect(screen.getByText(label)).toBeInTheDocument();
      expect(
        screen.getByText(badge, { selector: '[data-slot="status-badge"]' }),
      ).toBeInTheDocument();
      expect(screen.getByText('operation-1')).toBeInTheDocument();
      expect(
        screen.queryAllByRole('link', { name: /Updates.*update available/ }),
      ).toHaveLength(update_available ? 1 : 0);
    },
    12_000,
  );
});
