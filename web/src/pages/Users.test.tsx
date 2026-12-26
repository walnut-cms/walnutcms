import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Users } from './Users';

function createUser(
  overrides: Partial<{
    id: string;
    email: string;
    name: string;
    role: string;
    is_verified: boolean;
    is_approved: boolean;
    is_active: boolean;
    must_change_password?: boolean;
    last_login_at?: string;
    created_at: string;
    updated_at: string;
  }> = {},
) {
  return {
    id: 'user-2',
    email: 'member@example.com',
    name: 'Team Member',
    role: 'editor',
    is_verified: true,
    is_approved: true,
    is_active: true,
    must_change_password: false,
    last_login_at: '2026-01-02T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

describe('Users page', () => {
  it('approves a pending user from the actions menu', async () => {
    const user = userEvent.setup();
    let users = [
      createUser({
        id: 'user-3',
        email: 'pending@example.com',
        name: 'Pending User',
        is_approved: false,
      }),
    ];

    server.use(
      http.get('/api/admin/users', ({ request }) => {
        const url = new URL(request.url);
        const page = Number(url.searchParams.get('page') ?? '1');

        return HttpResponse.json({
          data: {
            data: users,
            total: users.length,
            page,
            per_page: 20,
            total_pages: 1,
          },
        });
      }),
      http.post('/api/admin/users/:id/approve', ({ params }) => {
        users = users.map((item) =>
          item.id === params.id ? { ...item, is_approved: true } : item,
        );

        return HttpResponse.json({ data: {} });
      }),
    );

    renderWithProviders(<Users />);

    await waitFor(() =>
      expect(screen.getByText('Pending User')).toBeInTheDocument(),
    );

    const row = screen.getByText('Pending User').closest('tr');
    expect(row).not.toBeNull();

    await user.click(within(row as HTMLElement).getByRole('button'));
    await user.click(screen.getByText('Approve'));

    await waitFor(() => expect(screen.getByText('Active')).toBeInTheDocument());
    expect(screen.queryByText('Pending')).not.toBeInTheDocument();
    expect(toast.success).toHaveBeenCalledWith('User approved successfully');
  });

  it('paginates through the user list', async () => {
    const user = userEvent.setup();
    const users = [
      createUser({
        id: 'user-1',
        email: 'admin@example.com',
        name: 'Admin',
        role: 'super_admin',
      }),
      createUser({
        id: 'user-4',
        email: 'grace@example.com',
        name: 'Grace Hopper',
        role: 'admin',
      }),
    ];

    server.use(
      http.get('/api/admin/users', ({ request }) => {
        const url = new URL(request.url);
        const page = Number(url.searchParams.get('page') ?? '1');
        const perPage = 1;
        const offset = (page - 1) * perPage;

        return HttpResponse.json({
          data: {
            data: users.slice(offset, offset + perPage),
            total: users.length,
            page,
            per_page: perPage,
            total_pages: Math.ceil(users.length / perPage),
          },
        });
      }),
    );

    renderWithProviders(<Users />);

    await waitFor(() =>
      expect(screen.getByText('admin@example.com')).toBeInTheDocument(),
    );
    expect(screen.getByText('Page 1 of 2')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Next/i }));

    await waitFor(() =>
      expect(screen.getByText('Grace Hopper')).toBeInTheDocument(),
    );
    expect(screen.getByText('Page 2 of 2')).toBeInTheDocument();
    expect(screen.queryByText('admin@example.com')).not.toBeInTheDocument();
  });

  it('creates a user with a temporary password', async () => {
    const user = userEvent.setup();
    let users = [createUser()];
    let requestBody:
      | {
          name?: string;
          email?: string;
          role?: string;
          site_id?: string;
        }
      | undefined;

    server.use(
      http.get('/api/admin/users', ({ request }) => {
        const url = new URL(request.url);
        const page = Number(url.searchParams.get('page') ?? '1');

        return HttpResponse.json({
          data: {
            data: users,
            total: users.length,
            page,
            per_page: 20,
            total_pages: 1,
          },
        });
      }),
      http.post('/api/admin/users', async ({ request }) => {
        const body = (await request.json()) as {
          name?: string;
          email?: string;
          role?: string;
          site_id?: string;
        };
        requestBody = body;

        const createdUser = createUser({
          id: 'user-9',
          name: body.name ?? 'New user',
          email: body.email ?? 'new@example.com',
          role: body.role ?? 'author',
          must_change_password: true,
        });

        users = [createdUser, ...users];
        return HttpResponse.json(createdUser, { status: 201 });
      }),
    );

    renderWithProviders(<Users />);

    await waitFor(() =>
      expect(screen.getByText('Team Member')).toBeInTheDocument(),
    );

    await user.click(screen.getByRole('button', { name: /New user/i }));
    await user.type(screen.getByLabelText(/^Name$/i), 'New user');
    await user.type(screen.getByLabelText(/^Email$/i), 'new@example.com');
    await user.type(
      screen.getByLabelText(/Temporary password/i, { selector: 'input' }),
      'correct-horse-battery',
    );
    await user.click(
      screen.getByRole('button', { name: /Show temporary password/i }),
    );
    expect(
      screen.getByLabelText(/Temporary password/i, { selector: 'input' }),
    ).toHaveAttribute('type', 'text');
    await user.click(screen.getByRole('combobox', { name: /Role/i }));
    await user.click(screen.getByRole('option', { name: /Editor/i }));
    await user.click(screen.getByRole('combobox', { name: /Assigned site/i }));
    await user.click(screen.getByRole('option', { name: /Primary Site/i }));
    await user.click(screen.getByRole('button', { name: /^Create user$/i }));

    await waitFor(() =>
      expect(screen.getByText('new@example.com')).toBeInTheDocument(),
    );
    expect(requestBody).toMatchObject({
      name: 'New user',
      email: 'new@example.com',
      role: 'editor',
      site_id: 'site-1',
    });
    expect(screen.getByText('Password change required')).toBeInTheDocument();
    expect(toast.success).toHaveBeenCalledWith(
      'User created successfully. They must change their password on first sign in.',
    );
  }, 20000);

  it('invites a user without a password and sends the invitation again', async () => {
    const user = userEvent.setup();
    let users = [createUser()];
    let requestBody: Record<string, unknown> | undefined;
    const invited: string[] = [];

    server.use(
      http.get('/api/admin/users', () =>
        HttpResponse.json({
          data: {
            data: users,
            total: users.length,
            page: 1,
            per_page: 20,
            total_pages: 1,
            invitations_available: true,
          },
        }),
      ),
      http.post('/api/admin/users', async ({ request }) => {
        requestBody = (await request.json()) as Record<string, unknown>;
        const created = createUser({
          id: 'user-9',
          name: 'New user',
          email: 'new@example.com',
          must_change_password: true,
        });
        users = [created, ...users];
        return HttpResponse.json(
          { data: { ...created, invitation_sent: true } },
          { status: 201 },
        );
      }),
      http.post('/api/admin/users/:id/invitation', ({ params }) => {
        invited.push(String(params.id));
        return HttpResponse.json({ data: { message: 'Invitation sent' } });
      }),
    );

    renderWithProviders(<Users />);
    await screen.findByText('Team Member');

    await user.click(screen.getByRole('button', { name: /New user/i }));
    await user.type(screen.getByLabelText(/^Name$/i), 'New user');
    await user.type(screen.getByLabelText(/^Email$/i), 'new@example.com');
    expect(
      screen.getByLabelText('Temporary password (optional)'),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('combobox', { name: /Assigned site/i }));
    await user.click(screen.getByRole('option', { name: /Primary Site/i }));
    await user.click(screen.getByRole('button', { name: /^Create user$/i }));

    await screen.findByText('new@example.com');
    expect(requestBody).not.toHaveProperty('password');
    expect(toast.success).toHaveBeenCalledWith(
      'User created. They will get an email with a link to set their password.',
    );

    // Someone who already set their password has nothing to be invited to.
    await user.click(
      screen.getByRole('button', { name: 'Actions for Team Member' }),
    );
    expect(screen.queryByText('Send invitation')).not.toBeInTheDocument();
    await user.keyboard('{Escape}');

    await user.click(
      screen.getByRole('button', { name: 'Actions for New user' }),
    );
    await user.click(screen.getByText('Send invitation'));
    await waitFor(() => expect(invited).toEqual(['user-9']));
    expect(toast.success).toHaveBeenCalledWith(
      'Invitation sent to new@example.com',
    );
  }, 20000);
});
