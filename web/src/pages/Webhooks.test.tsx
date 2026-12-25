import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Webhooks } from './Webhooks';

const stats = {
  active_endpoints: 1,
  deliveries_24h: 12,
  success_rate: 95,
  pending_count: 0,
};

function handlers(items: unknown[]) {
  server.use(
    http.get('/api/admin/site-1/webhooks/stats', () =>
      HttpResponse.json({ data: stats }),
    ),
    http.get('/api/admin/site-1/webhooks', () =>
      HttpResponse.json({
        data: items,
        meta: { total: items.length, limit: 20, offset: 0 },
      }),
    ),
  );
}

describe('Webhooks', () => {
  it('renders site statistics and the empty state', async () => {
    handlers([]);
    renderWithProviders(<Webhooks />, { initialSiteId: 'site-1' });

    expect(
      await screen.findByText(
        'No webhooks have been configured for this site.',
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText('12')).toBeInTheDocument();
    expect(await screen.findByText('95.0%')).toBeInTheDocument();
  });

  it('renders endpoint health and events', async () => {
    handlers([
      {
        id: 'webhook-1',
        site_id: 'site-1',
        name: 'Production rebuild',
        description: '',
        url: 'https://hooks.example.com/deploy',
        status: 'active',
        api_version: '2026-07-01',
        event_types: ['content.entry.published'],
        filters: {
          content_type_keys: [],
          from_stage_keys: [],
          to_stage_keys: [],
          actor_types: [],
          actor_ids: [],
          sources: [],
          asset_mime_types: [],
        },
        payload_mode: 'full',
        payload_mappings: [],
        headers: [],
        log_retention_days: 30,
        health: {
          status: 'healthy',
          deliveries_24h: 12,
          success_rate: 100,
          pending_count: 0,
          consecutive_failures: 0,
        },
        created_at: '2026-07-25T00:00:00Z',
        updated_at: '2026-07-25T00:00:00Z',
      },
    ]);
    renderWithProviders(<Webhooks />, { initialSiteId: 'site-1' });

    expect(await screen.findByText('Production rebuild')).toBeInTheDocument();
    expect(screen.getByText('content.entry.published')).toBeInTheDocument();
    await waitFor(() =>
      // The health badge shows the translated label, not the raw status.
      expect(screen.getByText('Healthy')).toBeInTheDocument(),
    );
  });
});
