import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { SiteAnalytics } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Analytics } from './Analytics';

const site = {
  id: 'site-1',
  name: 'Selected Site',
  domain: 'selected.example.com',
  storage_provider: 'r2',
  is_active: true,
  ai_available: false,
  role: 'restricted',
  permissions: ['analytics:view'],
  created_at: '2026-01-01T00:00:00Z',
};

function days(count: number) {
  return Array.from({ length: count }, (_, i) => {
    const date = new Date(2026, 9, 20 - (count - 1) + i);
    return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`;
  });
}

function summary(range: 7 | 30 | 90): SiteAnalytics {
  const dates = days(range);
  return {
    range_days: range,
    timezone: 'UTC',
    generated_at: '2026-10-20T00:00:00Z',
    content: {
      published: 4,
      published_daily: dates.map((date) => ({ date, count: 0 })),
    },
    forms: {
      submissions: 6,
      spam: 2,
      daily: dates.map((date) => ({ date, count: 0 })),
    },
    assets: {
      total: 12,
      total_bytes: 2048,
      uploaded: 3,
      daily: dates.map((date) => ({ date, count: 0 })),
    },
    webhooks: {
      active_endpoints: 1,
      deliveries_24h: 10,
      success_rate: 90,
      pending_count: 0,
    },
    api: {
      requests: range === 7 ? 1234 : 5678,
      client_errors: 10,
      server_errors: 2,
      cache_hits: range === 7 ? 617 : 2839,
      avg_duration_ms: 18,
      daily: dates.map((date) => ({ date, requests: 10, errors: 1 })),
      protocols: [{ key: 'rest', label: 'REST', requests: 800 }],
      content_types: [{ key: 'article', label: 'Articles', requests: 900 }],
      api_keys: [{ key: '', label: 'No API key', requests: 700 }],
    },
  };
}

describe('Analytics page', () => {
  it('shows the summary and refetches when the range changes', async () => {
    const requests: string[] = [];
    server.use(
      http.get('/api/admin/sites', () => HttpResponse.json([site])),
      http.get('/api/admin/site-1/analytics', ({ request }) => {
        const url = new URL(request.url);
        requests.push(url.searchParams.get('range') ?? '');
        expect(url.searchParams.get('tz')).toBeTruthy();
        const range = Number(url.searchParams.get('range')) as 7 | 30 | 90;
        return HttpResponse.json({ data: summary(range) });
      }),
    );

    renderWithProviders(<Analytics />, {
      route: '/analytics',
      initialSiteId: 'site-1',
    });

    expect(await screen.findByText('5,678')).toBeInTheDocument();
    expect(screen.getByText('Articles')).toBeInTheDocument();
    expect(screen.getByText('50.0%')).toBeInTheDocument();
    expect(screen.getByText('90.0%')).toBeInTheDocument();
    expect(screen.getByText(/2 flagged as spam/)).toBeInTheDocument();
    expect(requests).toEqual(['30']);

    await userEvent.click(screen.getByRole('combobox', { name: 'Date range' }));
    await userEvent.click(
      await screen.findByRole('option', { name: 'Last 7 days' }),
    );
    await waitFor(() => expect(screen.getByText('1,234')).toBeInTheDocument());
    expect(requests).toEqual(['30', '7']);
  });

  it('shows an error with a working retry instead of loading forever', async () => {
    let failing = true;
    server.use(
      http.get('/api/admin/sites', () => HttpResponse.json([site])),
      http.get('/api/admin/site-1/analytics', () =>
        failing
          ? HttpResponse.json(
              {
                error: {
                  code: 'internal_error',
                  message: 'Failed to load analytics',
                },
              },
              { status: 500 },
            )
          : HttpResponse.json({ data: summary(30) }),
      ),
    );

    renderWithProviders(<Analytics />, {
      route: '/analytics',
      initialSiteId: 'site-1',
    });

    const retry = await screen.findByRole(
      'button',
      { name: 'Retry' },
      { timeout: 10_000 },
    );
    expect(screen.getByText(/could not be loaded/)).toBeInTheDocument();
    expect(screen.queryByText('API requests')).not.toBeInTheDocument();

    failing = false;
    await userEvent.click(retry);
    expect(await screen.findByText('5,678')).toBeInTheDocument();
    expect(screen.queryByText(/could not be loaded/)).not.toBeInTheDocument();
  });

  it('does not show made-up zeros while loading', async () => {
    server.use(
      http.get('/api/admin/sites', () => HttpResponse.json([site])),
      http.get('/api/admin/site-1/analytics', () => new Promise(() => {})),
    );

    renderWithProviders(<Analytics />, {
      route: '/analytics',
      initialSiteId: 'site-1',
    });

    expect(await screen.findByText('Spam is excluded.')).toBeInTheDocument();
    expect(screen.queryByText(/flagged as spam/)).not.toBeInTheDocument();
    expect(screen.queryByText(/assets using/)).not.toBeInTheDocument();
    expect(screen.queryByText('0 / 0')).not.toBeInTheDocument();
  });

  it('does not request analytics without permission', async () => {
    let requested = false;
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([{ ...site, permissions: [] }]),
      ),
      http.get('/api/admin/site-1/analytics', () => {
        requested = true;
        return HttpResponse.json({ data: summary(30) });
      }),
    );

    renderWithProviders(<Analytics />, {
      route: '/analytics',
      initialSiteId: 'site-1',
    });

    expect(
      await screen.findByText(
        'You do not have permission to view analytics for this site.',
      ),
    ).toBeInTheDocument();
    expect(requested).toBe(false);
  });
});
