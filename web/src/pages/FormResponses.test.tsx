import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import { toast } from 'sonner';
import { describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { FormResponses } from './FormResponses';

function PageSearch() {
  return (
    <output aria-label="Page search">
      {decodeURIComponent(useLocation().search)}
    </output>
  );
}

function renderResponses(path = '/forms/form-1', initialSiteId = 'site-1') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/forms/:formId" element={<FormResponses />} />
        <Route path="/forms" element={<div>Forms landing</div>} />
      </Routes>
      <PageSearch />
    </MemoryRouter>,
    { withRouter: false, initialSiteId },
  );
}

describe('FormResponses page', () => {
  it('shows the first schema fields as columns and every answer in the dialog', async () => {
    const user = userEvent.setup();
    renderResponses();

    expect(
      await screen.findByRole('heading', { name: 'Contact' }),
    ).toBeInTheDocument();

    // Only the first three fields become columns, so the table fits the page.
    await waitFor(() =>
      expect(
        screen.getByRole('columnheader', { name: 'Name' }),
      ).toBeInTheDocument(),
    );
    expect(
      screen.getByRole('columnheader', { name: 'Email' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('columnheader', { name: 'Message' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('columnheader', { name: 'Consent' }),
    ).not.toBeInTheDocument();

    expect(screen.getByText('Ada')).toBeInTheDocument();
    // A missing optional answer renders an em dash.
    expect(screen.getByText('—')).toBeInTheDocument();

    await user.click(screen.getByText('Ada'));
    const dialog = await screen.findByRole('dialog', { name: 'Response' });
    expect(within(dialog).getByText('Consent')).toBeInTheDocument();
    expect(within(dialog).getByText('Yes')).toBeInTheDocument();
    expect(
      within(dialog).getByRole('link', { name: 'ada@example.com' }),
    ).toHaveAttribute('href', 'mailto:ada@example.com');
    expect(within(dialog).getByText(/1 of 1/)).toBeInTheDocument();
    expect(
      within(dialog).getByRole('button', { name: 'Next response' }),
    ).toBeDisabled();
  });

  it('deletes selected responses in bulk', async () => {
    const user = userEvent.setup();
    renderResponses();

    await user.click(await screen.findByLabelText('Select response'));
    expect(screen.getByText('1 selected')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Delete (1)' }));
    const confirmation = await screen.findByRole('alertdialog', {
      name: 'Delete 1 response?',
    });
    await user.click(
      within(confirmation).getByRole('button', { name: 'Delete' }),
    );
    await waitFor(() =>
      expect(screen.queryByText('1 selected')).not.toBeInTheDocument(),
    );
  });

  it('marks an unread response read when it is opened', async () => {
    const updates: unknown[] = [];
    server.use(
      http.put(
        '/api/admin/site-1/forms/form-1/responses/read',
        async ({ request }) => {
          updates.push(await request.json());
          return HttpResponse.json({ data: { updated: 1 } });
        },
      ),
    );
    const user = userEvent.setup();
    renderResponses();

    const view = await screen.findByRole('button', {
      name: /^View unread response from/,
    });
    expect(screen.getByRole('tab', { name: /Unread\s*1/ })).toBeInTheDocument();

    await user.click(view);
    await screen.findByRole('dialog', { name: 'Response' });
    await waitFor(() =>
      expect(updates).toEqual([{ ids: ['response-1'], read: true }]),
    );
    await user.keyboard('{Escape}');
    expect(
      await screen.findByRole('button', { name: /^View response from/ }),
    ).toBeInTheDocument();
  });

  it('refreshes the unread view after a response is read and leaves an emptied page', async () => {
    // 21 unread responses: page 2 of the unread view holds only the last one.
    const read = new Set<string>();
    const responses = Array.from({ length: 21 }, (_, index) => ({
      id: `response-${index + 1}`,
      form_id: 'form-1',
      site_id: 'site-1',
      payload: { name: `Person ${index + 1}` },
      meta: {},
      is_spam: false,
      submitted_at: '2026-01-01T00:00:00Z',
      read_at: null as string | null,
    }));
    server.use(
      http.get('/api/admin/site-1/forms/form-1/responses', ({ request }) => {
        const url = new URL(request.url);
        const offset = Number(url.searchParams.get('offset') ?? 0);
        const limit = Number(url.searchParams.get('limit') ?? 20);
        const unreadOnly = url.searchParams.get('status') === 'unread';
        const items = responses
          .map((item) => ({
            ...item,
            read_at: read.has(item.id) ? '2026-01-02T00:00:00Z' : null,
          }))
          .filter((item) => !unreadOnly || !item.read_at);
        return HttpResponse.json({
          data: items.slice(offset, offset + limit),
          meta: {
            total: items.length,
            limit,
            offset,
            hasMore: offset + limit < items.length,
          },
        });
      }),
      http.put(
        '/api/admin/site-1/forms/form-1/responses/read',
        async ({ request }) => {
          const body = (await request.json()) as { ids: string[] };
          for (const id of body.ids) read.add(id);
          return HttpResponse.json({ data: { updated: body.ids.length } });
        },
      ),
    );
    const user = userEvent.setup();
    renderResponses();

    await user.click(await screen.findByRole('tab', { name: /Unread/ }));
    await screen.findByText('Person 1');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await user.click(await screen.findByText('Person 21'));
    await screen.findByRole('dialog', { name: 'Response' });
    await waitFor(() => expect(read.has('response-21')).toBe(true));
    // The response stays listed while open; closing refetches the unread
    // list, and the now empty page 2 steps back to page 1.
    await user.keyboard('{Escape}');
    expect(await screen.findByText('Person 1')).toBeInTheDocument();
    expect(screen.queryByText('Person 21')).not.toBeInTheDocument();
    expect(screen.getByText('Showing 1–20 of 20 responses')).toBeVisible();
    expect(
      screen.queryByRole('button', { name: 'Next' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Prev' }),
    ).not.toBeInTheDocument();
  });

  it('marks every response read', async () => {
    const updates: unknown[] = [];
    server.use(
      http.put(
        '/api/admin/site-1/forms/form-1/responses/read',
        async ({ request }) => {
          updates.push(await request.json());
          return HttpResponse.json({ data: { updated: 1 } });
        },
      ),
    );
    const user = userEvent.setup();
    renderResponses();

    await user.click(
      await screen.findByRole('button', { name: 'Mark all read' }),
    );
    await waitFor(() => expect(updates).toEqual([{ all: true, read: true }]));
  });

  it('marks selected responses read', async () => {
    const user = userEvent.setup();
    renderResponses();

    await user.click(await screen.findByLabelText('Select response'));
    expect(
      screen.queryByRole('button', { name: 'Mark unread' }),
    ).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Mark read' }));
    await waitFor(() =>
      expect(screen.queryByText('1 selected')).not.toBeInTheDocument(),
    );
  });
});

/**
 * Serves a sign-up form whose list has 40 matches, 2 of them spam, and records
 * the filters of every list and export request.
 */
function serveSignupForm() {
  const lists: URLSearchParams[] = [];
  const exports: URLSearchParams[] = [];
  server.use(
    http.get('/api/admin/site-1/forms/form-1', () =>
      HttpResponse.json({
        data: {
          id: 'form-1',
          site_id: 'site-1',
          name: 'Signup',
          slug: 'signup',
          is_active: true,
          schema: {
            fields: [
              { key: 'name', label: 'Name', type: 'text' },
              { key: 'email', label: 'Email', type: 'email' },
              {
                key: 'plan',
                label: 'Plan',
                type: 'select',
                options: [
                  { label: 'Basic', value: 'basic' },
                  { label: 'Pro', value: 'pro' },
                ],
              },
              { key: 'newsletter', label: 'Newsletter', type: 'checkbox' },
            ],
          },
          response_count: 100,
          unread_count: 0,
        },
      }),
    ),
    http.get('/api/admin/site-1/forms/form-1/responses', ({ request }) => {
      const query = new URL(request.url).searchParams;
      lists.push(query);
      return HttpResponse.json({
        data: [
          {
            id: 'response-1',
            form_id: 'form-1',
            site_id: 'site-1',
            payload: { name: 'Ada', newsletter: true },
            is_spam: false,
            submitted_at: '2026-01-01T00:00:00Z',
            read_at: '2026-01-01T00:00:00Z',
          },
        ],
        meta: { total: query.get('spam') === 'false' ? 38 : 40 },
      });
    }),
    http.get(
      '/api/admin/site-1/forms/form-1/responses/export',
      ({ request }) => {
        exports.push(new URL(request.url).searchParams);
        return new HttpResponse('Name\r\nAda\r\n', {
          headers: { 'Content-Type': 'text/csv' },
        });
      },
    ),
  );
  return { lists, exports };
}

describe('FormResponses answer filters', () => {
  it('filters by checkbox and dropdown answers and keeps them in the URL', async () => {
    const { lists } = serveSignupForm();
    const user = userEvent.setup();
    renderResponses();
    const pageSearch = screen.getByRole('status', { name: 'Page search' });

    // Submenus follow the pointer by layout, which the test DOM lacks, so
    // these use the keyboard.
    await user.click(await screen.findByRole('button', { name: 'Filter' }));
    // Only fields with fixed answers can be filtered.
    expect(
      screen.getAllByRole('menuitem').map((item) => item.textContent),
    ).toEqual(['Plan', 'Newsletter']);
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowRight}');
    await screen.findByRole('menuitemradio', { name: 'Checked' });
    await user.keyboard('{ArrowDown}{Enter}');
    await waitFor(() =>
      expect(lists.at(-1)?.getAll('filter[newsletter]')).toEqual(['true']),
    );
    expect(pageSearch).toHaveTextContent('?filter[newsletter]=true');

    await user.click(screen.getByRole('button', { name: 'Filter' }));
    await user.keyboard('{ArrowDown}{ArrowRight}');
    await screen.findByRole('menuitemcheckbox', { name: 'Basic' });
    await user.keyboard('{Enter}{ArrowDown}{Enter}');
    await waitFor(() =>
      expect(lists.at(-1)?.getAll('filter[plan]')).toEqual(['basic', 'pro']),
    );
    expect(lists.at(-1)?.get('filter[newsletter]')).toBe('true');
    await user.keyboard('{Escape}');

    await user.click(
      await screen.findByRole('button', { name: 'Remove the Plan filter' }),
    );
    await waitFor(() => expect(lists.at(-1)?.has('filter[plan]')).toBe(false));
    expect(pageSearch).toHaveTextContent('?filter[newsletter]=true');
  });

  it('opens a bookmarked filter and never lists the responses without it', async () => {
    const { lists } = serveSignupForm();
    renderResponses(
      '/forms/form-1?filter[newsletter]=true&filter[gone]=x&filter[name]=Ada',
    );

    expect(
      await screen.findByRole('button', {
        name: 'Remove the Newsletter filter',
      }),
    ).toBeInTheDocument();
    expect(await screen.findByText('Ada')).toBeInTheDocument();
    for (const query of lists) {
      expect(query.get('filter[newsletter]')).toBe('true');
      expect(query.has('filter[gone]')).toBe(false);
      expect(query.has('filter[name]')).toBe(false);
    }
  });
});

describe('FormResponses export', () => {
  it('exports the filtered responses with the picked columns', async () => {
    const { exports } = serveSignupForm();
    const downloads: string[] = [];
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        downloads.push(this.download);
      });
    const user = userEvent.setup();
    renderResponses('/forms/form-1?filter[newsletter]=true');

    await screen.findByText('Ada');
    await user.click(await screen.findByRole('button', { name: 'Export CSV' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Export responses',
    });
    expect(
      await within(dialog).findByText(
        'The 38 responses that match will be exported. 2 marked as spam are left out.',
      ),
    ).toBeInTheDocument();

    const download = within(dialog).getByRole('button', { name: 'Export CSV' });
    const all = within(dialog).getByRole('checkbox', { name: 'All columns' });
    expect(all).toBeChecked();
    await user.click(all);
    // Nothing picked must never turn into "every column".
    await user.click(
      within(dialog).getByRole('checkbox', { name: 'Submitted' }),
    );
    expect(download).toBeDisabled();
    await user.click(
      within(dialog).getByRole('checkbox', { name: 'Submitted' }),
    );
    await user.click(within(dialog).getByRole('checkbox', { name: 'Email' }));
    await user.click(within(dialog).getByRole('checkbox', { name: 'Name' }));
    await user.click(download);

    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    );
    expect(exports).toHaveLength(1);
    expect(Object.fromEntries(exports[0])).toEqual({
      'filter[newsletter]': 'true',
      fields: 'name,email',
    });
    expect(downloads).toEqual(['signup-responses.csv']);
    click.mockRestore();
  });

  it('keeps the dialog open and says so when the export fails', async () => {
    serveSignupForm();
    server.use(
      http.get('/api/admin/site-1/forms/form-1/responses/export', () =>
        HttpResponse.json(
          { error: { code: 'internal_error', message: 'Export broke' } },
          { status: 500 },
        ),
      ),
    );
    const user = userEvent.setup();
    renderResponses();

    await screen.findByText('Ada');
    await user.click(await screen.findByRole('button', { name: 'Export CSV' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Export responses',
    });
    await within(dialog).findByText(/^All 38 responses will be exported\./);
    await user.click(
      within(dialog).getByRole('button', { name: 'Export CSV' }),
    );
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Export broke'),
    );
    expect(dialog).toBeInTheDocument();
  });

  it('is offered only to people who can manage forms', async () => {
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json({
          data: [
            {
              id: 'site-1',
              name: 'Primary Site',
              role: 'viewer',
              permissions: ['forms:view'],
            },
          ],
        }),
      ),
    );
    renderResponses();

    expect(await screen.findByText('Ada')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Export CSV' }),
    ).not.toBeInTheDocument();
  });
});

describe('FormResponses opened from an email', () => {
  it('opens the response in its own site, whichever was selected', async () => {
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json({
          data: [
            { id: 'site-2', name: 'Other', role: 'super_admin' },
            { id: 'site-1', name: 'Primary Site', role: 'super_admin' },
          ],
        }),
      ),
    );
    renderResponses('/forms/form-1?site=site-1&response=response-1', 'site-2');

    const dialog = await screen.findByRole('dialog', { name: 'Response' });
    expect(within(dialog).getByText(/1 of 1/)).toBeInTheDocument();
    expect(
      JSON.parse(localStorage.getItem('cms-selected-site') ?? '').state
        .currentSiteId,
    ).toBe('site-1');
  });

  it('opens a response that is not on the first page, without a position', async () => {
    const user = userEvent.setup();
    server.use(
      http.get('/api/admin/site-1/forms/form-1/responses/response-99', () =>
        HttpResponse.json({
          id: 'response-99',
          form_id: 'form-1',
          site_id: 'site-1',
          payload: { name: 'Grace' },
          meta: {},
          is_spam: false,
          submitted_at: '2025-01-01T00:00:00Z',
          read_at: '2025-01-02T00:00:00Z',
        }),
      ),
    );
    renderResponses('/forms/form-1?site=site-1&response=response-99');

    const dialog = await screen.findByRole('dialog', { name: 'Response' });
    expect(within(dialog).getByText('Grace')).toBeInTheDocument();
    expect(within(dialog).queryByText(/ of /)).not.toBeInTheDocument();
    expect(
      within(dialog).getByRole('button', { name: 'Next response' }),
    ).toBeDisabled();

    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    );
  });

  it('says so when the response is gone', async () => {
    server.use(
      http.get('/api/admin/site-1/forms/form-1/responses/gone', () =>
        HttpResponse.json(
          { error: { code: 'not_found', message: 'Response not found' } },
          { status: 404 },
        ),
      ),
    );
    renderResponses('/forms/form-1?site=site-1&response=gone');

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'That response is not here anymore. It may have been deleted.',
      ),
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });
});
