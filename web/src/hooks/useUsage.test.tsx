import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { useState } from 'react';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import type { Usage } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { useConfirmDelete } from './useConfirmDelete';
import { useSelectedSite } from './useSites';
import { useUsageConfirm } from './useUsage';

const IN_USE: Usage = {
  used_ids: ['item-1'],
  total: 1,
  entries: [
    {
      id: 'entry-9',
      type_key: 'page',
      type_name: 'Page',
      title: 'About us',
      locale: 'en',
      stage_key: 'published',
      updated_at: '2026-01-01T00:00:00Z',
      is_live: true,
      is_archived: false,
    },
  ],
};

const serveUsage = (usage: Usage) =>
  http.get('/api/admin/site-1/content-usage', () =>
    HttpResponse.json({ data: usage }),
  );

function Probe({ ids = ['item-1'] }: { ids?: string[] }) {
  const { site } = useSelectedSite();
  const { confirmDelete, dialog } = useConfirmDelete();
  const { confirmDeletion, confirmArchive } = useUsageConfirm(
    'content',
    confirmDelete,
  );
  const [result, setResult] = useState('waiting');
  if (!site) return null;
  return (
    <>
      <button
        type="button"
        onClick={async () =>
          setResult(String(await confirmDeletion(ids, { title: 'Delete it?' })))
        }
      >
        Remove
      </button>
      <button
        type="button"
        onClick={async () =>
          setResult(String(await confirmArchive(ids, { title: 'Archive it?' })))
        }
      >
        Put away
      </button>
      <output>{result}</output>
      {dialog}
    </>
  );
}

const renderProbe = (ids?: string[]) =>
  renderWithProviders(<Probe ids={ids} />, { initialSiteId: 'site-1' });

describe('useUsageConfirm', () => {
  it('names what uses an item and still lets it be deleted', async () => {
    const user = userEvent.setup();
    server.use(serveUsage(IN_USE));
    renderProbe();

    await user.click(await screen.findByRole('button', { name: 'Remove' }));
    const dialog = await screen.findByRole('alertdialog', {
      name: 'Delete it?',
    });
    expect(dialog).toHaveTextContent('Used in 1 entry');
    expect(dialog).toHaveTextContent('About us');
    await user.click(screen.getByRole('button', { name: 'Delete' }));

    expect(await screen.findByText('true')).toBeInTheDocument();
  });

  it('stops a role that may not delete what is in use', async () => {
    const user = userEvent.setup();
    server.use(
      serveUsage(IN_USE),
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          {
            id: 'site-1',
            name: 'Primary Site',
            role: 'editor',
            permissions: ['content:view', 'content:delete'],
          },
        ]),
      ),
    );
    renderProbe();

    await user.click(await screen.findByRole('button', { name: 'Remove' }));

    expect(await screen.findByText('false')).toBeInTheDocument();
    expect(toast.error).toHaveBeenCalledWith(
      expect.stringContaining('cannot delete something that is in use'),
    );
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('says so when it cannot check, and still asks', async () => {
    const user = userEvent.setup();
    server.use(
      http.get('/api/admin/site-1/content-usage', () =>
        HttpResponse.json({}, { status: 500 }),
      ),
    );
    renderProbe();

    await user.click(await screen.findByRole('button', { name: 'Remove' }));

    expect(await screen.findByRole('alertdialog')).toHaveTextContent(
      'Could not check whether anything uses it.',
    );
  });

  it('asks before archiving only when something uses the item', async () => {
    const user = userEvent.setup();
    renderProbe();

    await user.click(await screen.findByRole('button', { name: 'Put away' }));
    expect(await screen.findByText('true')).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();

    server.use(serveUsage(IN_USE));
    await user.click(screen.getByRole('button', { name: 'Put away' }));
    expect(
      await screen.findByRole('alertdialog', { name: 'Archive it?' }),
    ).toHaveTextContent('About us');
    await user.click(screen.getByRole('button', { name: 'Archive' }));
    expect(await screen.findByText('true')).toBeInTheDocument();
  });

  it('asks before archiving when it cannot check', async () => {
    const user = userEvent.setup();
    server.use(
      http.get('/api/admin/site-1/content-usage', () =>
        HttpResponse.json({}, { status: 500 }),
      ),
    );
    renderProbe();

    await user.click(await screen.findByRole('button', { name: 'Put away' }));

    const dialog = await screen.findByRole('alertdialog', {
      name: 'Archive it?',
    });
    expect(dialog).toHaveTextContent(
      'Could not check whether anything uses it.',
    );
    expect(dialog).toHaveTextContent('You can restore them from the archive.');
  });

  it('asks about many items in parts the server accepts', async () => {
    const user = userEvent.setup();
    const asked: number[] = [];
    server.use(
      http.get('/api/admin/site-1/content-usage', ({ request }) => {
        const ids = new URL(request.url).searchParams.get('ids')?.split(',');
        asked.push(ids?.length ?? 0);
        return HttpResponse.json({ data: IN_USE });
      }),
    );
    renderProbe(Array.from({ length: 150 }, (_, index) => `item-${index}`));

    await user.click(await screen.findByRole('button', { name: 'Remove' }));

    await waitFor(() => expect(asked).toEqual([100, 50]));
    // The same entry in both answers is listed once.
    expect(await screen.findAllByText('About us')).toHaveLength(1);
  });
});
