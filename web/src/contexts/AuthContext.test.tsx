import {
  type QueryClient,
  QueryClientProvider,
  useQuery,
} from '@tanstack/react-query';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { api } from '@/lib/api';
import { createDeviceProof } from '@/lib/deviceProof';
import {
  changeSessionInAnotherTab,
  createTestQueryClient,
} from '@/test/render';
import { server } from '@/test/server';
import { AuthProvider, useAuth } from './AuthContext';

function AuthProbe() {
  const auth = useAuth();

  return (
    <div>
      <span data-testid="loading">{String(auth.isLoading)}</span>
      <span data-testid="authenticated">{String(auth.isAuthenticated)}</span>
      <span data-testid="email">{auth.user?.email ?? ''}</span>
      <span data-testid="role">{auth.user?.role ?? ''}</span>
      <button
        type="button"
        onClick={() => auth.login('admin@example.com', 'correct-horse-battery')}
      >
        login
      </button>
      <button type="button" onClick={() => auth.logout()}>
        logout
      </button>
      <button
        type="button"
        onClick={() => void api.get('/admin/sites').catch(() => undefined)}
      >
        load sites
      </button>
    </div>
  );
}

function renderAuthProbe(queryClient = createTestQueryClient()) {
  return render(
    <QueryClientProvider client={queryClient}>
      <AuthProvider>
        <AuthProbe />
      </AuthProvider>
    </QueryClientProvider>,
  );
}

function rejectRequests(path: string, status: number, code: string) {
  server.use(
    http.get(path, () =>
      HttpResponse.json({ error: { code, message: code } }, { status }),
    ),
  );
}

const editorAccount = {
  id: 'user-2',
  email: 'editor@example.com',
  name: 'Editor',
  role: 'editor',
  is_verified: true,
  is_approved: true,
  is_active: true,
  must_change_password: false,
};

// The shared test client collects unobserved queries immediately; keep the
// seeded entry alive so only the auth flow can remove it.
function seedCachedSites(queryClient: QueryClient) {
  queryClient.setQueryDefaults(['sites'], { gcTime: Infinity });
  queryClient.setQueryData(['sites'], [{ id: 'site-of-user-1' }]);
}

describe('AuthContext', () => {
  it('validates the session on mount', async () => {
    renderAuthProbe();

    await waitFor(() =>
      expect(screen.getByTestId('loading')).toHaveTextContent('false'),
    );
    expect(screen.getByTestId('authenticated')).toHaveTextContent('true');
    expect(screen.getByTestId('email')).toHaveTextContent('admin@example.com');
  });

  it('clears auth state when bootstrap fails', async () => {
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

    renderAuthProbe();

    await waitFor(() =>
      expect(screen.getByTestId('loading')).toHaveTextContent('false'),
    );
    expect(screen.getByTestId('authenticated')).toHaveTextContent('false');
  });

  it('clears a revoked session when a request is rejected', async () => {
    const user = userEvent.setup();
    renderAuthProbe();

    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('true'),
    );
    await user.click(screen.getByRole('button', { name: 'login' }));
    await waitFor(async () =>
      expect(await createDeviceProof('GET', '/api/auth/me')).not.toBeNull(),
    );

    rejectRequests('/api/auth/me', 401, 'unauthorized');
    rejectRequests('/api/admin/sites', 401, 'unauthorized');
    await user.click(screen.getByRole('button', { name: 'load sites' }));

    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('false'),
    );
    await waitFor(async () =>
      expect(await createDeviceProof('GET', '/api/auth/me')).toBeNull(),
    );
  });

  it('drops cached server data when the session ends', async () => {
    const user = userEvent.setup();
    const queryClient = createTestQueryClient();
    renderAuthProbe(queryClient);

    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('true'),
    );
    seedCachedSites(queryClient);
    expect(queryClient.getQueryData(['sites'])).toBeDefined();

    await user.click(screen.getByRole('button', { name: 'logout' }));
    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('false'),
    );
    expect(queryClient.getQueryData(['sites'])).toBeUndefined();
  });

  it('drops cached server data only when the signed-in account changes', async () => {
    const queryClient = createTestQueryClient();
    renderAuthProbe(queryClient);

    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('true'),
    );
    seedCachedSites(queryClient);

    // Refreshing the same account keeps its cache.
    changeSessionInAnotherTab();
    await waitFor(() =>
      expect(screen.getByTestId('email')).toHaveTextContent(
        'admin@example.com',
      ),
    );
    expect(queryClient.getQueryData(['sites'])).toEqual([
      { id: 'site-of-user-1' },
    ]);

    // Another tab signed in as a different account.
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(editorAccount)),
    );
    changeSessionInAnotherTab();

    await waitFor(() =>
      expect(screen.getByTestId('email')).toHaveTextContent(
        'editor@example.com',
      ),
    );
    expect(queryClient.getQueryData(['sites'])).toBeUndefined();
  });

  it('re-reads the session again for a change that arrives during a read', async () => {
    const queryClient = createTestQueryClient();
    renderAuthProbe(queryClient);
    await waitFor(() =>
      expect(screen.getByTestId('email')).toHaveTextContent(
        'admin@example.com',
      ),
    );

    // The first re-read is answered with the account from before the switch
    // only after the other tab has switched accounts.
    let releaseStaleRead!: () => void;
    const staleReadReleased = new Promise<void>((resolve) => {
      releaseStaleRead = resolve;
    });
    let sessionReads = 0;
    let staleReadStarted!: () => void;
    const staleReadInFlight = new Promise<void>((resolve) => {
      staleReadStarted = resolve;
    });
    server.use(
      http.get('/api/auth/me', async () => {
        sessionReads++;
        if (sessionReads === 1) {
          staleReadStarted();
          await staleReadReleased;
          return HttpResponse.json({
            id: 'user-1',
            email: 'admin@example.com',
            name: 'Admin',
            role: 'super_admin',
            is_verified: true,
            is_approved: true,
            is_active: true,
            must_change_password: false,
          });
        }
        return HttpResponse.json(editorAccount);
      }),
    );

    changeSessionInAnotherTab();
    await staleReadInFlight;
    changeSessionInAnotherTab();
    // Channel messages arrive as tasks; let this one land before the stale
    // read is answered.
    await new Promise((resolve) => setTimeout(resolve, 50));
    releaseStaleRead();

    await waitFor(() =>
      expect(screen.getByTestId('email')).toHaveTextContent(
        'editor@example.com',
      ),
    );
  });

  it('refetches mounted queries as the new account after an in-place switch', async () => {
    let owner = 'user-1';
    function OwnerProbe() {
      const { data } = useQuery({
        queryKey: ['owner'],
        queryFn: async () => owner,
        staleTime: Infinity,
      });
      return <span data-testid="owner">{data ?? ''}</span>;
    }

    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <AuthProvider>
          <AuthProbe />
          <OwnerProbe />
        </AuthProvider>
      </QueryClientProvider>,
    );
    await waitFor(() =>
      expect(screen.getByTestId('owner')).toHaveTextContent('user-1'),
    );

    owner = 'user-2';
    server.use(
      http.get('/api/auth/me', () => HttpResponse.json(editorAccount)),
    );
    changeSessionInAnotherTab();

    await waitFor(() =>
      expect(screen.getByTestId('owner')).toHaveTextContent('user-2'),
    );
  });

  it('re-reads the session when a request is forbidden', async () => {
    const user = userEvent.setup();
    let sessionReads = 0;
    server.use(
      http.get('/api/auth/me', () => {
        sessionReads++;
        return HttpResponse.json(
          sessionReads === 1
            ? { ...editorAccount, role: 'admin' }
            : editorAccount,
        );
      }),
    );
    renderAuthProbe();
    await waitFor(() =>
      expect(screen.getByTestId('role')).toHaveTextContent('admin'),
    );

    // Another administrator demoted this account.
    rejectRequests('/api/admin/sites', 403, 'forbidden');
    await user.click(screen.getByRole('button', { name: 'load sites' }));

    await waitFor(() =>
      expect(screen.getByTestId('role')).toHaveTextContent('editor'),
    );
    expect(screen.getByTestId('authenticated')).toHaveTextContent('true');
  });

  it('does not re-read the session for a rejected credential', async () => {
    const user = userEvent.setup();
    let sessionReads = 0;
    server.use(
      http.get('/api/auth/me', () => {
        sessionReads++;
        return HttpResponse.json(editorAccount);
      }),
    );
    renderAuthProbe();
    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('true'),
    );
    const readsAfterBootstrap = sessionReads;

    rejectRequests('/api/admin/sites', 401, 'invalid_password');
    await user.click(screen.getByRole('button', { name: 'load sites' }));
    await new Promise((resolve) => setTimeout(resolve, 50));

    expect(sessionReads).toBe(readsAfterBootstrap);
    expect(screen.getByTestId('authenticated')).toHaveTextContent('true');
  });

  it('supports login and logout', async () => {
    const user = userEvent.setup();
    renderAuthProbe();

    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('true'),
    );

    await user.click(screen.getByRole('button', { name: 'logout' }));
    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('false'),
    );

    await user.click(screen.getByRole('button', { name: 'login' }));
    await waitFor(() =>
      expect(screen.getByTestId('authenticated')).toHaveTextContent('true'),
    );
  });
});
