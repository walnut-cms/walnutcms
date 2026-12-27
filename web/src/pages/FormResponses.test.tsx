import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { FormResponses } from './FormResponses';

function renderResponses(path = '/forms/form-1', initialSiteId = 'site-1') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/forms/:formId" element={<FormResponses />} />
        <Route path="/forms" element={<div>Forms landing</div>} />
      </Routes>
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
