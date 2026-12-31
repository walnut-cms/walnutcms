import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { useLocation } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { COMPACT_LAYOUT_QUERY } from '@/hooks/useCompactLayout';
import { renderWithProviders, resetBrowserStorage } from '@/test/render';
import { server } from '@/test/server';
import { Layout } from './Layout';
import { Sidebar } from './Sidebar';

function renderSidebar(initialSiteId = '') {
  return renderWithProviders(
    <Sidebar
      collapsed={false}
      mobileOpen={false}
      onCollapsedChange={() => undefined}
      onMobileOpenChange={() => undefined}
    />,
    { initialSiteId },
  );
}

describe('Sidebar', () => {
  it('hides site-scoped navigation when there are no sites', async () => {
    resetBrowserStorage();
    server.use(http.get('/api/admin/sites', () => HttpResponse.json([])));

    renderSidebar('missing-site');

    await waitFor(() => expect(screen.getByText('Sites')).toBeInTheDocument());

    expect(screen.getByText('Dashboard')).toBeInTheDocument();
    expect(screen.queryByText('Content types')).not.toBeInTheDocument();
    expect(screen.queryByText('Taxonomies')).not.toBeInTheDocument();
    expect(screen.queryByText('Workflows')).not.toBeInTheDocument();
    expect(screen.queryByText('Webhooks')).not.toBeInTheDocument();
    expect(screen.queryByText('Assets')).not.toBeInTheDocument();
    expect(screen.queryByText('Forms')).not.toBeInTheDocument();
    expect(screen.queryByText('Archive')).not.toBeInTheDocument();
    expect(screen.queryByText('Select site')).not.toBeInTheDocument();
  });

  it('shows site-scoped navigation when a site is selected', async () => {
    resetBrowserStorage();

    renderSidebar();

    await waitFor(() =>
      expect(screen.getByText('Content types')).toBeInTheDocument(),
    );

    expect(screen.getByText('Analytics')).toBeInTheDocument();
    expect(screen.getByText('Taxonomies')).toBeInTheDocument();
    expect(screen.getByText('Workflows')).toBeInTheDocument();
    expect(screen.getByText('Webhooks')).toBeInTheDocument();
    expect(screen.getByText('Assets')).toBeInTheDocument();
    expect(screen.getByText('Forms')).toBeInTheDocument();
    expect(screen.getByText('Archive')).toBeInTheDocument();
  });

  it('holds back the links below the content types until those load', async () => {
    resetBrowserStorage();
    let answer = () => {};
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      http.get('/api/admin/site-1/content-types', async () => {
        await answered;
        return HttpResponse.json({ data: [] });
      }),
    );

    renderSidebar('site-1');

    expect(await screen.findByText('Analytics')).toBeInTheDocument();
    expect(screen.queryByText('Assets')).not.toBeInTheDocument();
    expect(screen.queryByText('Users')).not.toBeInTheDocument();

    answer();
    expect(await screen.findByText('Assets')).toBeInTheDocument();
    expect(screen.getByText('Users')).toBeInTheDocument();
  });

  it('filters site-scoped navigation with selected-site permissions', async () => {
    resetBrowserStorage();
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          {
            id: 'site-1',
            name: 'Restricted Site',
            domain: 'restricted.example.com',
            storage_provider: 'r2',
            is_active: true,
            ai_available: false,
            role: 'restricted',
            permissions: [],
            created_at: '2026-01-01T00:00:00Z',
          },
        ]),
      ),
    );

    renderSidebar('site-1');

    await waitFor(() =>
      expect(screen.getByText('Content types')).toBeInTheDocument(),
    );
    expect(screen.queryByText('Audit log')).not.toBeInTheDocument();
    expect(screen.queryByText('Webhooks')).not.toBeInTheDocument();
    expect(screen.queryByText('Analytics')).not.toBeInTheDocument();
  });

  it('keeps collapsed navigation links accessibly named', async () => {
    resetBrowserStorage();

    renderWithProviders(
      <Sidebar
        collapsed
        mobileOpen={false}
        onCollapsedChange={() => undefined}
        onMobileOpenChange={() => undefined}
      />,
    );

    await waitFor(() =>
      expect(
        screen.getByRole('link', { name: 'Dashboard' }),
      ).toBeInTheDocument(),
    );
    expect(
      screen.getByRole('button', { name: 'Expand navigation' }),
    ).toBeInTheDocument();
  });

  it('renders the mobile drawer as an accessible dialog', async () => {
    resetBrowserStorage();

    renderWithProviders(
      <Sidebar
        collapsed={false}
        mobileOpen
        onCollapsedChange={() => undefined}
        onMobileOpenChange={() => undefined}
      />,
    );

    expect(
      await screen.findByRole('dialog', { name: 'Navigation' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Close navigation' }),
    ).toBeInTheDocument();
  });

  it('closes the mobile drawer when the viewport enters desktop mode', async () => {
    resetBrowserStorage();
    const previousMatchMedia = window.matchMedia;
    const onMobileOpenChange = vi.fn();
    let desktop = false;
    let layoutListener: ((event: MediaQueryListEvent) => void) | undefined;

    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches:
        query === COMPACT_LAYOUT_QUERY ? !desktop : query.includes('dark'),
      media: query,
      onchange: null,
      addEventListener: vi.fn(
        (event: string, listener: (event: MediaQueryListEvent) => void) => {
          if (query === COMPACT_LAYOUT_QUERY && event === 'change') {
            layoutListener = listener;
          }
        },
      ),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }));

    renderWithProviders(
      <Sidebar
        collapsed={false}
        mobileOpen
        onCollapsedChange={() => undefined}
        onMobileOpenChange={onMobileOpenChange}
      />,
    );

    expect(
      await screen.findByRole('dialog', { name: 'Navigation' }),
    ).toBeInTheDocument();

    expect(onMobileOpenChange).not.toHaveBeenCalled();
    desktop = true;
    act(() => {
      layoutListener?.({ matches: false } as MediaQueryListEvent);
    });

    expect(onMobileOpenChange).toHaveBeenCalledWith(false);
    window.matchMedia = previousMatchMedia;
  });

  it('opens quick search with the keyboard and searches a collection', async () => {
    resetBrowserStorage();
    const user = userEvent.setup();
    function CurrentLocation() {
      const location = useLocation();
      return (
        <output aria-label="Location">
          {location.pathname + location.search}
        </output>
      );
    }
    renderWithProviders(
      <>
        <Sidebar
          collapsed={false}
          mobileOpen={false}
          onCollapsedChange={() => undefined}
          onMobileOpenChange={() => undefined}
        />
        <CurrentLocation />
      </>,
      { initialSiteId: 'site-1' },
    );
    await screen.findByRole('link', { name: 'Article' });
    await user.keyboard('{Control>}k{/Control}');
    const input = await screen.findByRole('combobox', { name: 'Quick search' });
    await user.type(input, 'release notes');
    const target = screen.getByRole('option', { name: /Search Article for/ });
    await user.keyboard('{ArrowDown}');
    expect(target).toHaveAttribute('aria-selected', 'true');
    await user.keyboard('{Enter}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByRole('status', { name: 'Location' })).toHaveTextContent(
      '/content/article?q=release%20notes',
    );
  });

  it('closes quick search with Escape', async () => {
    resetBrowserStorage();
    const user = userEvent.setup();
    renderSidebar('site-1');
    await screen.findByRole('link', { name: 'Article' });
    await user.keyboard('{Control>}k{/Control}');
    await screen.findByRole('combobox', { name: 'Quick search' });
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('shows the configured instance name in the brand link', async () => {
    resetBrowserStorage();
    server.use(
      http.get('/api/settings/public', () =>
        HttpResponse.json({ site_name: 'Studio Atlas' }),
      ),
    );

    renderWithProviders(<Layout />);

    await waitFor(() =>
      expect(screen.getAllByText('Studio Atlas')).toHaveLength(2),
    );
  });

  it('marks Settings when an update is available', async () => {
    resetBrowserStorage();
    server.use(
      http.get('/api/admin/system/update', () =>
        HttpResponse.json({
          data: {
            supported: true,
            current_version: 'v1.2.0',
            latest_version: 'v1.3.0',
            update_available: true,
            phase: 'available',
            checked_at: '2026-01-01T00:00:00Z',
          },
        }),
      ),
    );
    renderSidebar();
    expect(
      await screen.findByRole('link', { name: /Settings.*update available/ }),
    ).toHaveAttribute('href', '/settings');
  });
});
