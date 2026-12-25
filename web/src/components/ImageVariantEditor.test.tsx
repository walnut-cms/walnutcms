import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Asset } from '@/lib/api';
import type { CropperTransformData } from '@/lib/imageTransforms';
import { ImageVariantEditor } from './ImageVariantEditor';

const mocks = vi.hoisted(() => ({
  put: vi.fn(),
  remove: vi.fn(),
  workspace: vi.fn(),
  liveAsset: vi.fn(),
}));

vi.mock('@/hooks/useAssets', () => ({
  usePutImageVariant: () => ({ mutateAsync: mocks.put, isPending: false }),
  useDeleteImageVariant: () => ({
    mutateAsync: mocks.remove,
    isPending: false,
  }),
  useAsset: (_siteId: string, _assetId: string, options: unknown) =>
    mocks.liveAsset(options),
}));

vi.mock('./ImageCropWorkspace', () => ({
  ImageCropWorkspace: (props: {
    aspectRatio: number;
    rotation: 0 | 90 | 180 | 270;
    flipHorizontal: boolean;
    flipVertical: boolean;
    zoom: number;
    onZoomChange: (zoom: number) => void;
    onTransformChange: (data: CropperTransformData) => void;
  }) => {
    mocks.workspace(props);
    return (
      <button
        type="button"
        onClick={() =>
          props.onTransformChange({
            x: -0.6,
            y: 300.4,
            width: 1600.8,
            height: 900.8,
            rotate: props.rotation,
            scaleX: props.flipHorizontal ? -1 : 1,
            scaleY: props.flipVertical ? -1 : 1,
          })
        }
      >
        Complete crop
      </button>
    );
  },
}));

const asset: Asset = {
  id: 'asset-1',
  site_id: 'site-1',
  filename: 'hero.png',
  storage_key: 'uploads/asset-1/original.png',
  url: 'https://cdn.example.com/original.png',
  mime_type: 'image/png',
  size_bytes: 1000,
  width: 1600,
  height: 1200,
  is_animated: false,
  transformable: true,
  transform_block_reason: null,
  thumbnail: null,
  variants: {
    'existing-hero': {
      id: 'variant-1',
      name: 'existing-hero',
      url: 'https://cdn.example.com/existing.png',
      mime_type: 'image/png',
      size_bytes: 500,
      width: 800,
      height: 600,
      transform: { width: 800 },
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  },
  alt_text: '',
  uploaded_by: 'admin@example.com',
  created_at: '2026-01-01T00:00:00Z',
};

function renderEditor(assetOverride: Asset = asset) {
  return render(
    <ImageVariantEditor
      open
      onOpenChange={vi.fn()}
      siteId="site-1"
      asset={assetOverride}
      onAssetChange={vi.fn()}
    />,
  );
}

describe('ImageVariantEditor', () => {
  beforeEach(() => {
    mocks.put.mockReset();
    mocks.remove.mockReset();
    mocks.workspace.mockReset();
    mocks.liveAsset.mockReset();
    mocks.put.mockResolvedValue({ status: 'ready', asset });
    mocks.remove.mockResolvedValue({ status: 'deleted' });
    mocks.liveAsset.mockReturnValue({ data: undefined, dataUpdatedAt: 0 });
  });

  it('follows variants the server renders when the browser cannot', async () => {
    const user = userEvent.setup();
    mocks.put.mockResolvedValue({ status: 'pending' });
    renderEditor({
      ...asset,
      render_jobs: {
        queued: {
          status: 'pending',
          retrying: true,
          transform: { width: 300 },
          updated_at: '2026-01-01T00:00:00Z',
        },
        broken: {
          status: 'failed',
          retrying: false,
          transform: { width: 200 },
          updated_at: '2026-01-01T00:00:00Z',
        },
      },
    });

    expect(screen.getByText('Rendering on server')).toBeInTheDocument();
    expect(screen.getByText('Queued')).toBeInTheDocument();
    expect(screen.getByText('Failed')).toBeInTheDocument();
    expect(mocks.liveAsset.mock.calls.at(-1)?.[0]).toMatchObject({
      enabled: true,
      refetchInterval: 5000,
    });

    await user.click(screen.getByRole('button', { name: 'Complete crop' }));
    await user.type(screen.getByPlaceholderText('hero-16x9'), 'card');
    await user.click(screen.getByRole('button', { name: 'Create variant' }));
    await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce());
    expect(mocks.put.mock.calls[0][0].asset.id).toBe('asset-1');
  });

  it('does not poll when no server render is queued', () => {
    renderEditor();
    expect(mocks.liveAsset.mock.calls.at(-1)?.[0]).toMatchObject({
      enabled: false,
      refetchInterval: false,
    });
  });

  it('defaults to a free crop and keeps output bounds independent', async () => {
    const user = userEvent.setup();
    renderEditor();

    expect(screen.getByText('image/png')).toBeInTheDocument();
    expect(screen.getByText('hero.png · 1600 × 1200 px')).toBeInTheDocument();
    for (const preset of [
      'Free',
      'Original',
      '1:1',
      '4:3',
      '3:2',
      '16:9',
      '9:16',
    ]) {
      expect(screen.getByRole('radio', { name: preset })).toBeInTheDocument();
    }
    expect(screen.getByRole('radio', { name: 'Free' })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    expect(mocks.workspace.mock.calls.at(-1)?.[0].aspectRatio).toBeNaN();

    await user.type(screen.getByLabelText('Max width'), '600');
    await user.type(screen.getByLabelText('Max height'), '400');
    expect(mocks.workspace.mock.calls.at(-1)?.[0].aspectRatio).toBeNaN();

    await user.click(screen.getByRole('button', { name: 'Complete crop' }));
    await user.type(screen.getByPlaceholderText('hero-16x9'), 'article-hero');
    await user.click(screen.getByRole('button', { name: 'Create variant' }));

    await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce());
    const request = mocks.put.mock.calls[0][0];
    expect(request.name).toBe('article-hero');
    expect(request.transform).toMatchObject({
      crop: { x: 0, y: 300, width: 1600, height: 900 },
      width: 600,
      height: 400,
      rotation: 0,
      flip_horizontal: false,
      flip_vertical: false,
    });
    expect(request.transform).not.toHaveProperty('format');
    expect(request.transform).not.toHaveProperty('quality');
  });

  it('applies preset ratios and restores free mode on reset', async () => {
    const user = userEvent.setup();
    renderEditor();

    for (const [name, ratio] of [
      ['Original', 4 / 3],
      ['1:1', 1],
      ['4:3', 4 / 3],
      ['3:2', 3 / 2],
      ['16:9', 16 / 9],
      ['9:16', 9 / 16],
    ] as const) {
      await user.click(screen.getByRole('radio', { name }));
      expect(mocks.workspace.mock.calls.at(-1)?.[0].aspectRatio).toBeCloseTo(
        ratio,
      );
    }

    await user.click(
      screen.getByRole('button', { name: 'Flip image horizontally' }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Flip image vertically' }),
    );
    fireEvent.change(screen.getByLabelText('Zoom'), {
      target: { value: '2' },
    });
    expect(mocks.workspace.mock.calls.at(-1)?.[0]).toMatchObject({
      flipHorizontal: true,
      zoom: 2,
    });

    await user.click(screen.getByRole('button', { name: 'Reset' }));
    const props = mocks.workspace.mock.calls.at(-1)?.[0];
    expect(props.aspectRatio).toBeNaN();
    expect(props).toMatchObject({
      rotation: 0,
      flipHorizontal: false,
      flipVertical: false,
      zoom: 1,
    });
  });

  it('requires confirmation before replacing or deleting a named variant', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(screen.getByRole('button', { name: 'Complete crop' }));
    await user.type(screen.getByPlaceholderText('hero-16x9'), 'existing-hero');
    await user.click(screen.getByRole('button', { name: 'Create variant' }));
    const replaceDialog = await screen.findByRole('alertdialog');
    expect(mocks.put).not.toHaveBeenCalled();
    await user.click(
      within(replaceDialog).getByRole('button', { name: 'Replace variant' }),
    );
    await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce());

    await user.click(
      screen.getByRole('button', { name: /Existing variants/i }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Delete existing-hero' }),
    );
    const deleteDialog = await screen.findByRole('alertdialog');
    expect(mocks.remove).not.toHaveBeenCalled();
    await user.click(
      within(deleteDialog).getByRole('button', { name: 'Delete variant' }),
    );
    await waitFor(() => expect(mocks.remove).toHaveBeenCalledOnce());
  });

  it('matches rotated source geometry and backend transform order', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(screen.getByRole('radio', { name: 'Original' }));
    await user.click(
      screen.getByRole('button', { name: 'Rotate image clockwise' }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Flip image horizontally' }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Flip image vertically' }),
    );

    const props = mocks.workspace.mock.calls.at(-1)?.[0];
    expect(props.aspectRatio).toBeCloseTo(3 / 4);
    expect(props).toMatchObject({
      rotation: 90,
      flipHorizontal: true,
      flipVertical: true,
    });

    await user.click(screen.getByRole('button', { name: 'Complete crop' }));
    await user.type(screen.getByPlaceholderText('hero-16x9'), 'portrait');
    await user.click(screen.getByRole('button', { name: 'Create variant' }));
    await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce());
    expect(mocks.put.mock.calls[0][0].transform).toMatchObject({
      rotation: 90,
      flip_horizontal: true,
      flip_vertical: true,
      crop: { x: 0, y: 300, width: 1200, height: 901 },
    });
  });

  it('swaps saved flip axes for quarter-turn rotations', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(
      screen.getByRole('button', { name: 'Rotate image clockwise' }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Flip image horizontally' }),
    );
    await user.click(screen.getByRole('button', { name: 'Complete crop' }));
    await user.type(screen.getByPlaceholderText('hero-16x9'), 'rotated-flip');
    await user.click(screen.getByRole('button', { name: 'Create variant' }));

    await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce());
    expect(mocks.put.mock.calls[0][0].transform).toMatchObject({
      rotation: 90,
      flip_horizontal: false,
      flip_vertical: true,
    });
  });

  it('explains why animated originals cannot be transformed', () => {
    renderEditor({
      ...asset,
      is_animated: true,
      transformable: false,
      transform_block_reason: 'animated',
    });
    expect(
      screen.getByText(/Animated images are preserved as uploaded/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Create variant' }),
    ).not.toBeInTheDocument();
  });
});
