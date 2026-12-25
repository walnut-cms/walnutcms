import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, useLocation } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { AuthProvider, useAuth } from '@/contexts/AuthContext';
import { createTestQueryClient } from '@/test/render';
import { server } from '@/test/server';
import { VerifyEmail } from './VerifyEmail';

function SessionState() {
  const { isAuthenticated } = useAuth();
  const location = useLocation();
  return (
    <div data-testid="session-state">
      {isAuthenticated ? 'authenticated' : 'anonymous'}
      {location.search}
    </div>
  );
}

function renderVerification() {
  server.use(
    http.get('/api/auth/me', () => new HttpResponse(null, { status: 401 })),
  );
  render(
    <QueryClientProvider client={createTestQueryClient()}>
      <AuthProvider>
        <MemoryRouter
          initialEntries={['/verify-email?token=verification-link']}
        >
          <VerifyEmail />
          <SessionState />
        </MemoryRouter>
      </AuthProvider>
    </QueryClientProvider>,
  );
}

describe('email verification', () => {
  it('verifies without authenticating and removes the consumed token from the URL', async () => {
    const received = vi.fn();
    server.use(
      http.post('/api/auth/verify-email', async ({ request }) => {
        received(await request.json());
        return HttpResponse.json({
          data: {
            message: 'Email verified successfully. Sign in to continue.',
          },
        });
      }),
    );
    renderVerification();
    await userEvent.click(screen.getByRole('button', { name: 'Verify email' }));
    expect(
      await screen.findByRole('heading', { name: 'Email verified' }),
    ).toBeInTheDocument();
    expect(received).toHaveBeenCalledWith({ token: 'verification-link' });
    expect(screen.getByTestId('session-state')).toHaveTextContent(
      /^anonymous$/,
    );
    expect(
      screen.getByRole('link', { name: 'Continue to sign in' }),
    ).toHaveAttribute('href', '/login');
  });

  it('keeps an invalid link unauthenticated and explains the error code', async () => {
    server.use(
      http.post('/api/auth/verify-email', () =>
        HttpResponse.json(
          {
            error: {
              code: 'invalid_token',
              message: 'Invalid or expired token',
            },
          },
          { status: 400 },
        ),
      ),
    );
    renderVerification();
    await userEvent.click(screen.getByRole('button', { name: 'Verify email' }));
    // Known error codes show the dashboard's own wording, in its language.
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This link is invalid or has expired.',
    );
    expect(screen.getByTestId('session-state')).toHaveTextContent(/^anonymous/);
    expect(
      screen.queryByRole('heading', { name: 'Email verified' }),
    ).not.toBeInTheDocument();
  });
});
