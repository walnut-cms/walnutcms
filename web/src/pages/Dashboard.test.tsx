import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Dashboard } from './Dashboard';

const selectedSite = {
  id: 'site-1',
  name: 'Selected Site',
  domain: 'selected.example.com',
  storage_provider: 'r2',
  is_active: true,
  ai_available: false,
  role: 'restricted',
  permissions: [] as string[],
  created_at: '2026-01-01T00:00:00Z',
};

describe('Dashboard page', () => {
  it('loads one content summary regardless of the number of content types', async () => {
    let summaries = 0;
    let contentLists = 0;
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([{ ...selectedSite, permissions: ['content:view'] }]),
      ),
      http.get('/api/admin/site-1/content-types', () =>
        HttpResponse.json({
          data: Array.from({ length: 20 }, (_, i) => ({
            id: `type-${i}`,
            key: `type_${i}`,
            name: `Type ${i}`,
            schema: { fields: [] },
          })),
        }),
      ),
      http.get('/api/admin/site-1/dashboard', () => {
        summaries += 1;
        return HttpResponse.json({
          data: {
            total: 40,
            stage_counts: { draft: 40 },
            recent: [],
            my_recent: [],
          },
        });
      }),
      http.get('/api/admin/site-1/content/:typeKey', () => {
        contentLists += 1;
        return HttpResponse.json({ data: [], meta: { total: 0 } });
      }),
    );
    renderWithProviders(<Dashboard />, { initialSiteId: 'site-1' });
    await waitFor(() =>
      expect(screen.getAllByText('40').length).toBeGreaterThan(0),
    );
    expect(summaries).toBe(1);
    expect(contentLists).toBe(0);
  });

  it('does not request audit data when the selected site denies access', async () => {
    let auditRequests = 0;
    server.use(
      http.get('/api/admin/sites', () => HttpResponse.json([selectedSite])),
      http.get('/api/admin/site-1/audit-logs', () => {
        auditRequests += 1;
        return HttpResponse.json({
          data: [],
          meta: { total: 0, limit: 5, offset: 0, hasMore: false },
        });
      }),
    );

    renderWithProviders(<Dashboard />, { initialSiteId: 'site-1' });

    expect(await screen.findByText('Welcome back, Admin')).toBeInTheDocument();
    expect(screen.queryByText('Recent activity')).not.toBeInTheDocument();
    expect(auditRequests).toBe(0);
  });

  it('requests audit data when the selected site grants access', async () => {
    let auditRequests = 0;
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-1',
          email: 'author@example.com',
          name: 'Site Author',
          role: 'author',
          permissions: [],
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: false,
        }),
      ),
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          {
            ...selectedSite,
            role: 'auditor',
            permissions: ['audit:view_own'],
          },
        ]),
      ),
      http.get('/api/admin/site-1/audit-logs', () => {
        auditRequests += 1;
        return HttpResponse.json({
          data: [],
          meta: { total: 0, limit: 5, offset: 0, hasMore: false },
        });
      }),
    );

    renderWithProviders(<Dashboard />, { initialSiteId: 'site-1' });

    expect(await screen.findByText('Recent activity')).toBeInTheDocument();
    await waitFor(() => expect(auditRequests).toBe(1));
  });

  it('tells a super admin about an available update', async () => {
    server.use(
      http.get('/api/admin/system/update', () =>
        HttpResponse.json({
          data: {
            supported: true,
            current_version: 'v1.2.0',
            latest_version: 'v1.3.0',
            update_available: true,
            phase: 'available',
            checked_at: '2026-01-01T00:00:00Z',
          },
        }),
      ),
    );
    renderWithProviders(<Dashboard />, { initialSiteId: 'site-1' });
    expect(
      await screen.findByText('WalnutCMS v1.3.0 is available.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View update' })).toHaveAttribute(
      'href',
      '/settings/updates',
    );
  });

  it('does not ask for updates for other users', async () => {
    let requests = 0;
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-1',
          email: 'editor@example.com',
          name: 'Editor',
          role: 'admin',
          is_active: true,
        }),
      ),
      http.get('/api/admin/system/update', () => {
        requests += 1;
        return HttpResponse.json({ data: {} });
      }),
    );
    renderWithProviders(<Dashboard />, { initialSiteId: 'site-1' });
    expect(await screen.findByText(/Welcome back,/)).toBeInTheDocument();
    expect(requests).toBe(0);
  });
});
