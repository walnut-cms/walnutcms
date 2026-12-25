import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { toast } from 'sonner';
import { describe, expect, it, vi } from 'vitest';
import type { Asset } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { Assets } from './Assets';

const assetUploadMocks = vi.hoisted(() => ({
  uploadFiles: vi.fn(),
  clearCompleted: vi.fn(),
  clearAll: vi.fn(),
}));

vi.mock('@/components/AssetDropzone', () => ({
  useAssetUpload: () => ({
    uploads: [],
    ...assetUploadMocks,
  }),
  UploadDropzone() {
    return <div>Mock Dropzone</div>;
  },
  UploadProgressPanel() {
    return null;
  },
}));

function createAsset(overrides: Partial<Asset> = {}): Asset {
  return {
    id: 'asset-1',
    site_id: 'site-1',
    filename: 'hero.png',
    storage_key: 'uploads/hero.png',
    url: 'https://cdn.example.com/hero.png',
    mime_type: 'image/png',
    size_bytes: 1024,
    width: 100,
    height: 100,
    alt_text: 'Hero',
    caption: '',
    uploaded_by: 'admin@example.com',
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

describe('Assets page', () => {
  it('switches the selected asset type', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Assets />, { initialSiteId: 'site-1' });

    const selector = screen.getByRole('tablist', { name: 'Asset type' });
    const allTab = within(selector).getByRole('tab', { name: /All/i });
    const documentsTab = within(selector).getByRole('tab', {
      name: /Documents/i,
    });

    expect(allTab).toHaveAttribute('aria-selected', 'true');
    await user.click(documentsTab);
    expect(allTab).toHaveAttribute('aria-selected', 'false');
    expect(documentsTab).toHaveAttribute('aria-selected', 'true');
  });

  it('clears the page drop overlay when a file drag ends outside the page', () => {
    const { container } = renderWithProviders(<Assets />, {
      initialSiteId: 'site-1',
    });
    const page = container.querySelector('.page-enter');
    expect(page).not.toBeNull();

    fireEvent.dragEnter(page as Element, {
      dataTransfer: { types: ['Files'] },
    });
    expect(screen.getByText(/Drop files to upload to/i)).toBeInTheDocument();

    fireEvent.drop(window, {
      dataTransfer: { files: [], types: ['Files'] },
    });
    expect(
      screen.queryByText(/Drop files to upload to/i),
    ).not.toBeInTheDocument();
  });

  it('updates asset metadata from the details dialog', async () => {
    const user = userEvent.setup();
    let assets = [createAsset()];
    let listRequests = 0;

    server.use(
      http.get('/api/admin/site-1/assets', () => {
        listRequests++;
        return HttpResponse.json({
          data: assets,
          meta: {
            total: assets.length,
            limit: 50,
            offset: 0,
            hasMore: false,
          },
        });
      }),
      http.put('/api/admin/site-1/assets/:id', async ({ params, request }) => {
        const body = (await request.json()) as {
          alt_text?: string;
          caption?: string;
        };

        const updatedAsset = {
          ...assets.find((asset) => asset.id === params.id)!,
          alt_text: body.alt_text ?? '',
          caption: body.caption ?? '',
        };

        assets = assets.map((asset) =>
          asset.id === params.id ? updatedAsset : asset,
        );

        return HttpResponse.json({ data: updatedAsset });
      }),
    );

    renderWithProviders(<Assets />, { initialSiteId: 'site-1' });

    await waitFor(() =>
      expect(screen.getByText('hero.png')).toBeInTheDocument(),
    );

    await user.click(screen.getByText('hero.png'));

    await waitFor(() =>
      expect(screen.getByText('Asset details')).toBeInTheDocument(),
    );

    const altInput = screen.getByPlaceholderText(
      'Describe this image for accessibility...',
    );
    const captionInput = screen.getByPlaceholderText(
      'Optional caption for this image...',
    );

    await user.clear(altInput);
    await user.type(altInput, 'Homepage hero image');
    await user.type(captionInput, 'Spring launch campaign');
    await user.click(
      screen.getByRole('button', { name: /Save alt text & caption/i }),
    );

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Asset updated'),
    );

    // The loaded listing takes the new text without being fetched again.
    await user.keyboard('{Escape}');
    expect(await screen.findByAltText('Homepage hero image')).toBeVisible();
    expect(listRequests).toBe(1);
  });

  it('bulk deletes selected assets', async () => {
    const user = userEvent.setup();
    let assets = [
      createAsset(),
      createAsset({
        id: 'asset-2',
        filename: 'team.png',
        storage_key: 'uploads/team.png',
        url: 'https://cdn.example.com/team.png',
        alt_text: 'Team',
      }),
    ];

    server.use(
      http.get('/api/admin/site-1/assets', () =>
        HttpResponse.json({
          data: assets,
          meta: {
            total: assets.length,
            limit: 50,
            offset: 0,
            hasMore: false,
          },
        }),
      ),
      http.delete('/api/admin/site-1/assets/bulk', async ({ request }) => {
        const body = (await request.json()) as { ids?: string[] };
        const ids = new Set(body.ids ?? []);
        const deleted = assets.filter((asset) => ids.has(asset.id)).length;

        assets = assets.filter((asset) => !ids.has(asset.id));
        return HttpResponse.json({ data: { deleted } });
      }),
    );

    renderWithProviders(<Assets />, { initialSiteId: 'site-1' });

    await waitFor(() =>
      expect(screen.getByText('team.png')).toBeInTheDocument(),
    );

    // Each card has a hover checkbox labelled "Select"; pick the first (hero.png).
    await user.click(screen.getAllByRole('button', { name: /^Select$/i })[0]);
    await waitFor(() =>
      expect(screen.getByText('1 selected')).toBeInTheDocument(),
    );

    await user.click(screen.getByRole('button', { name: /^Delete$/i }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: /^Delete$/i }));

    await waitFor(() =>
      expect(screen.queryByText('hero.png')).not.toBeInTheDocument(),
    );
    expect(toast.success).toHaveBeenCalledWith('1 asset deleted');
  });

  it('shows where an asset is used and warns before deleting it', async () => {
    const user = userEvent.setup();
    server.use(
      http.get('/api/admin/site-1/assets/usage', () =>
        HttpResponse.json({
          data: {
            used_ids: ['asset-1'],
            total: 1,
            entries: [
              {
                id: 'entry-7',
                type_key: 'article',
                type_name: 'Article',
                title: 'Launch day',
                is_live: true,
                is_archived: false,
              },
            ],
          },
        }),
      ),
    );
    renderWithProviders(<Assets />, { initialSiteId: 'site-1' });

    await user.click(await screen.findByText('hero.png'));
    expect(
      await screen.findByRole('link', { name: 'Launch day' }),
    ).toHaveAttribute('href', '/content/article/entry-7');

    await user.click(screen.getByRole('button', { name: /^Delete$/i }));
    expect(await screen.findByRole('alertdialog')).toHaveTextContent(
      'Used in 1 entry',
    );
  });

  it('uses thumbnails with an original fallback and opens image editing', async () => {
    const user = userEvent.setup();
    const assets = [
      createAsset({
        thumbnail: {
          id: 'thumbnail-1',
          name: 'thumbnail',
          url: 'https://cdn.example.com/hero-thumb.png',
          mime_type: 'image/png',
          size_bytes: 256,
          width: 100,
          height: 100,
          transform: { width: 480, height: 480 },
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
        },
        transformable: true,
      }),
      createAsset({
        id: 'asset-2',
        filename: 'fallback.png',
        url: 'https://cdn.example.com/fallback.png',
        alt_text: 'Fallback',
        thumbnail: null,
      }),
    ];
    server.use(
      http.get('/api/admin/site-1/assets', () =>
        HttpResponse.json({
          data: assets,
          meta: { total: 2, limit: 50, offset: 0, hasMore: false },
        }),
      ),
    );

    renderWithProviders(<Assets />, { initialSiteId: 'site-1' });
    const hero = await screen.findByRole('img', { name: 'Hero' });
    const fallback = screen.getByRole('img', { name: 'Fallback' });
    expect(hero).toHaveAttribute(
      'src',
      'https://cdn.example.com/hero-thumb.png',
    );
    expect(fallback).toHaveAttribute(
      'src',
      'https://cdn.example.com/fallback.png',
    );

    await user.click(screen.getByText('hero.png'));
    await user.click(screen.getByRole('button', { name: 'Edit image' }));
    await waitFor(() =>
      expect(screen.getAllByText('image/png')).toHaveLength(2),
    );
    expect(
      screen.getByRole('button', { name: 'Create variant' }),
    ).toBeInTheDocument();
  });
});

it('loads only the next asset page and keeps previous rows', async () => {
  const offsets: string[] = [];
  server.use(
    http.get('/api/admin/site-1/assets', ({ request }) => {
      const url = new URL(request.url);
      offsets.push(
        `${url.searchParams.get('offset')}:${url.searchParams.get('limit')}`,
      );
      const offset = Number(url.searchParams.get('offset'));
      return HttpResponse.json({
        data: [
          createAsset({
            id: `asset-${offset}`,
            filename: `image-${offset}.png`,
          }),
        ],
        meta: { total: 100, limit: 50, offset, hasMore: offset === 0 },
      });
    }),
  );
  renderWithProviders(<Assets />, { initialSiteId: 'site-1' });
  await screen.findByText('image-0.png');
  await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
  await screen.findByText('image-50.png');
  expect(screen.getByText('image-0.png')).toBeInTheDocument();
  expect(offsets).toEqual(['0:50', '50:50']);
  expect(
    screen.queryByRole('button', { name: 'Load more' }),
  ).not.toBeInTheDocument();
});
