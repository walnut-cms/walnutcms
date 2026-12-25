import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { AccountSecurity } from './AccountSecurity';

describe('Account Security page', () => {
  it('saves the profile that bylines show', async () => {
    let sent: unknown;
    server.use(
      http.get('/api/auth/two-factor', () =>
        HttpResponse.json({ data: { enabled: false } }),
      ),
      http.patch('/api/auth/me/profile', async ({ request }) => {
        sent = await request.json();
        return HttpResponse.json({ data: {} });
      }),
    );
    const user = userEvent.setup();
    renderWithProviders(<AccountSecurity />);

    const save = await screen.findByRole('button', { name: 'Save profile' });
    expect(save).toBeDisabled();
    expect(await screen.findByDisplayValue('Admin')).toBe(
      screen.getByLabelText('Name'),
    );
    await user.type(screen.getByLabelText('Bio'), 'Writes about trees.');
    await user.click(save);

    await waitFor(() =>
      expect(sent).toEqual({
        name: 'Admin',
        avatar_url: '',
        bio: 'Writes about trees.',
      }),
    );
  });

  it('shows two-factor status and starts authenticator replacement', async () => {
    server.use(
      http.get('/api/auth/two-factor', () =>
        HttpResponse.json({
          data: {
            enabled: true,
            enabled_at: '2026-07-24T00:00:00Z',
            recovery_codes_remaining: 8,
          },
        }),
      ),
      http.post('/api/auth/two-factor/totp/setup', () =>
        HttpResponse.json({
          data: {
            enrollment_token: 'enrollment-token',
            otpauth_uri: 'otpauth://totp/WalnutCMS:admin@example.com',
            qr_code_data_url:
              'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB',
            manual_key: 'ABCDEFGHIJKLMNOP',
            expires_at: '2026-07-25T01:00:00Z',
          },
        }),
      ),
    );
    const user = userEvent.setup();
    renderWithProviders(<AccountSecurity />);

    expect(
      await screen.findByText(/You have 8 unused recovery codes/i),
    ).toBeInTheDocument();
    expect(screen.getByText('Test browser')).toBeInTheDocument();

    await user.click(
      screen.getByRole('button', { name: 'Replace authenticator' }),
    );
    expect(
      await screen.findByRole('dialog', {
        name: 'Set up your authenticator',
      }),
    ).toBeInTheDocument();
    expect(screen.getByText('ABCDEFGHIJKLMNOP')).toBeInTheDocument();
  });
});
