import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { useState } from 'react';
import { expect, it } from 'vitest';
import type { TaxonomyTerm } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { TermMultiSelect } from './TermPicker';

const term = (name: string): TaxonomyTerm => ({
  id: name.toLowerCase(),
  taxonomy_definition_id: 'taxonomy-tags',
  site_id: 'site-1',
  parent_id: null,
  name,
  slug: name.toLowerCase(),
  description: '',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
});

it('keeps the names of selected tags that the current search hides', async () => {
  const lookups: string[] = [];
  server.use(
    http.get('/api/admin/site-1/taxonomies/tags/terms', ({ request }) => {
      const params = new URL(request.url).searchParams;
      const ids = params.get('ids');
      if (ids) lookups.push(ids);
      const search = params.get('search') ?? '';
      const data = [term('Apple'), term('Banana'), term('Cherry')].filter(
        ({ id }) => (ids ? ids.split(',').includes(id) : id.includes(search)),
      );
      return HttpResponse.json({
        data,
        meta: { total: data.length, limit: 50, offset: 0, hasMore: false },
      });
    }),
  );

  function Picker() {
    // Apple comes with the entry; Cherry is known only by its ID, as after
    // copying an entry into another language.
    const [selected, setSelected] = useState(['apple', 'cherry']);
    return (
      <TermMultiSelect
        siteId="site-1"
        taxonomyKey="tags"
        label="Tags"
        searchPlaceholder="Search tags"
        knownTerms={[term('Apple')]}
        selectedTermIds={selected}
        onChange={setSelected}
      />
    );
  }
  const user = userEvent.setup();
  renderWithProviders(<Picker />, { initialSiteId: 'site-1' });

  expect(
    await screen.findByRole('button', { name: 'Remove Cherry' }),
  ).toBeInTheDocument();
  expect(lookups).toEqual(['cherry']);

  await user.click(screen.getByRole('button', { name: 'Add tags' }));
  const search = await screen.findByPlaceholderText('Search tags');
  // Enter before the results arrive must not pick from the previous ones.
  await user.type(search, 'ban{Enter}');
  await waitFor(() =>
    expect(
      screen.queryByRole('option', { name: 'Apple' }),
    ).not.toBeInTheDocument(),
  );
  // The first match is highlighted, so Enter picks it.
  await user.keyboard('{Enter}');
  expect(
    await screen.findByRole('button', { name: 'Remove Banana', hidden: true }),
  ).toBeInTheDocument();
  await user.clear(search);
  await user.type(search, 'app');
  await waitFor(() =>
    expect(
      screen.queryByRole('option', { name: 'Banana' }),
    ).not.toBeInTheDocument(),
  );

  await user.keyboard('{Escape}');
  for (const name of ['Apple', 'Banana', 'Cherry'])
    expect(
      screen.getByRole('button', { name: `Remove ${name}` }),
    ).toBeInTheDocument();
  expect(lookups).toEqual(['cherry']);
});
