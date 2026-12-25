import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { Route, Routes } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { AgentAuthorization } from '@/lib/api';
import { leaveApp } from '@/lib/browser';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { ConnectApp } from './ConnectApp';

vi.mock('@/lib/browser', () => ({ leaveApp: vi.fn() }));

const request: AgentAuthorization = {
  id: 'req-1',
  client_name: 'Example agent',
  client_id: 'https://app.example.com/client.json',
  client_host: 'app.example.com',
  redirect_host: 'app.example.com',
  requested_scopes: ['content:read', 'content:write', 'content:publish'],
  expires_at: '2026-12-07T12:00:00Z',
  scopes: [
    { key: 'content:read', label: 'Read content', description: 'Read.' },
    { key: 'schema:read', label: 'Read schema', description: 'Schema.' },
    { key: 'content:write', label: 'Write drafts', description: 'Write.' },
    { key: 'content:publish', label: 'Publish', description: 'Publish.' },
  ],
  sites: [
    {
      id: 'site-1',
      name: 'Main site',
      role: 'editor',
      scopes: ['content:read', 'content:write'],
      publish_allowed: false,
    },
  ],
};

function renderConsent() {
  return renderWithProviders(
    <Routes>
      <Route path="/connect/:id" element={<ConnectApp />} />
    </Routes>,
    { route: '/connect/req-1' },
  );
}

describe('ConnectApp', () => {
  it('grants only the chosen permissions and returns to the app', async () => {
    let approved: unknown;
    server.use(
      http.get('/api/admin/agents/authorizations/req-1', () =>
        HttpResponse.json({ data: request }),
      ),
      http.post(
        '/api/admin/agents/authorizations/req-1/approve',
        async ({ request: body }) => {
          approved = await body.json();
          return HttpResponse.json({
            data: { redirect_url: 'https://app.example.com/callback?code=x' },
          });
        },
      ),
    );
    const user = userEvent.setup();
    renderConsent();

    expect(
      await screen.findByRole('heading', { name: 'Connect Example agent' }),
    ).toBeInTheDocument();
    // Only requested scopes are offered; publishing is unavailable because
    // the site does not allow agents to publish.
    expect(screen.queryByLabelText(/Read schema/)).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: /Publish/ })).toBeDisabled();
    expect(screen.getByRole('checkbox', { name: /Main site/ })).toBeChecked();

    await user.click(screen.getByRole('checkbox', { name: /Write drafts/ }));
    await user.click(screen.getByRole('button', { name: 'Allow' }));

    await waitFor(() =>
      expect(leaveApp).toHaveBeenCalledWith(
        'https://app.example.com/callback?code=x',
      ),
    );
    expect(approved).toEqual({
      site_ids: ['site-1'],
      scopes: ['content:read'],
    });
  });

  it('refuses a site that would get none of the chosen permissions', async () => {
    server.use(
      http.get('/api/admin/agents/authorizations/req-1', () =>
        HttpResponse.json({
          data: {
            ...request,
            sites: [
              ...request.sites,
              {
                id: 'site-2',
                name: 'Docs site',
                role: 'viewer',
                scopes: ['content:read'],
                publish_allowed: false,
              },
            ],
          },
        }),
      ),
    );
    const user = userEvent.setup();
    renderConsent();

    await user.click(
      await screen.findByRole('checkbox', { name: /Main site/ }),
    );
    await user.click(screen.getByRole('checkbox', { name: /Docs site/ }));
    await user.click(screen.getByRole('checkbox', { name: /Write drafts/ }));
    expect(screen.getByRole('button', { name: 'Allow' })).toBeDisabled();
    expect(
      screen.getByText(
        /None of the chosen permissions is available on Docs site/,
      ),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('checkbox', { name: /Read content/ }));
    expect(screen.getByRole('button', { name: 'Allow' })).toBeEnabled();
  });

  it('explains an expired request', async () => {
    server.use(
      http.get('/api/admin/agents/authorizations/req-1', () =>
        HttpResponse.json(
          {
            error: {
              code: 'authorization_not_found',
              message: 'expired',
            },
          },
          { status: 404 },
        ),
      ),
    );
    renderConsent();

    expect(
      await screen.findByText(/expired or was already answered/i),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  });
});
