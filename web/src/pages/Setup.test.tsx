import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { AuthProvider } from '@/contexts/AuthContext';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { createTestQueryClient } from '@/test/render';
import { server } from '@/test/server';
import { Setup } from './Setup';

function renderSetup() {
  return render(
    <ThemeProvider>
      <QueryClientProvider client={createTestQueryClient()}>
        <AuthProvider>
          <MemoryRouter initialEntries={['/setup']}>
            <Routes>
              <Route path="/setup" element={<Setup />} />
              <Route path="/login" element={<div>Login Page</div>} />
              <Route path="/" element={<div>Home Page</div>} />
            </Routes>
          </MemoryRouter>
        </AuthProvider>
      </QueryClientProvider>
    </ThemeProvider>,
  );
}

describe('Setup page', () => {
  it('explains how to create a token when one is required', async () => {
    server.use(
      http.get('/api/setup/status', () =>
        HttpResponse.json({ data: { state: 'token_required' } }),
      ),
    );
    renderSetup();

    expect(
      await screen.findByText('walnutcms setup token create'),
    ).toBeInTheDocument();
    expect(
      screen.queryByLabelText('One-time setup token'),
    ).not.toBeInTheDocument();
  });

  it('redirects initialized instances into the normal auth flow', async () => {
    server.use(
      http.get('/api/setup/status', () =>
        HttpResponse.json({ data: { state: 'initialized' } }),
      ),
    );
    renderSetup();

    expect(await screen.findByText('Home Page')).toBeInTheDocument();
  });

  it('moves on by itself once a token is created on the server', async () => {
    let state = 'token_required';
    server.use(
      http.get('/api/setup/status', () =>
        HttpResponse.json({
          data: { state, token_expires_at: '2099-08-01T22:00:00Z' },
        }),
      ),
    );
    const user = userEvent.setup();
    renderSetup();

    await screen.findByText('Waiting for a token');
    state = 'claim_ready';
    await user.click(screen.getByRole('button', { name: 'Check now' }));

    expect(await screen.findByLabelText('Setup token')).toBeInTheDocument();
  });

  it('rejects a wrong token before asking for account details', async () => {
    server.use(
      http.get('/api/setup/status', () =>
        HttpResponse.json({
          data: {
            state: 'claim_ready',
            token_expires_at: '2099-08-01T22:00:00Z',
          },
        }),
      ),
      http.post('/api/setup/token/verify', () =>
        HttpResponse.json(
          {
            error: {
              code: 'invalid_or_expired_setup_token',
              message: 'The setup token is invalid or expired',
            },
          },
          { status: 401 },
        ),
      ),
    );
    const user = userEvent.setup();
    renderSetup();

    await user.type(
      await screen.findByLabelText('Setup token'),
      'wlc_setup_wrong',
    );
    await user.click(screen.getByRole('button', { name: 'Continue' }));

    expect(
      await screen.findByText(/This token is invalid or has expired/),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText('Email')).not.toBeInTheDocument();
  });

  it('claims ownership step by step and offers the first site', async () => {
    let verifiedToken = '';
    let submittedToken = '';
    server.use(
      http.get('/api/setup/status', () =>
        HttpResponse.json({
          data: {
            state: 'claim_ready',
            token_expires_at: '2099-08-01T22:00:00Z',
          },
        }),
      ),
      http.post('/api/setup/token/verify', async ({ request }) => {
        const body = (await request.json()) as { token?: string };
        verifiedToken = body.token ?? '';
        return HttpResponse.json({ data: { valid: true } });
      }),
      http.post('/api/setup/claim', async ({ request }) => {
        const body = (await request.json()) as { token?: string };
        submittedToken = body.token ?? '';
        return HttpResponse.json(
          {
            data: {
              user: {
                id: 'owner-1',
                email: 'owner@example.com',
                name: 'Owner',
                role: 'super_admin',
                is_verified: true,
                is_approved: true,
                is_active: true,
              },
              session: {
                id: 'session-setup',
                key_thumbprint: 'setup-thumbprint',
                expires_at: '2099-09-01T00:00:00Z',
              },
            },
          },
          { status: 201 },
        );
      }),
    );
    const user = userEvent.setup();
    renderSetup();

    await user.type(
      await screen.findByLabelText('Setup token'),
      '  wlc_setup_secret ',
    );
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => expect(verifiedToken).toBe('wlc_setup_secret'));

    await user.type(await screen.findByLabelText(/Name/), 'Owner');
    await user.type(screen.getByLabelText('Email'), 'owner@example.com');
    await user.click(screen.getByRole('button', { name: /Continue/ }));

    const submit = await screen.findByRole('button', {
      name: 'Create owner account',
    });
    await user.type(screen.getByLabelText('Password'), 'correct-horse');
    expect(submit).toBeDisabled();
    await user.type(screen.getByLabelText('Password'), '-battery');
    await user.type(
      screen.getByLabelText('Confirm password'),
      'correct-horse-battery',
    );
    await user.click(submit);

    await waitFor(() => expect(submittedToken).toBe('wlc_setup_secret'));
    expect(
      await screen.findByRole('heading', { name: 'Protect your account' }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Skip for now' }));

    expect(
      await screen.findByRole('heading', { name: 'WalnutCMS is ready' }),
    ).toBeInTheDocument();
    await user.click(
      screen.getByRole('button', { name: 'Go to the dashboard' }),
    );
    expect(await screen.findByText('Home Page')).toBeInTheDocument();
  });
});
