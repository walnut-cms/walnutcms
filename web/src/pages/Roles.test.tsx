import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Roles } from './Roles';

describe('Roles page', () => {
  it('renders role cards and the permission matrix', async () => {
    renderWithProviders(<Roles />, { route: '/roles' });

    await waitFor(() =>
      expect(
        screen.getByRole('heading', { name: 'Roles & permissions' }),
      ).toBeInTheDocument(),
    );
    // Card heading + matrix column header both render the role name.
    expect(await screen.findAllByText('Super admin')).not.toHaveLength(0);
    expect(screen.getByText('Permission matrix')).toBeInTheDocument();
  });

  it('saves a permission change for a non-system role', async () => {
    let updatedBody: unknown = null;
    server.use(
      http.get('/api/admin/roles', () =>
        HttpResponse.json({
          data: {
            roles: [
              {
                id: 'role-translator',
                key: 'translator',
                name: 'Translator',
                description: 'Localize content',
                is_system: false,
                permissions: [],
                member_count: 0,
              },
            ],
            permission_catalog: [
              {
                resource: 'Content',
                permissions: [{ key: 'content:edit', label: 'Edit' }],
              },
            ],
          },
        }),
      ),
      http.put('/api/admin/roles/translator', async ({ request }) => {
        updatedBody = await request.json();
        return HttpResponse.json({ data: {} });
      }),
    );

    const user = userEvent.setup();
    renderWithProviders(<Roles />, { route: '/roles' });

    const checkbox = await screen.findByRole('checkbox');
    await user.click(checkbox);
    await user.click(screen.getByRole('button', { name: /Save changes/i }));

    await waitFor(() =>
      expect(updatedBody).toMatchObject({ permissions: ['content:edit'] }),
    );
  });
});
