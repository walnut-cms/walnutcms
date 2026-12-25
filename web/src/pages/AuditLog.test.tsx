import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { AuditLog } from './AuditLog';

describe('AuditLog page', () => {
  it('uses the selected-site permissions instead of global permissions', async () => {
    let auditRequests = 0;
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          {
            id: 'site-1',
            name: 'Restricted Site',
            domain: 'restricted.example.com',
            storage_provider: 'r2',
            is_active: true,
            ai_available: false,
            role: 'restricted',
            permissions: [],
            created_at: '2026-01-01T00:00:00Z',
          },
        ]),
      ),
      http.get('/api/admin/site-1/audit-logs', () => {
        auditRequests += 1;
        return HttpResponse.json({
          data: [],
          meta: { total: 0, limit: 50, offset: 0, hasMore: false },
        });
      }),
    );

    renderWithProviders(<AuditLog />, {
      route: '/audit',
      initialSiteId: 'site-1',
    });

    expect(
      await screen.findByText(
        'You do not have permission to view the audit log.',
      ),
    ).toBeInTheDocument();
    expect(auditRequests).toBe(0);
  });

  it('renders audit events from the API', async () => {
    server.use(
      http.get('/api/admin/site-1/audit-logs', () =>
        HttpResponse.json({
          data: [
            {
              id: 'log-1',
              action: 'publish',
              entity_type: 'content',
              entity_id: 'entry-1',
              new_values: { title: 'Launch article', status: 'published' },
              ip_address: '203.0.113.5',
              created_at: new Date().toISOString(),
              user: { id: 'u1', name: 'Maya Patel', email: 'maya@example.com' },
            },
          ],
          meta: { total: 1, limit: 50, offset: 0, hasMore: false },
        }),
      ),
    );

    renderWithProviders(<AuditLog />, {
      route: '/audit',
      initialSiteId: 'site-1',
    });

    await waitFor(() =>
      expect(
        screen.getByRole('heading', { name: 'Audit log' }),
      ).toBeInTheDocument(),
    );
    expect(await screen.findByText('Maya Patel')).toBeInTheDocument();
    expect(
      screen.getByText('Published content “Launch article”'),
    ).toBeInTheDocument();
    expect(screen.getByText('Status: Published')).toBeInTheDocument();
    expect(screen.getByText('Publish')).toBeInTheDocument();
  });

  it('shows an empty state when there are no events', async () => {
    renderWithProviders(<AuditLog />, {
      route: '/audit',
      initialSiteId: 'site-1',
    });

    await waitFor(() =>
      expect(
        screen.getByRole('heading', { name: 'Audit log' }),
      ).toBeInTheDocument(),
    );
    expect(
      await screen.findByText('No audit events recorded yet.'),
    ).toBeInTheDocument();
  });
});
