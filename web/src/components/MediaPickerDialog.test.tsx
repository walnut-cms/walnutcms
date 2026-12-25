import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { toast } from 'sonner';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Asset } from '@/lib/api';
import { MediaPickerDialog } from './MediaPickerDialog';

const mocks = vi.hoisted(() => ({
  upload: vi.fn(),
  assets: [] as Asset[],
}));

vi.mock('@/hooks/useAssets', () => ({
  useInfiniteAssets: () => ({
    data: { pages: [{ items: mocks.assets }] },
    isLoading: false,
    isFetchingNextPage: false,
    hasNextPage: false,
    fetchNextPage: vi.fn(),
  }),
  useUploadAsset: () => ({
    mutateAsync: mocks.upload,
    isPending: false,
  }),
}));

vi.mock('./AssetDropzone', () => ({
  UploadDropzone: ({ onFiles }: { onFiles: (files: File[]) => void }) => (
    <button
      type="button"
      onClick={() =>
        onFiles([new File(['image'], 'image.png', { type: 'image/png' })])
      }
    >
      Choose image
    </button>
  ),
}));

const uploadedAsset: Asset = {
  id: 'asset-uploaded',
  site_id: 'site-1',
  filename: 'image.png',
  storage_key: 'uploads/image.png',
  url: 'https://cdn.example.com/image.png',
  mime_type: 'image/png',
  size_bytes: 5,
  width: 1,
  height: 1,
  alt_text: '',
  uploaded_by: 'admin@example.com',
  created_at: '2026-01-01T00:00:00Z',
};

const assetWithVariant: Asset = {
  ...uploadedAsset,
  thumbnail: {
    id: 'thumb-1',
    name: 'thumbnail',
    url: 'https://cdn.example.com/thumb.png',
    mime_type: 'image/png',
    size_bytes: 2,
    width: 1,
    height: 1,
    transform: { width: 480, height: 480 },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  variants: {
    'article-hero': {
      id: 'variant-1',
      name: 'article-hero',
      url: 'https://cdn.example.com/article-hero.png',
      mime_type: 'image/png',
      size_bytes: 3,
      width: 800,
      height: 450,
      transform: { width: 800, height: 450 },
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  },
};

describe('MediaPickerDialog', () => {
  beforeEach(() => {
    mocks.upload.mockReset();
    mocks.assets = [];
  });

  it('ignores an upload that completes after the picker closes', async () => {
    const user = userEvent.setup();
    const onSelectAsset = vi.fn();
    let resolveUpload: (asset: Asset) => void = () => {};
    mocks.upload.mockReturnValue(
      new Promise<Asset>((resolve) => {
        resolveUpload = resolve;
      }),
    );

    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <MediaPickerDialog
          open={open}
          onOpenChange={setOpen}
          siteId="site-1"
          sources={['upload']}
          onSelectAsset={onSelectAsset}
        />
      );
    }

    render(<Harness />);
    await user.click(screen.getByRole('button', { name: 'Choose image' }));
    await waitFor(() => expect(mocks.upload).toHaveBeenCalledOnce());
    await user.click(screen.getByRole('button', { name: 'Cancel' }));

    await act(async () => {
      resolveUpload(uploadedAsset);
      await Promise.resolve();
    });

    expect(onSelectAsset).not.toHaveBeenCalled();
    expect(toast.success).not.toHaveBeenCalledWith('Image uploaded');
  });

  it('lets rich text choose a named image variant', async () => {
    const user = userEvent.setup();
    const onSelectAsset = vi.fn();
    mocks.assets = [assetWithVariant];

    render(
      <MediaPickerDialog
        open
        onOpenChange={vi.fn()}
        siteId="site-1"
        allowVariantSelection
        onSelectAsset={onSelectAsset}
      />,
    );

    await user.click(screen.getByRole('button', { name: /image\.png/i }));
    await user.click(screen.getByRole('combobox', { name: 'Rendition' }));
    await user.click(screen.getByRole('option', { name: /article-hero/i }));
    await user.click(screen.getByRole('button', { name: 'Select image' }));

    expect(onSelectAsset).toHaveBeenCalledWith(
      mocks.assets[0],
      'https://cdn.example.com/article-hero.png',
    );
  });

  it('preserves a named rendition when double-clicking the selected asset', async () => {
    const user = userEvent.setup();
    const onSelectAsset = vi.fn();
    mocks.assets = [assetWithVariant];

    render(
      <MediaPickerDialog
        open
        onOpenChange={vi.fn()}
        siteId="site-1"
        allowVariantSelection
        onSelectAsset={onSelectAsset}
      />,
    );

    const assetButton = screen.getByRole('button', { name: /image\.png/i });
    await user.click(assetButton);
    await user.click(screen.getByRole('combobox', { name: 'Rendition' }));
    await user.click(screen.getByRole('option', { name: /article-hero/i }));
    await user.dblClick(assetButton);

    expect(onSelectAsset).toHaveBeenCalledWith(
      assetWithVariant,
      'https://cdn.example.com/article-hero.png',
    );
  });
});
