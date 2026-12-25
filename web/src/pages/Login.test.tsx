import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '@/contexts/AuthContext';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { createTestQueryClient } from '@/test/render';
import { server } from '@/test/server';
import { Login } from './Login';

function renderLogin() {
  const queryClient = createTestQueryClient();

  return render(
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <AuthProvider>
          <MemoryRouter initialEntries={['/login']}>
            <Routes>
              <Route path="/login" element={<Login />} />
              <Route path="/" element={<div>Home Page</div>} />
            </Routes>
          </MemoryRouter>
        </AuthProvider>
      </QueryClientProvider>
    </ThemeProvider>,
  );
}

describe('Login page', () => {
  it('logs in and navigates to the app', async () => {
    const user = userEvent.setup();
    renderLogin();

    await user.type(screen.getByLabelText('Email'), 'admin@example.com');
    await user.type(screen.getByLabelText('Password'), 'correct-horse-battery');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));

    await waitFor(() =>
      expect(screen.getByText('Home Page')).toBeInTheDocument(),
    );
  });

  it('shows registration success messaging', async () => {
    const user = userEvent.setup();
    renderLogin();

    const registerTab = screen.getByRole('tab', { name: 'Register' });

    await user.click(registerTab);
    await user.type(screen.getByLabelText('Name'), 'New user');
    await user.type(screen.getByLabelText('Email'), 'verify@example.com');
    await user.type(screen.getByLabelText('Password'), 'correct-horse-battery');
    await user.click(screen.getByRole('button', { name: 'Create account' }));

    await waitFor(() =>
      expect(
        screen.getByText(
          /If registration can be completed for this address, further instructions will be sent/i,
        ),
      ).toBeInTheDocument(),
    );
  });

  it('completes a two-factor challenge before navigating', async () => {
    server.use(
      http.post('/api/auth/login', () =>
        HttpResponse.json(
          {
            data: {
              requires_two_factor: true,
              challenge_token: 'challenge-token',
              expires_at: '2026-07-25T01:00:00Z',
            },
          },
          { status: 202 },
        ),
      ),
      http.post('/api/auth/two-factor/verify', async ({ request }) => {
        const body = (await request.json()) as {
          challenge_token?: string;
          code?: string;
        };
        if (
          body.challenge_token !== 'challenge-token' ||
          body.code !== '123456'
        ) {
          return HttpResponse.json(
            {
              error: {
                code: 'invalid_two_factor_code',
                message: 'The authentication code is invalid',
              },
            },
            { status: 401 },
          );
        }
        return HttpResponse.json({
          data: {
            user: {
              id: 'user-1',
              email: 'admin@example.com',
              name: 'Admin',
              role: 'super_admin',
              is_verified: true,
              is_approved: true,
              is_active: true,
              two_factor_enabled: true,
            },
            session: {
              id: 'session-2fa',
              key_thumbprint: 'test-device-key-thumbprint',
              expires_at: '2026-08-25T00:00:00Z',
            },
          },
        });
      }),
    );
    const user = userEvent.setup();
    renderLogin();

    await user.type(screen.getByLabelText('Email'), 'admin@example.com');
    await user.type(screen.getByLabelText('Password'), 'correct-horse-battery');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));

    expect(
      await screen.findByText('Two-step verification'),
    ).toBeInTheDocument();
    await user.type(
      screen.getByLabelText('Authentication or recovery code'),
      '123456',
    );
    await user.click(screen.getByRole('button', { name: 'Verify' }));

    await waitFor(() =>
      expect(screen.getByText('Home Page')).toBeInTheDocument(),
    );
  });
  it('offers to resend the verification email for an unverified account', async () => {
    const received = vi.fn();
    server.use(
      http.post('/api/auth/login', () =>
        HttpResponse.json(
          {
            error: {
              code: 'email_not_verified',
              message: 'Please verify your email address',
            },
          },
          { status: 401 },
        ),
      ),
      http.post('/api/auth/resend-verification', async ({ request }) => {
        received(await request.json());
        return HttpResponse.json({
          data: {
            message:
              'If this account still needs verification, a new link will be sent',
          },
        });
      }),
    );
    const user = userEvent.setup();
    renderLogin();

    expect(
      screen.queryByRole('button', { name: 'Resend verification email' }),
    ).not.toBeInTheDocument();
    await user.type(screen.getByLabelText('Email'), 'pending@example.com');
    await user.type(screen.getByLabelText('Password'), 'correct-horse-battery');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    await user.click(
      await screen.findByRole('button', { name: 'Resend verification email' }),
    );

    expect(
      await screen.findByText(
        'If this account still needs verification, a new link will be sent.',
      ),
    ).toBeInTheDocument();
    expect(received).toHaveBeenCalledWith({ email: 'pending@example.com' });
    expect(
      screen.queryByRole('button', { name: 'Resend verification email' }),
    ).not.toBeInTheDocument();
  });
});
