import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import { type ReactElement, useEffect } from 'react';
import { MemoryRouter } from 'react-router';
import { AuthProvider } from '@/contexts/AuthContext';
import { ThemeProvider } from '@/contexts/ThemeContext';
import { useSetSiteStore } from '@/hooks/useSites';
import { SESSION_CHANNEL_NAME } from '@/lib/sessionBroadcast';

function SelectedSiteInitializer({ siteId }: { siteId: string }) {
  const setCurrentSiteId = useSetSiteStore();

  useEffect(() => {
    setCurrentSiteId(siteId);
  }, [setCurrentSiteId, siteId]);

  return null;
}

/** Simulates another tab announcing that it changed the shared session. */
export function changeSessionInAnotherTab() {
  const otherTab = new BroadcastChannel(SESSION_CHANNEL_NAME);
  otherTab.postMessage('session-changed');
  otherTab.close();
}

export function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: 0,
      },
      mutations: {
        retry: false,
        gcTime: 0,
      },
    },
  });
}

export function renderWithProviders(
  ui: ReactElement,
  options?: {
    route?: string;
    queryClient?: QueryClient;
    withRouter?: boolean;
    initialSiteId?: string;
  },
) {
  const queryClient = options?.queryClient ?? createTestQueryClient();
  const withRouter = options?.withRouter ?? true;

  if (options?.route) {
    window.history.pushState({}, 'Test', options.route);
  }

  const content = (
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <AuthProvider>
          <SelectedSiteInitializer siteId={options?.initialSiteId ?? ''} />
          {withRouter ? (
            <MemoryRouter initialEntries={[options?.route ?? '/']}>
              {ui}
            </MemoryRouter>
          ) : (
            ui
          )}
        </AuthProvider>
      </QueryClientProvider>
    </ThemeProvider>
  );

  return {
    queryClient,
    ...render(content),
  };
}

export function resetBrowserStorage() {
  window.localStorage.clear();
  window.sessionStorage.clear();
}
