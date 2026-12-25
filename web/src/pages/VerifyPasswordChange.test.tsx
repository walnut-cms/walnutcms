import { QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { PasswordChangeForm } from '@/components/account/PasswordChangeForm';
import { PasswordChangeGate } from '@/components/account/PasswordChangeGate';
import { AuthProvider, type AuthUser } from '@/contexts/AuthContext';
import { api } from '@/lib/api';
import {
  changeSessionInAnotherTab,
  createTestQueryClient,
} from '@/test/render';
import { server } from '@/test/server';
import { VerifyPasswordChange } from './VerifyPasswordChange';

function pendingUser(forced = false): AuthUser {
  return {
    id: 'user-1',
    email: 'test@example.com',
    name: 'Test',
    role: 'admin',
    is_verified: true,
    is_approved: true,
    is_active: true,
    two_factor_enabled: true,
    must_change_password: forced,
    password_change: {
      pending: true,
      expires_at: new Date(Date.now() + 1800000).toISOString(),
    },
  };
}

function renderVerification(path = '/verify-password-change') {
  return render(
    <QueryClientProvider client={createTestQueryClient()}>
      <AuthProvider>
        <MemoryRouter initialEntries={[path]}>
          <PasswordChangeGate>
            <Routes>
              <Route
                path="/verify-password-change"
                element={<VerifyPasswordChange />}
              />
              <Route
                path="/account/security"
                element={<div>Account security</div>}
              />
              <Route
                path="/change-password"
                element={<div>Required password change</div>}
              />
              <Route path="/login" element={<div>Sign in</div>} />
              <Route path="/" element={<div>Private dashboard</div>} />
            </Routes>
          </PasswordChangeGate>
        </MemoryRouter>
      </AuthProvider>
    </QueryClientProvider>,
  );
}

describe('mandatory password verification', () => {
  it('restores the gate on reload and direct navigation, then applies a verified change', async () => {
    const user = userEvent.setup();
    const account = pendingUser(true);
    const confirm = vi.fn();
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(account)),
      http.post('/api/auth/change-password/confirm', async ({ request }) => {
        confirm(await request.json());
        return HttpResponse.json({
          data: { message: 'Password changed successfully' },
        });
      }),
    );
    const first = renderVerification('/');
    expect(screen.queryByText('Private dashboard')).not.toBeInTheDocument();
    await screen.findByText('Verify your password change');
    expect(
      screen.queryByRole('button', { name: /cancel|skip|close/i }),
    ).not.toBeInTheDocument();
    first.unmount();
    renderVerification('/');
    await screen.findByText('Verify your password change');
    await user.type(screen.getByLabelText('Authenticator code'), '123456');
    await user.click(
      screen.getByRole('button', { name: 'Verify and change password' }),
    );
    await screen.findByText('Account security');
    expect(confirm).toHaveBeenCalledWith({ code: '123456' });
    expect(
      screen.queryByText('Required password change'),
    ).not.toBeInTheDocument();
  });

  it('keeps failed codes on the mandatory screen and allows logout', async () => {
    const user = userEvent.setup();
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(pendingUser())),
      http.post('/api/auth/change-password/confirm', () =>
        HttpResponse.json(
          {
            error: {
              code: 'invalid_two_factor_code',
              message: 'Invalid authenticator code',
            },
          },
          { status: 401 },
        ),
      ),
    );
    renderVerification();
    await screen.findByText('Verify your password change');
    await user.type(screen.getByLabelText('Authenticator code'), '123456');
    await user.click(
      screen.getByRole('button', { name: 'Verify and change password' }),
    );
    // Known error codes show the dashboard's own wording, in its language.
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The authentication code is invalid.',
    );
    expect(screen.getByLabelText('Authenticator code')).toHaveValue('');
    await user.click(screen.getByRole('button', { name: 'Sign out' }));
    await screen.findByText('Sign in');
  });

  it.each([false, true])(
    'requires a server expiry response and preserves forced change=%s',
    async (forced) => {
      const user = userEvent.setup();
      const account = pendingUser(forced);
      account.password_change = {
        pending: true,
        expires_at: new Date(Date.now() - 1000).toISOString(),
      };
      server.use(
        http.get('/api/auth/me', () => HttpResponse.json(account)),
        http.get('/api/auth/change-password', () => HttpResponse.error()),
      );
      renderVerification();
      expect(await screen.findByRole('alert')).toHaveTextContent(
        'Retry or sign out',
      );
      expect(screen.queryByText('Account security')).not.toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: 'Verify and change password' }),
      ).toBeDisabled();
      server.use(
        http.get('/api/auth/change-password', () =>
          HttpResponse.json({ data: { pending: false } }),
        ),
      );
      await user.click(
        screen.getByRole('button', { name: 'Retry status check' }),
      );
      await screen.findByText(
        forced ? 'Required password change' : 'Account security',
      );
    },
  );

  it('checks authoritative session state after another tab stages a change', async () => {
    const account = pendingUser();
    account.password_change = { pending: false };
    server.use(http.get('/api/auth/me', () => HttpResponse.json(account)));
    renderVerification('/');
    await screen.findByText('Private dashboard');
    account.password_change = pendingUser().password_change;
    changeSessionInAnotherTab();
    await screen.findByText('Verify your password change');
  });

  it('offers retry on bootstrap failure without showing protected content', async () => {
    const user = userEvent.setup();
    server.use(http.get('/api/auth/me', () => HttpResponse.error()));
    renderVerification('/');
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Unable to check your session',
    );
    expect(screen.queryByText('Private dashboard')).not.toBeInTheDocument();
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(pendingUser())),
    );
    await user.click(
      screen.getByRole('button', { name: 'Retry session check' }),
    );
    await screen.findByText('Verify your password change');
  });

  it('clears staged password fields without reporting success', async () => {
    const user = userEvent.setup();
    const success = vi.fn();
    const account = pendingUser(true);
    account.password_change = { pending: false };
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(account)),
      http.post('/api/auth/change-password', () =>
        HttpResponse.json(
          {
            data: {
              requires_two_factor: true,
              expires_at: new Date(Date.now() + 1800000).toISOString(),
            },
          },
          { status: 202 },
        ),
      ),
    );
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <AuthProvider>
          <PasswordChangeForm onSuccess={success} />
        </AuthProvider>
      </QueryClientProvider>,
    );
    await user.type(
      screen.getByLabelText('Current password'),
      'current-long-password',
    );
    await user.type(screen.getByLabelText('New password'), 'new-long-password');
    await user.type(
      screen.getByLabelText('Confirm new password'),
      'new-long-password',
    );
    await user.click(screen.getByRole('button', { name: 'Update password' }));
    await waitFor(() =>
      expect(screen.getByLabelText('New password')).toHaveValue(''),
    );
    expect(screen.getByLabelText('Current password')).toHaveValue('');
    expect(success).not.toHaveBeenCalled();
  });

  it('gates a server-blocked request without retrying the mutation', async () => {
    const account = pendingUser();
    account.password_change = { pending: false };
    const mutation = vi.fn();
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(account)),
      http.get('/api/auth/change-password', () =>
        HttpResponse.json(pendingUser().password_change),
      ),
      http.post('/api/admin/test-mutation', () => {
        mutation();
        return HttpResponse.json(
          {
            error: {
              code: 'password_change_pending',
              message: 'Verification required',
            },
          },
          { status: 403 },
        );
      }),
    );
    renderVerification('/');
    await screen.findByText('Private dashboard');
    await act(async () => {
      await expect(api.post('/admin/test-mutation', {})).rejects.toMatchObject({
        code: 'password_change_pending',
      });
    });
    await screen.findByText('Verify your password change');
    expect(mutation).toHaveBeenCalledTimes(1);
  });
});
