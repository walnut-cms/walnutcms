import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, useLocation } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { server } from '@/test/server';
import { ResetPassword } from './ResetPassword';

function LocationSearch() {
  const location = useLocation();
  return <div data-testid="location-search">{location.search}</div>;
}

function renderReset(entry = '/reset-password?token=reset-link') {
  render(
    <MemoryRouter initialEntries={[entry]}>
      <ResetPassword />
      <LocationSearch />
    </MemoryRouter>,
  );
}

const NEW_PASSWORD = 'correct-horse-battery-staple';

describe('password reset', () => {
  it('resets the password and removes the consumed token from the URL', async () => {
    const received = vi.fn();
    server.use(
      http.post('/api/auth/reset-password', async ({ request }) => {
        received(await request.json());
        return HttpResponse.json({
          data: { message: 'Password updated successfully' },
        });
      }),
    );
    const user = userEvent.setup();
    renderReset();

    await user.type(screen.getByLabelText('New password'), NEW_PASSWORD);
    await user.type(
      screen.getByLabelText('Confirm new password'),
      NEW_PASSWORD,
    );
    await user.click(screen.getByRole('button', { name: 'Update password' }));

    expect(
      await screen.findByRole('heading', { name: 'Password updated' }),
    ).toBeInTheDocument();
    expect(received).toHaveBeenCalledWith({
      token: 'reset-link',
      password: NEW_PASSWORD,
    });
    expect(screen.getByTestId('location-search')).toBeEmptyDOMElement();
    expect(
      screen.getByRole('link', { name: 'Continue to sign in' }),
    ).toHaveAttribute('href', '/login');
  });

  it('requires matching passwords before submitting', async () => {
    const received = vi.fn();
    server.use(
      http.post('/api/auth/reset-password', () => {
        received();
        return HttpResponse.json({ data: { message: 'ok' } });
      }),
    );
    const user = userEvent.setup();
    renderReset();

    await user.type(screen.getByLabelText('New password'), NEW_PASSWORD);
    await user.type(
      screen.getByLabelText('Confirm new password'),
      `${NEW_PASSWORD}-different`,
    );
    await user.click(screen.getByRole('button', { name: 'Update password' }));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'New password and confirmation must match.',
    );
    expect(received).not.toHaveBeenCalled();
  });

  it('explains an expired link', async () => {
    server.use(
      http.post('/api/auth/reset-password', () =>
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
    const user = userEvent.setup();
    renderReset();

    await user.type(screen.getByLabelText('New password'), NEW_PASSWORD);
    await user.type(
      screen.getByLabelText('Confirm new password'),
      NEW_PASSWORD,
    );
    await user.click(screen.getByRole('button', { name: 'Update password' }));

    // Known error codes show the dashboard's own wording, in its language.
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This link is invalid or has expired.',
    );
    expect(
      screen.getByRole('heading', { name: 'Reset your password' }),
    ).toBeInTheDocument();
  });

  it('lets an invited person set their first password', async () => {
    let attempts = 0;
    server.use(
      http.post('/api/auth/reset-password', () => {
        attempts += 1;
        return attempts === 1
          ? HttpResponse.json(
              { error: { code: 'invalid_token', message: 'Invalid token' } },
              { status: 400 },
            )
          : HttpResponse.json({ data: { message: 'Password updated' } });
      }),
    );
    const user = userEvent.setup();
    renderReset('/reset-password?token=invite-link&invite=1');

    expect(
      screen.getByRole('heading', { name: 'Set your password' }),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText('New password'), NEW_PASSWORD);
    await user.type(
      screen.getByLabelText('Confirm new password'),
      NEW_PASSWORD,
    );
    await user.click(screen.getByRole('button', { name: 'Set password' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Ask an administrator for a new one',
    );

    await user.click(screen.getByRole('button', { name: 'Set password' }));
    expect(
      await screen.findByRole('heading', { name: 'Your account is ready' }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('location-search')).toBeEmptyDOMElement();
  });

  it('explains a link without a token', () => {
    renderReset('/reset-password');

    expect(screen.getByRole('alert')).toHaveTextContent(
      'This link is missing its reset token.',
    );
    expect(
      screen.queryByRole('button', { name: 'Update password' }),
    ).not.toBeInTheDocument();
  });
});
