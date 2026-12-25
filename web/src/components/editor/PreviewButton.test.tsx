import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter } from 'react-router';
import { toast } from 'sonner';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { server } from '@/test/server';
import { PreviewButton } from './PreviewButton';

const PREVIEW_ENDPOINT = '/api/admin/site-1/content/article/entry-1/preview';
const MINTED_URL =
  'https://example.com/api/preview?token=preview-token&path=%2Fblog%2Fhello';

function renderButton(
  props: Partial<Parameters<typeof PreviewButton>[0]> = {},
) {
  return render(
    <MemoryRouter>
      <PreviewButton
        siteId="site-1"
        typeKey="article"
        entryId="entry-1"
        availability={{ available: true }}
        saveFirst={() => Promise.resolve(true)}
        {...props}
      />
    </MemoryRouter>,
  );
}

/** A stand-in for the blank tab the button opens before the link exists. */
function stubWindowOpen() {
  const tab = { opener: {} as unknown, location: { href: '' }, close: vi.fn() };
  const open = vi
    .spyOn(window, 'open')
    .mockReturnValue(tab as unknown as Window);
  return { open, tab };
}

describe('PreviewButton', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('saves first, then sends the opened tab to the minted preview URL', async () => {
    const user = userEvent.setup();
    const calls: string[] = [];
    server.use(
      http.post(PREVIEW_ENDPOINT, () => {
        calls.push('mint');
        return HttpResponse.json({
          url: MINTED_URL,
          expires_at: new Date(Date.now() + 600_000).toISOString(),
        });
      }),
    );
    const { open, tab } = stubWindowOpen();
    const saveFirst = vi.fn(async () => {
      calls.push('save');
      return true;
    });
    renderButton({ saveFirst });

    await user.click(screen.getByRole('button', { name: /Preview/ }));

    await waitFor(() => expect(tab.location.href).toBe(MINTED_URL));
    expect(open).toHaveBeenCalledWith('about:blank', '_blank');
    expect(tab.opener).toBeNull();
    expect(calls).toEqual(['save', 'mint']);
  });

  it('closes the tab without minting a link when saving fails', async () => {
    const user = userEvent.setup();
    const mint = vi.fn();
    server.use(
      http.post(PREVIEW_ENDPOINT, () => {
        mint();
        return HttpResponse.json({ url: MINTED_URL, expires_at: '' });
      }),
    );
    const { tab } = stubWindowOpen();
    renderButton({ saveFirst: () => Promise.resolve(false) });

    await user.click(screen.getByRole('button', { name: /Preview/ }));

    await waitFor(() => expect(tab.close).toHaveBeenCalled());
    expect(mint).not.toHaveBeenCalled();
    expect(tab.location.href).toBe('');
  });

  it('says so when the browser blocks the tab, without saving', async () => {
    const user = userEvent.setup();
    vi.spyOn(window, 'open').mockReturnValue(null);
    const saveFirst = vi.fn(() => Promise.resolve(true));
    renderButton({ saveFirst });

    await user.click(screen.getByRole('button', { name: /Preview/ }));

    expect(toast.error).toHaveBeenCalledWith(
      expect.stringContaining('blocked the preview tab'),
    );
    expect(saveFirst).not.toHaveBeenCalled();
  });

  it('reports a failed link and closes the tab', async () => {
    const user = userEvent.setup();
    server.use(
      http.post(PREVIEW_ENDPOINT, () =>
        HttpResponse.json(
          { error: { code: 'internal_error', message: 'boom' } },
          { status: 500 },
        ),
      ),
    );
    const { tab } = stubWindowOpen();
    renderButton();

    await user.click(screen.getByRole('button', { name: /Preview/ }));

    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    expect(tab.close).toHaveBeenCalled();
  });

  it('explains what is missing and links to where it is fixed', async () => {
    const user = userEvent.setup();
    renderButton({ availability: { available: false, reason: 'no_api_key' } });

    await user.click(screen.getByRole('button', { name: 'Preview' }));

    expect(
      await screen.findByText(/This site has no active API key/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Create an API key' }),
    ).toHaveAttribute('href', '/sites/site-1/api-keys');
  });

  it('renders nothing until availability is known', () => {
    renderButton({ availability: undefined });
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});
