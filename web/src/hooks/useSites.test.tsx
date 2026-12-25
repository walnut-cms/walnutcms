import { QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { AuthProvider } from '@/contexts/AuthContext';
import { createTestQueryClient } from '@/test/render';
import { server } from '@/test/server';
import { useSetSiteStore, useSiteStore, useSites } from './useSites';

function createWrapper() {
  const queryClient = createTestQueryClient();

  return function Wrapper({ children }: { children: React.ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <AuthProvider>{children}</AuthProvider>
      </QueryClientProvider>
    );
  };
}

function setSelectedSite(siteId: string) {
  const { result, unmount } = renderHook(() => useSetSiteStore());
  act(() => result.current(siteId));
  unmount();
}

describe('useSites', () => {
  beforeEach(() => setSelectedSite(''));
  it('auto-selects the first site when there is no stored site', async () => {
    const wrapper = createWrapper();

    const { result } = renderHook(
      () => ({
        query: useSites(),
        currentSiteId: useSiteStore(),
      }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.query.isSuccess).toBe(true));
    expect(result.current.currentSiteId).toBe('site-1');
  });

  it('keeps a stored site when it still exists', async () => {
    const wrapper = createWrapper();

    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          { id: 'site-1', name: 'Primary' },
          { id: 'site-2', name: 'Secondary' },
        ]),
      ),
    );
    setSelectedSite('site-2');

    const { result } = renderHook(
      () => ({
        query: useSites(),
        currentSiteId: useSiteStore(),
      }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.query.isSuccess).toBe(true));
    expect(result.current.currentSiteId).toBe('site-2');
  });

  it('falls back when the stored site no longer exists', async () => {
    setSelectedSite('missing');

    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          {
            id: 'site-2',
            name: 'Secondary',
            domain: 'secondary.example.com',
            description: '',
            logo_url: '',
            storage_provider: 'r2',
            is_active: true,
            created_at: '2026-01-01T00:00:00Z',
          },
        ]),
      ),
    );

    const wrapper = createWrapper();
    const { result } = renderHook(
      () => ({
        query: useSites(),
        currentSiteId: useSiteStore(),
      }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.query.isSuccess).toBe(true));
    expect(result.current.currentSiteId).toBe('site-2');
  });

  it('clears a stored site when there are no sites', async () => {
    setSelectedSite('missing');
    server.use(http.get('/api/admin/sites', () => HttpResponse.json([])));

    const wrapper = createWrapper();
    const { result } = renderHook(
      () => ({
        query: useSites(),
        currentSiteId: useSiteStore(),
      }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.query.isSuccess).toBe(true));
    expect(result.current.currentSiteId).toBe('');
  });
});
