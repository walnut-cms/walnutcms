import { beforeEach, describe, expect, it, vi } from 'vitest';
import { buildAssetUploadForm } from './assetUpload';

const mocks = vi.hoisted(() => ({
  canRender: vi.fn(),
  render: vi.fn(),
}));

vi.mock('./imageRendition', () => ({
  browserCanRender: mocks.canRender,
  renderImage: mocks.render,
  THUMBNAIL_TRANSFORM: { width: 480, height: 480 },
}));

describe('buildAssetUploadForm', () => {
  beforeEach(() => {
    mocks.canRender.mockReset();
    mocks.render.mockReset();
  });

  it('sends the browser-rendered thumbnail with the original', async () => {
    mocks.canRender.mockReturnValue(true);
    mocks.render.mockResolvedValue(new Blob(['thumb'], { type: 'image/png' }));
    const file = new File(['original'], 'hero.png', { type: 'image/png' });

    const form = await buildAssetUploadForm(file, {
      folder_id: 'folder-1',
      alt_text: undefined,
    });

    expect(mocks.render).toHaveBeenCalledWith(file, 'image/png', {
      width: 480,
      height: 480,
    });
    expect((form.get('file') as File).name).toBe('hero.png');
    expect(form.get('thumbnail')).toBeInstanceOf(Blob);
    expect(form.get('folder_id')).toBe('folder-1');
    expect(form.has('alt_text')).toBe(false);
  });

  it('uploads without a thumbnail when the browser cannot render it', async () => {
    mocks.canRender.mockReturnValue(true);
    mocks.render.mockRejectedValue(new Error('canvas limit'));
    const form = await buildAssetUploadForm(
      new File(['original'], 'huge.jpg', { type: 'image/jpeg' }),
    );
    expect(form.has('file')).toBe(true);
    expect(form.has('thumbnail')).toBe(false);
  });

  it('skips rendering for formats the browser does not render', async () => {
    mocks.canRender.mockReturnValue(false);
    const form = await buildAssetUploadForm(
      new File(['%PDF'], 'doc.pdf', { type: 'application/pdf' }),
    );
    expect(mocks.render).not.toHaveBeenCalled();
    expect(form.has('thumbnail')).toBe(false);
  });
});
