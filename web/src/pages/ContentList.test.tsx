import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { Link, Route, Routes, useParams } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { ContentList } from './ContentList';

it('loads one stats request and one list request and reuses counts across tabs', async () => {
  let statsRequests = 0;
  const lists: string[] = [];
  server.use(
    http.get('/api/admin/site-1/content/article/stats', () => {
      statsRequests++;
      return HttpResponse.json({
        data: { all: 1, archived: 0, stages: { draft: 1 } },
      });
    }),
    http.get('/api/admin/site-1/content/article', ({ request }) => {
      lists.push(new URL(request.url).search);
      return HttpResponse.json({
        data: new URL(request.url).searchParams.has('stage')
          ? []
          : [
              {
                id: 'one',
                display_title: 'First draft',
                current_stage_key: 'draft',
                updated_at: '2026-01-01T00:00:00Z',
              },
            ],
        meta: {
          total: new URL(request.url).searchParams.has('stage') ? 0 : 1,
          limit: 20,
          offset: 0,
          hasMore: false,
        },
      });
    }),
  );
  renderWithProviders(
    <Routes>
      <Route path="/content/:typeKey" element={<ContentList />} />
    </Routes>,
    { initialSiteId: 'site-1', route: '/content/article' },
  );
  await screen.findByText('First draft');
  await waitFor(() => expect(statsRequests).toBe(1));
  expect(lists).toHaveLength(1);
  expect(lists[0]).toContain('limit=20');
  await userEvent.click(screen.getByRole('tab', { name: /Published/ }));
  await waitFor(() => expect(lists).toHaveLength(2));
  expect(statsRequests).toBe(1);
  expect(lists[1]).toContain('stage=published');
  expect(await screen.findByText('No entries in this view.')).toBeVisible();
  await userEvent.click(
    screen.getByRole('button', { name: 'View all entries' }),
  );
  expect(await screen.findByText('First draft')).toBeVisible();
});

describe('a type that holds one entry', () => {
  const page = (items: object[]) => ({
    data: items,
    meta: { total: items.length, limit: 100, offset: 0, hasMore: false },
  });
  const renderSingle = ({
    entries = [],
    archived = [],
    route = '/content/home',
  }: {
    entries?: object[];
    archived?: object[];
    route?: string;
  }) => {
    server.use(
      http.get('/api/admin/site-1/content-types/home', () =>
        HttpResponse.json({
          data: { id: 'type-home', key: 'home', name: 'Home', is_single: true },
        }),
      ),
      http.get('/api/admin/site-1/locales', () =>
        HttpResponse.json({
          data: [
            { code: 'en', name: 'English', is_default: true },
            { code: 'fr', name: 'French', is_default: false },
          ],
        }),
      ),
      http.get('/api/admin/site-1/content/home/stats', () =>
        HttpResponse.json({
          data: {
            all: entries.length,
            archived: archived.length,
            stages: { draft: entries.length },
          },
        }),
      ),
      http.get('/api/admin/site-1/content/home', () =>
        HttpResponse.json(page(entries)),
      ),
      http.get('/api/admin/site-1/archive', () =>
        HttpResponse.json(page(archived)),
      ),
    );
    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey" element={<ContentList />} />
        <Route path="/content/:typeKey/:entryId" element={<OpenEntry />} />
      </Routes>,
      { initialSiteId: 'site-1', route },
    );
  };
  function OpenEntry() {
    return <p>Editing {useParams().entryId}</p>;
  }

  it('opens the entry in the default language', async () => {
    renderSingle({
      entries: [
        { id: 'home-fr', locale: 'fr' },
        { id: 'home-en', locale: 'en' },
      ],
    });
    expect(await screen.findByText('Editing home-en')).toBeVisible();
  });

  it('offers to create the entry while there is none', async () => {
    renderSingle({});
    expect(await screen.findByText('Not created yet')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Create' })).toHaveAttribute(
      'href',
      '/content/home/new',
    );
  });

  it('shows an archived entry to restore instead of a second one', async () => {
    renderSingle({
      archived: [
        {
          id: 'home-en',
          display_title: 'Welcome',
          current_stage_key: 'draft',
          is_archived: true,
          updated_at: '2026-01-01T00:00:00Z',
        },
      ],
    });
    expect(await screen.findByText('Welcome')).toBeVisible();
    expect(
      screen.queryByRole('button', { name: 'New entry' }),
    ).not.toBeInTheDocument();
  });
});

it('separates an empty collection from a search with no matches', async () => {
  server.use(
    http.get('/api/admin/site-1/content/article/stats', () =>
      HttpResponse.json({ data: { all: 0, archived: 0, stages: {} } }),
    ),
    http.get('/api/admin/site-1/content/article', () =>
      HttpResponse.json({
        data: [],
        meta: { total: 0, limit: 20, offset: 0, hasMore: false },
      }),
    ),
  );
  renderWithProviders(
    <Routes>
      <Route path="/content/:typeKey" element={<ContentList />} />
    </Routes>,
    { initialSiteId: 'site-1', route: '/content/article?q=missing' },
  );
  expect(await screen.findByText('No entries match “missing”.')).toBeVisible();
  await userEvent.click(screen.getByRole('button', { name: 'Clear search' }));
  expect(await screen.findByText('Create your first entry')).toBeVisible();
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'New entry' })).toBeVisible();
});

it('filters by collection author and sorts across the whole result set, clearing stale selections', async () => {
  const user = userEvent.setup();
  let params = new URLSearchParams();
  server.use(
    http.get('/api/admin/site-1/content/article/stats', () =>
      HttpResponse.json({
        data: {
          all: 1,
          archived: 0,
          stages: { draft: 1 },
          authors: [{ id: 'writer', name: 'Ada' }],
        },
      }),
    ),
    http.get('/api/admin/site-1/content/article', ({ request }) => {
      params = new URL(request.url).searchParams;
      return HttpResponse.json({
        data: [
          {
            id: 'a',
            display_title: 'News',
            slug: 'news-slug',
            current_stage_key: 'draft',
          },
        ],
        meta: { total: 1, limit: 20, offset: 0 },
      });
    }),
  );
  renderWithProviders(
    <Routes>
      <Route path="/content/:typeKey" element={<ContentList />} />
    </Routes>,
    { initialSiteId: 'site-1', route: '/content/article' },
  );
  await user.click(
    await screen.findByRole('checkbox', { name: 'Select News' }),
  );
  expect(screen.queryByText('news-slug')).not.toBeInTheDocument();
  await user.click(screen.getByRole('button', { name: /Filter by author/ }));
  await user.click(await screen.findByRole('menuitemradio', { name: 'Ada' }));
  await waitFor(() => expect(params.get('author')).toBe('writer'));
  expect(screen.queryByText('1 selected')).not.toBeInTheDocument();
  await user.click(screen.getByRole('button', { name: 'Title' }));
  await waitFor(() => expect(params.get('sort')).toBe('title'));
  expect(params.get('author')).toBe('writer');
  await user.click(screen.getByRole('button', { name: /Filter by author/ }));
  await user.click(
    await screen.findByRole('menuitemradio', { name: 'All authors' }),
  );
  await waitFor(() => expect(params.has('author')).toBe(false));
});

it('returns to the first page when navigation elsewhere changes the filters', async () => {
  const user = userEvent.setup();
  const offsets: string[] = [];
  server.use(
    http.get('/api/admin/site-1/content/article/stats', () =>
      HttpResponse.json({ data: { all: 60, archived: 0, stages: {} } }),
    ),
    http.get('/api/admin/site-1/content/article', ({ request }) => {
      const params = new URL(request.url).searchParams;
      const offset = Number(params.get('offset') ?? 0);
      offsets.push(`${params.get('search') ?? ''}@${offset}`);
      return HttpResponse.json({
        data: [
          {
            id: `entry-${offset}`,
            display_title: `Entry at ${offset}`,
            current_stage_key: 'draft',
          },
        ],
        meta: { total: 60, limit: 20, offset },
      });
    }),
  );
  renderWithProviders(
    <>
      {/* Stands in for quick search and dashboard links. */}
      <Link to="/content/article?q=news">Search news</Link>
      <Routes>
        <Route path="/content/:typeKey" element={<ContentList />} />
      </Routes>
    </>,
    { initialSiteId: 'site-1', route: '/content/article' },
  );
  await screen.findByText('Entry at 0');
  await user.click(screen.getByRole('button', { name: /Next/ }));
  await user.click(await screen.findByRole('button', { name: /Next/ }));
  expect(await screen.findByText('Entry at 40')).toBeVisible();
  await user.click(screen.getByRole('link', { name: 'Search news' }));
  await waitFor(() => expect(offsets.at(-1)).toBe('news@0'));
  expect(offsets).not.toContain('news@40');
});

it('keeps only failed entries selected after a partial bulk archive', async () => {
  const user = userEvent.setup();
  const archived: string[] = [];
  server.use(
    http.get('/api/admin/site-1/content/article', () => {
      const data = ['First', 'Second']
        .filter((id) => !archived.includes(id))
        .map((id) => ({
          id,
          display_title: id,
          slug: id.toLowerCase(),
          current_stage_key: 'draft',
          updated_at: '2026-01-01T00:00:00Z',
        }));
      return HttpResponse.json({
        data,
        meta: { total: data.length, limit: 20, offset: 0 },
      });
    }),
    http.post('/api/admin/site-1/content/article/:id/archive', ({ params }) => {
      if (params.id === 'Second')
        return new HttpResponse(null, { status: 409 });
      archived.push(String(params.id));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(
    <Routes>
      <Route path="/content/:typeKey" element={<ContentList />} />
    </Routes>,
    { initialSiteId: 'site-1', route: '/content/article' },
  );
  await user.click(
    await screen.findByRole('checkbox', {
      name: 'Select all entries on this page',
    }),
  );
  await user.click(screen.getByRole('button', { name: 'Archive' }));
  const confirm = await screen.findByRole('alertdialog');
  expect(archived).toHaveLength(0);
  await user.click(within(confirm).getByRole('button', { name: 'Archive' }));
  await waitFor(() =>
    expect(screen.queryByText('First')).not.toBeInTheDocument(),
  );
  expect(archived).toEqual(['First']);
  expect(screen.getByRole('checkbox', { name: 'Select Second' })).toBeChecked();
  expect(screen.getByText('1 selected')).toBeVisible();
});
