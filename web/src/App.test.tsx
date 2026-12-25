import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { server } from './test/server';

vi.mock('./components/layout/Layout', async () => {
  const reactRouterDom = await import('react-router');

  return {
    Layout() {
      return (
        <div>
          <span>Layout Shell</span>
          <reactRouterDom.Outlet />
        </div>
      );
    },
    PageContainer() {
      return <reactRouterDom.Outlet />;
    },
  };
});

vi.mock('./pages/Dashboard', () => ({
  Dashboard() {
    return <div>Dashboard Page</div>;
  },
}));

vi.mock('./pages/Sites', () => ({
  Sites() {
    return <div>Sites Page</div>;
  },
}));

vi.mock('./pages/ContentTypes', () => ({
  ContentTypes() {
    return <div>Content Types Page</div>;
  },
}));

import App from './App';

describe('App routes', () => {
  it('redirects unauthenticated users to login', async () => {
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json(
          {
            error: {
              code: 'unauthorized',
              message: 'Authentication required',
            },
          },
          { status: 401 },
        ),
      ),
    );

    window.history.pushState({}, 'Test', '/content-types');
    render(<App />);

    // The login route is lazy-loaded, so allow for a slow import under load.
    expect(
      await screen.findByText('Welcome', {}, { timeout: 10_000 }),
    ).toBeInTheDocument();
  });

  it('renders protected routes after auth bootstrap succeeds', async () => {
    window.history.pushState({}, 'Test', '/content-types');
    render(<App />);

    await waitFor(() =>
      expect(screen.getByText('Layout Shell')).toBeInTheDocument(),
    );
    expect(screen.getByText('Content Types Page')).toBeInTheDocument();
  });

  it('redirects authenticated users with a temporary password to the change-password route', async () => {
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-2',
          email: 'temp@example.com',
          name: 'Temp User',
          role: 'admin',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: true,
        }),
      ),
    );

    window.history.pushState({}, 'Test', '/content-types');
    render(<App />);

    await waitFor(() =>
      expect(screen.getByText('Change your password')).toBeInTheDocument(),
    );
  });

  it('sends accounts that must enroll two-factor to the setup screen', async () => {
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-3',
          email: 'admin2@example.com',
          name: 'Required Admin',
          role: 'admin',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: false,
          two_factor_enabled: false,
          two_factor_required: true,
        }),
      ),
    );

    window.history.pushState({}, 'Test', '/content-types');
    render(<App />);

    expect(
      await screen.findByRole(
        'heading',
        { name: 'Set up two-factor authentication' },
        { timeout: 10_000 },
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('Content Types Page')).not.toBeInTheDocument();
    expect(window.location.pathname).toBe('/two-factor-setup');
  });

  it('keeps enrolled accounts out of the two-factor setup screen', async () => {
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-4',
          email: 'enrolled@example.com',
          name: 'Enrolled Admin',
          role: 'admin',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: false,
          two_factor_enabled: true,
          two_factor_required: true,
        }),
      ),
    );

    window.history.pushState({}, 'Test', '/two-factor-setup');
    render(<App />);

    await waitFor(() =>
      expect(screen.getByText('Dashboard Page')).toBeInTheDocument(),
    );
  });

  it('keeps the recovery codes on screen when a refresh reports the account enrolled', async () => {
    let enrolled = false;
    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-5',
          email: 'enrolling@example.com',
          name: 'Enrolling Admin',
          role: 'admin',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: false,
          two_factor_enabled: enrolled,
          two_factor_required: true,
        }),
      ),
      http.post('/api/auth/two-factor/totp/setup', () =>
        HttpResponse.json({
          data: {
            enrollment_token: 'enrollment-token',
            otpauth_uri: 'otpauth://totp/WalnutCMS:enrolling@example.com',
            qr_code_data_url:
              'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB',
            manual_key: 'ABCDEFGHIJKLMNOP',
            expires_at: '2026-07-25T01:00:00Z',
          },
        }),
      ),
      http.post('/api/auth/two-factor/totp/confirm', () => {
        enrolled = true;
        return HttpResponse.json({
          data: {
            enabled: true,
            replaced: false,
            recovery_codes: ['AAAA-BBBB', 'CCCC-DDDD'],
          },
        });
      }),
    );
    const user = userEvent.setup();

    window.history.pushState({}, 'Test', '/two-factor-setup');
    render(<App />);

    await user.click(
      await screen.findByRole(
        'button',
        { name: 'Set up authenticator' },
        { timeout: 10_000 },
      ),
    );
    await user.type(
      await screen.findByLabelText('Authentication code'),
      '123456',
    );
    await user.click(screen.getByRole('button', { name: 'Verify and enable' }));
    expect(await screen.findByText('AAAA-BBBB')).toBeInTheDocument();

    // Switching to a password manager refreshes the account, which is now
    // enrolled. The codes must stay until they are dismissed.
    fireEvent.focus(window);
    await waitFor(() => expect(enrolled).toBe(true));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByText('AAAA-BBBB')).toBeInTheDocument();
    expect(window.location.pathname).toBe('/two-factor-setup');

    await user.click(
      screen.getByLabelText('I saved these recovery codes in a safe place.'),
    );
    await user.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() =>
      expect(screen.getByText('Dashboard Page')).toBeInTheDocument(),
    );
  });
});
