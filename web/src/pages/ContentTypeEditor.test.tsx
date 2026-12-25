import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes, useParams } from 'react-router';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { ContentTypeEditor } from './ContentTypeEditor';

function SavedType() {
  const { typeKey } = useParams();
  return <div>Saved {typeKey}</div>;
}

function renderEditor(route: string, savedRoute = false) {
  return renderWithProviders(
    <MemoryRouter initialEntries={[route]}>
      <Routes>
        <Route path="/content-types/new" element={<ContentTypeEditor />} />
        <Route
          path="/content-types/:typeKey"
          element={savedRoute ? <SavedType /> : <ContentTypeEditor />}
        />
        <Route path="/content-types" element={<div>Content types list</div>} />
      </Routes>
    </MemoryRouter>,
    { withRouter: false, initialSiteId: 'site-1' },
  );
}

describe('ContentTypeEditor page', () => {
  it('creates a content type with keys made from its labels', async () => {
    const user = userEvent.setup();
    let sent: Record<string, unknown> | undefined;
    server.use(
      http.post('/api/admin/site-1/content-types', async ({ request }) => {
        sent = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json(
          { data: { ...sent, id: 'type-new' } },
          { status: 201 },
        );
      }),
    );
    renderEditor('/content-types/new', true);

    await user.type(await screen.findByLabelText('Name'), 'Author profile');
    expect(screen.getByLabelText('Key')).toHaveValue('author_profile');

    await user.click(screen.getByRole('button', { name: 'Add field' }));
    await user.type(screen.getByLabelText('Label'), 'Short bio');

    await user.click(
      screen.getByRole('button', { name: 'Create content type' }),
    );

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Content type created'),
    );
    expect(sent).toMatchObject({
      key: 'author_profile',
      name: 'Author profile',
      title_field: 'title',
      slug_field: 'title',
      workflow_key: 'editorial_default',
      schema: {
        fields: [
          { key: 'title', label: 'Title', type: 'text', required: true },
          { key: 'short_bio', label: 'Short bio', type: 'text' },
        ],
      },
    });
    expect(await screen.findByText('Saved author_profile')).toBeInTheDocument();
  });

  it('shows problems beside their inputs instead of saving', async () => {
    const user = userEvent.setup();
    let posted = false;
    server.use(
      http.post('/api/admin/site-1/content-types', () => {
        posted = true;
        return HttpResponse.json({ data: {} }, { status: 201 });
      }),
    );
    renderEditor('/content-types/new');

    await screen.findByLabelText('Name');
    await user.click(screen.getByRole('button', { name: 'Add field' }));
    await user.click(
      screen.getByRole('button', { name: 'Create content type' }),
    );

    expect(await screen.findByText('Enter a name.')).toBeInTheDocument();
    expect(screen.getByText('Enter a label.')).toBeInTheDocument();
    expect(screen.getByLabelText('Name')).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    expect(posted).toBe(false);
  });

  it('refuses a key another content type already uses', async () => {
    const user = userEvent.setup();
    renderEditor('/content-types/new');

    await user.type(await screen.findByLabelText('Name'), 'Article');
    await user.click(
      screen.getByRole('button', { name: 'Create content type' }),
    );

    expect(
      await screen.findByText('Another content type uses this key.'),
    ).toBeInTheDocument();
  });

  it('creates a type that holds one entry and shows its authors', async () => {
    const user = userEvent.setup();
    let sent: Record<string, unknown> | undefined;
    server.use(
      http.post('/api/admin/site-1/content-types', async ({ request }) => {
        sent = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json(
          { data: { ...sent, id: 'type-new' } },
          { status: 201 },
        );
      }),
    );
    renderEditor('/content-types/new', true);

    await user.type(await screen.findByLabelText('Name'), 'Home');
    await user.click(screen.getByRole('switch', { name: 'One entry only' }));
    await user.click(
      screen.getByRole('switch', { name: 'Show authors to readers' }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Create content type' }),
    );

    await screen.findByText('Saved home');
    expect(sent).toMatchObject({ is_single: true, bylines_enabled: true });
  });

  it('changes the bylines of a built-in content type', async () => {
    const user = userEvent.setup();
    let sent: Record<string, unknown> | undefined;
    server.use(
      http.patch(
        '/api/admin/site-1/content-types/article/settings',
        async ({ request }) => {
          sent = (await request.json()) as Record<string, unknown>;
          return HttpResponse.json({ data: {} });
        },
      ),
    );
    renderEditor('/content-types/article');

    expect(
      await screen.findByRole('switch', { name: 'One entry only' }),
    ).toBeDisabled();
    await user.click(
      screen.getByRole('switch', { name: 'Show authors to readers' }),
    );
    await user.click(screen.getByRole('button', { name: 'Save changes' }));

    await waitFor(() => expect(sent).toMatchObject({ bylines_enabled: true }));
  });

  it('shows a built-in content type without letting it change', async () => {
    renderEditor('/content-types/article');

    expect(
      await screen.findByText(/This is a built-in content type/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'Article' }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText('Name')).toBeDisabled();
    expect(
      screen.queryByRole('button', { name: 'Save changes' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add field' })).toBeNull();
  });
});
