import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { TaxonomyTerm } from '@/lib/api';
import { renderWithProviders, resetBrowserStorage } from '@/test/render';
import { server } from '@/test/server';
import { Taxonomies } from './Taxonomies';

const TERMS = Array.from({ length: 120 }, (_, index): TaxonomyTerm => {
  const number = String(index + 1).padStart(3, '0');
  return {
    id: `term-${number}`,
    taxonomy_definition_id: 'taxonomy-categories',
    site_id: 'site-1',
    // The second term sits under one from the last page.
    parent_id: number === '002' ? 'term-120' : null,
    name: `Term ${number}`,
    slug: `term-${number}`,
    description: '',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  };
});

/** Serves TERMS the way the API does. */
function serveTerms() {
  server.use(
    http.get('/api/admin/site-1/taxonomies/:key/terms', ({ request }) => {
      const url = new URL(request.url);
      const search = url.searchParams.get('search')?.toLowerCase() ?? '';
      const ids = url.searchParams.get('ids')?.split(',');
      const limit = Number(url.searchParams.get('limit') ?? 20);
      const offset = Number(url.searchParams.get('offset') ?? 0);
      const matches = TERMS.filter(
        (term) =>
          term.name.toLowerCase().includes(search) &&
          (!ids || ids.includes(term.id)),
      );
      return HttpResponse.json({
        data: matches.slice(offset, offset + limit),
        meta: {
          total: matches.length,
          limit,
          offset,
          hasMore: offset + limit < matches.length,
        },
      });
    }),
  );
}

describe('Taxonomies page', () => {
  beforeEach(() => resetBrowserStorage());

  it('shows one page of terms and searches all of them', async () => {
    serveTerms();
    const user = userEvent.setup();
    renderWithProviders(<Taxonomies />, { initialSiteId: 'site-1' });

    expect(await screen.findByText('Term 001')).toBeInTheDocument();
    expect(screen.getByText('Showing 1–50 of 120 terms')).toBeInTheDocument();
    expect(screen.queryByText('Term 051')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByText('Term 051')).toBeInTheDocument();

    const search = screen.getByRole('searchbox', { name: 'Search terms' });
    await user.type(search, 'term 11');
    expect(await screen.findByText('Term 110')).toBeInTheDocument();
    expect(screen.getByText('Showing 1–10 of 10 terms')).toBeInTheDocument();

    await user.clear(search);
    expect(
      await screen.findByText('Showing 1–50 of 120 terms'),
    ).toBeInTheDocument();
    expect(search).toBeInTheDocument();
  });

  it('names a parent from another page and finds a new one by searching', async () => {
    serveTerms();
    let saved: Record<string, unknown> | undefined;
    server.use(
      http.put(
        '/api/admin/site-1/taxonomies/:key/terms/:termId',
        async ({ request }) => {
          saved = (await request.json()) as Record<string, unknown>;
          return HttpResponse.json({ data: { ...TERMS[1], ...saved } });
        },
      ),
    );
    const user = userEvent.setup();
    renderWithProviders(<Taxonomies />, { initialSiteId: 'site-1' });

    await user.click(
      await screen.findByRole('button', { name: 'Edit Term 002' }),
    );
    const dialog = await screen.findByRole('dialog', { name: 'Edit term' });
    const parent = within(dialog).getByRole('combobox', {
      name: 'Parent term',
    });
    await waitFor(() => expect(parent).toHaveTextContent('Term 120'));

    await user.click(parent);
    await user.type(
      await screen.findByRole('combobox', { name: 'Search terms' }),
      'term 099',
    );
    await user.click(await screen.findByRole('option', { name: 'Term 099' }));
    expect(parent).toHaveTextContent('Term 099');

    await user.click(within(dialog).getByRole('button', { name: 'Save term' }));
    await waitFor(() => expect(saved?.parent_id).toBe('term-099'));
  });

  it('does not offer a term as its own parent', async () => {
    serveTerms();
    const user = userEvent.setup();
    renderWithProviders(<Taxonomies />, { initialSiteId: 'site-1' });

    await user.click(
      await screen.findByRole('button', { name: 'Edit Term 003' }),
    );
    await user.click(
      await screen.findByRole('combobox', { name: 'Parent term' }),
    );
    expect(
      await screen.findByRole('option', { name: 'Term 004' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('option', { name: 'Term 003' }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByText('Showing the first 50. Search to find more.'),
    ).toBeInTheDocument();
  });
});
