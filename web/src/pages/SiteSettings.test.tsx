import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import type { APICachePolicy, APIKey } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { SiteSettings } from './SiteSettings';

type AccessMode = 'public' | 'api_key_required';

function siteRecord(overrides: Record<string, unknown> = {}) {
  return {
    id: 'site-1',
    name: 'Primary Site',
    domain: 'example.com',
    description: 'Primary site',
    logo_url: '',
    storage_provider: 'r2',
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
    api_access_mode: 'public' as AccessMode,
    agent_access_enabled: true,
    agent_publish_enabled: false,
    is_active: true,
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function apiKey(overrides: Partial<APIKey> = {}): APIKey {
  return {
    id: 'key-1',
    name: 'Production App',
    key_prefix: 'cms_live',
    expires_at: null,
    revoked_at: null,
    last_used_at: null,
    created_at: '2026-01-01T00:00:00Z',
    is_active: true,
    ...overrides,
  };
}

/** Serves one site and records every update sent for it. */
function mockSite(initial: Record<string, unknown> = {}) {
  let site = siteRecord(initial);
  const updates: Record<string, unknown>[] = [];
  server.use(
    http.get('/api/admin/sites-management/site-1', () =>
      HttpResponse.json({ data: site }),
    ),
    http.put('/api/admin/sites-management/site-1', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      updates.push(body);
      site = { ...site, ...body };
      return HttpResponse.json({ data: site });
    }),
  );
  return {
    updates,
    setAccessMode: (mode: AccessMode) => {
      site = { ...site, api_access_mode: mode };
    },
  };
}

function renderSiteSettings(path = '/sites/site-1') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/sites/:id/:section?" element={<SiteSettings />} />
        <Route path="/sites" element={<div>Sites Listing</div>} />
      </Routes>
    </MemoryRouter>,
    { withRouter: false },
  );
}

describe('SiteSettings page', () => {
  it('opens on the general section and lists every section', async () => {
    mockSite();
    renderSiteSettings();

    expect(
      await screen.findByRole('heading', { name: 'Primary Site', level: 1 }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'General', level: 2 }),
    ).toBeInTheDocument();

    const nav = screen.getByRole('navigation', {
      name: 'Site settings sections',
    });
    for (const label of [
      'General',
      'Storage',
      'API',
      'API keys',
      'Caching',
      'AI apps',
      'Danger zone',
    ]) {
      expect(
        within(nav).getByRole('link', { name: label }),
      ).toBeInTheDocument();
    }
    expect(within(nav).getByRole('link', { name: 'General' })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  it('sends only the changed details', async () => {
    const user = userEvent.setup();
    const { updates } = mockSite();
    renderSiteSettings('/sites/site-1/general');

    const name = await screen.findByLabelText('Name');
    await user.clear(name);
    await user.type(name, 'Primary Site Updated');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() =>
      expect(updates).toEqual([{ name: 'Primary Site Updated' }]),
    );
    expect(toast.success).toHaveBeenCalledWith('Site details saved');
    expect(
      await screen.findByRole('heading', {
        name: 'Primary Site Updated',
        level: 1,
      }),
    ).toBeInTheDocument();
  });

  it('keeps stored storage secrets when their fields are left blank', async () => {
    const user = userEvent.setup();
    const { updates } = mockSite();
    renderSiteSettings('/sites/site-1/storage');

    const bucket = await screen.findByLabelText('Bucket name');
    await user.clear(bucket);
    await user.type(bucket, 'new-bucket');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(updates).toHaveLength(1));
    expect(updates[0]).toEqual({
      storage_provider: 'r2',
      r2_bucket: 'new-bucket',
      r2_endpoint: 'https://r2.example.com',
      r2_public_url: 'https://cdn.example.com',
    });
  });

  it('asks before letting AI apps publish', async () => {
    const user = userEvent.setup();
    const { updates } = mockSite();
    renderSiteSettings('/sites/site-1/ai-apps');

    const publish = await screen.findByRole('switch', {
      name: 'Allow AI apps to publish',
    });
    expect(publish).not.toBeChecked();
    await user.click(publish);
    await user.click(screen.getByRole('button', { name: 'Save' }));

    const dialog = await screen.findByRole('alertdialog');
    await user.click(
      within(dialog).getByRole('button', { name: 'Allow publishing' }),
    );
    await waitFor(() =>
      expect(updates).toEqual([{ agent_publish_enabled: true }]),
    );
    expect(toast.success).toHaveBeenCalledWith('AI app settings saved');
  });

  it('asks before making a protected API public', async () => {
    const user = userEvent.setup();
    const { updates } = mockSite({ api_access_mode: 'api_key_required' });
    renderSiteSettings('/sites/site-1/api');

    const requireKey = await screen.findByRole('switch', {
      name: 'Require an API key',
    });
    expect(requireKey).toBeChecked();
    await user.click(requireKey);
    await user.click(screen.getByRole('button', { name: 'Save' }));

    const dialog = await screen.findByRole('alertdialog');
    expect(
      within(dialog).getByText('Make this API public?'),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole('button', { name: 'Make public' }),
    );

    await waitFor(() =>
      expect(updates).toEqual([{ api_access_mode: 'public' }]),
    );
    expect(toast.success).toHaveBeenCalledWith('API settings saved');
  });

  it('creates a key and shows its secret until it is copied', async () => {
    const user = userEvent.setup();
    let keys: APIKey[] = [];
    const site = mockSite();
    server.use(
      http.get('/api/admin/sites-management/site-1/api-keys', () =>
        HttpResponse.json({ data: keys }),
      ),
      http.post(
        '/api/admin/sites-management/site-1/api-keys',
        async ({ request }) => {
          const body = (await request.json()) as { name: string };
          keys = [apiKey({ name: body.name })];
          site.setAccessMode('api_key_required');
          return HttpResponse.json({
            data: { ...keys[0], key: 'cms_live_secret_123' },
          });
        },
      ),
    );
    renderSiteSettings('/sites/site-1/api-keys');

    expect(await screen.findByText('No API keys yet')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'New key' }));
    const createDialog = await screen.findByRole('dialog');
    expect(
      within(createDialog).getByText(/also turns on “Require an API key”/),
    ).toBeInTheDocument();
    await user.type(
      within(createDialog).getByLabelText('Name'),
      'Production App',
    );
    await user.click(
      within(createDialog).getByRole('button', { name: 'Create key' }),
    );

    expect(await screen.findByText('cms_live_secret_123')).toBeInTheDocument();
    const acknowledge = screen.getByRole('button', {
      name: 'I have copied the key',
    });
    expect(acknowledge).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Copy API key' }));
    await user.click(acknowledge);

    await waitFor(() =>
      expect(screen.queryByText('cms_live_secret_123')).not.toBeInTheDocument(),
    );
    expect(screen.getByText('Production App')).toBeInTheDocument();
    expect(toast.success).toHaveBeenCalledWith('API key created');
  });

  it('revokes an active key after confirmation', async () => {
    const user = userEvent.setup();
    let keys = [apiKey()];
    mockSite({ api_access_mode: 'api_key_required' });
    server.use(
      http.get('/api/admin/sites-management/site-1/api-keys', () =>
        HttpResponse.json({ data: keys }),
      ),
      http.post(
        '/api/admin/sites-management/site-1/api-keys/:keyId/revoke',
        () => {
          keys = keys.map((key) => ({
            ...key,
            revoked_at: '2026-01-02T00:00:00Z',
            is_active: false,
          }));
          return HttpResponse.json({ data: {} });
        },
      ),
    );
    renderSiteSettings('/sites/site-1/api-keys');

    await user.click(
      await screen.findByRole('button', { name: 'Revoke Production App' }),
    );
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }));

    expect(await screen.findByText('Revoked')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Revoke Production App' }),
    ).not.toBeInTheDocument();
    expect(toast.success).toHaveBeenCalledWith('API key revoked');
  });

  it('flags a protected API that has no active key', async () => {
    mockSite({ api_access_mode: 'api_key_required' });
    renderSiteSettings('/sites/site-1/api');

    expect(
      await screen.findByText(
        /no active key, so the API refuses every request/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Create a key' })).toHaveAttribute(
      'href',
      '/sites/site-1/api-keys',
    );
  });

  it('returns to the sites list after deleting the site', async () => {
    const user = userEvent.setup();
    mockSite();
    renderSiteSettings('/sites/site-1/danger');

    await user.click(
      await screen.findByRole('button', { name: 'Delete site' }),
    );
    const dialog = await screen.findByRole('alertdialog');
    await user.type(within(dialog).getByLabelText('Site ID or name'), 'site-1');
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete site' }),
    );

    expect(await screen.findByText('Sites Listing')).toBeInTheDocument();
    expect(toast.success).toHaveBeenCalledWith('Site deleted');
  });

  it('adds and edits cache policies in a dialog', async () => {
    const user = userEvent.setup();
    mockSite();
    let policies: APICachePolicy[] = [];
    const sent: APICachePolicy[] = [];
    server.use(
      http.get('/api/admin/api-cache-policies', () =>
        HttpResponse.json({ data: policies }),
      ),
      http.post('/api/admin/api-cache-policies', async ({ request }) => {
        const body = (await request.json()) as APICachePolicy;
        sent.push(body);
        policies = [{ ...body, id: 'policy-1' }];
        return HttpResponse.json({ data: policies[0] }, { status: 201 });
      }),
      http.put('/api/admin/api-cache-policies/:id', async ({ request }) => {
        const body = (await request.json()) as APICachePolicy;
        sent.push(body);
        policies = [{ ...body, id: 'policy-1' }];
        return HttpResponse.json({ data: policies[0] });
      }),
    );
    renderSiteSettings('/sites/site-1/caching');

    expect(await screen.findByText('No cache policies')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Add policy' }));
    let dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Name'), 'Articles');
    const path = within(dialog).getByLabelText('Path');
    await user.clear(path);
    await user.type(path, '/content/article*');
    await user.click(
      within(dialog).getByRole('button', { name: 'Add policy' }),
    );

    expect(await screen.findByText('Articles')).toBeInTheDocument();
    expect(sent[0]).toMatchObject({
      site_id: 'site-1',
      name: 'Articles',
      path_pattern: '/content/article*',
      server_ttl_seconds: 3600,
      browser_max_age_seconds: 60,
    });
    expect(
      screen.getByText('Server 1h · Browser 1m · CDN 1h'),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Edit Articles' }));
    dialog = await screen.findByRole('dialog');
    const browser = within(dialog).getByLabelText('Browser max age');
    await user.clear(browser);
    await user.type(browser, '300');
    await user.click(
      within(dialog).getByRole('button', { name: 'Save policy' }),
    );

    expect(
      await screen.findByText('Server 1h · Browser 5m · CDN 1h'),
    ).toBeInTheDocument();
    expect(sent[1]).toMatchObject({ browser_max_age_seconds: 300 });
  });

  it('sends an unknown section back to the site', async () => {
    mockSite();
    renderSiteSettings('/sites/site-1/settings');

    expect(
      await screen.findByRole('heading', { name: 'General', level: 2 }),
    ).toBeInTheDocument();
  });
});
