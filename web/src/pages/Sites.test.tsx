import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Sites } from './Sites';

describe('Sites page', () => {
  it('renders safe site summary data', async () => {
    renderWithProviders(<Sites />);

    await waitFor(() =>
      expect(screen.getByText('Primary Site')).toBeInTheDocument(),
    );
    expect(screen.getByText('Cloudflare R2')).toBeInTheDocument();
    expect(screen.queryByText(/bucket/i)).not.toBeInTheDocument();
  });

  it('opens a site when its row is clicked', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={['/sites']}>
        <Routes>
          <Route path="/sites" element={<Sites />} />
          <Route path="/sites/:id" element={<div>Site page</div>} />
        </Routes>
      </MemoryRouter>,
      { withRouter: false },
    );

    await user.click(await screen.findByText('Cloudflare R2'));
    expect(await screen.findByText('Site page')).toBeInTheDocument();
  });

  it('asks before deactivating a site', async () => {
    const user = userEvent.setup();
    let body: unknown;
    server.use(
      http.put('/api/admin/sites-management/:id', async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ data: {} });
      }),
    );
    renderWithProviders(<Sites />);

    await user.click(
      await screen.findByRole('button', { name: /Actions for Primary Site/i }),
    );
    await user.click(await screen.findByText('Deactivate'));
    const dialog = await screen.findByRole('alertdialog');
    expect(body).toBeUndefined();
    await user.click(
      within(dialog).getByRole('button', { name: 'Deactivate' }),
    );

    await waitFor(() => expect(body).toEqual({ is_active: false }));
  });

  it('shows the empty state when there are no sites', async () => {
    server.use(http.get('/api/admin/sites', () => HttpResponse.json([])));
    renderWithProviders(<Sites />);

    await waitFor(() =>
      expect(screen.getByText('No sites yet')).toBeInTheDocument(),
    );
  });

  it('requires typing the site id before delete and surfaces blockers', async () => {
    const user = userEvent.setup();
    server.use(
      http.delete('/api/admin/sites-management/:id', () =>
        HttpResponse.json(
          {
            error: {
              code: 'site_not_empty',
              message:
                'Site cannot be deleted while it still contains user data.',
              details: {
                blockers: [
                  { kind: 'content_entries', count: 2 },
                  { kind: 'assets', count: 1 },
                ],
                suggested_action: 'deactivate_site',
              },
            },
          },
          { status: 409 },
        ),
      ),
    );

    renderWithProviders(<Sites />);
    await waitFor(() =>
      expect(screen.getByText('Primary Site')).toBeInTheDocument(),
    );

    await user.click(
      screen.getByRole('button', { name: /Actions for Primary Site/i }),
    );
    await user.click(await screen.findByText('Delete'));

    expect(await screen.findByText(/Type the site ID/i)).toBeInTheDocument();
    const confirm = screen.getByLabelText(/Site ID or name/i);
    await user.type(confirm, 'site-1');
    await user.click(screen.getByRole('button', { name: /Delete site/i }));

    expect(await screen.findByText(/Site is not empty/i)).toBeInTheDocument();
    expect(screen.getByText(/Content entries: 2/i)).toBeInTheDocument();
    expect(screen.getByText(/Assets: 1/i)).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: /Deactivate/i }),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/media removed|objects deleted/i),
    ).not.toBeInTheDocument();
  });
});
