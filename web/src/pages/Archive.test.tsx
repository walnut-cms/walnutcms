import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Archive } from './Archive';

describe('Archive page', () => {
  it('restores archived content entries', async () => {
    const user = userEvent.setup();

    server.use(
      http.get('/api/admin/site-1/archive', () =>
        HttpResponse.json({
          data: [
            {
              id: 'entry-archived',
              slug: 'old-story',
              display_title: 'Old Story',
              archived_at: '2026-01-03T00:00:00Z',
              updated_at: '2026-01-03T00:00:00Z',
              content_type: { key: 'article' },
            },
          ],
          meta: { total: 1, limit: 20, offset: 0, hasMore: false },
        }),
      ),
      http.post(
        '/api/admin/site-1/content/article/entry-archived/restore',
        () => HttpResponse.json({ data: {} }),
      ),
    );

    renderWithProviders(<Archive />, { initialSiteId: 'site-1' });

    await waitFor(() =>
      expect(screen.getByText('Old Story')).toBeInTheDocument(),
    );
    await user.click(screen.getByRole('button', { name: /Restore/i }));

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Entry restored'),
    );
  });

  it('deletes archived content entries permanently', async () => {
    const user = userEvent.setup();

    server.use(
      http.get('/api/admin/site-1/archive', () =>
        HttpResponse.json({
          data: [
            {
              id: 'entry-archived',
              slug: 'old-story',
              display_title: 'Old Story',
              archived_at: '2026-01-03T00:00:00Z',
              updated_at: '2026-01-03T00:00:00Z',
              content_type: { key: 'article' },
            },
          ],
          meta: { total: 1, limit: 20, offset: 0, hasMore: false },
        }),
      ),
      http.delete('/api/admin/site-1/content/article/entry-archived', () =>
        HttpResponse.json({ data: {} }),
      ),
    );

    renderWithProviders(<Archive />, { initialSiteId: 'site-1' });

    await waitFor(() =>
      expect(screen.getByText('Old Story')).toBeInTheDocument(),
    );
    await user.click(screen.getByRole('button', { name: /Delete/i }));
    const confirmation = await screen.findByRole('alertdialog', {
      name: 'Delete “Old Story” permanently?',
    });
    await user.click(
      within(confirmation).getByRole('button', { name: 'Delete' }),
    );

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Entry deleted'),
    );
  });
});
